package agent

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ---- TLS at the TCP proxy (ADR 0037) ----------------------------------------------------------
//
// A database's TCP proxy speaks the database's own TLS negotiation with the client, presents the
// edge's certificate for the proxy's host name, and forwards the decrypted stream to the database
// on the node's environment network.

// ProxyOptions configures one proxy container.
type ProxyOptions struct {
	Listen, Target string
	// Protocol is the database protocol on the target: postgres, mysql, redis or mongo. Empty
	// forwards raw TCP.
	Protocol string
	// TLSDir holds <host>.crt and <host>.key, copied there by the agent; TLSHost names them.
	TLSDir, TLSHost string
	// RequireTLS refuses clients that do not negotiate TLS, with the protocol's own error.
	RequireTLS bool
}

// negotiationTimeout bounds how long a client may take to say whether it wants TLS and to finish
// the handshake; after that the connection has no deadline.
const negotiationTimeout = 30 * time.Second

// certFile serves a certificate from disk and reloads it when the file changes (renewals).
type certFile struct {
	crt, key string
	mu       sync.Mutex
	cert     *tls.Certificate
	mod      time.Time
	checked  time.Time
}

func newCertFile(dir, host string) *certFile {
	if dir == "" || host == "" {
		return nil
	}
	name := certFileName(host)
	return &certFile{crt: filepath.Join(dir, name+".crt"), key: filepath.Join(dir, name+".key")}
}

// certFileName is a host's file name: an IPv6 address has colons.
func certFileName(host string) string { return strings.ReplaceAll(host, ":", "_") }

// get returns the current certificate, looking at the files at most every 10 seconds.
func (c *certFile) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cert != nil && time.Since(c.checked) < 10*time.Second {
		return c.cert, nil
	}
	c.checked = time.Now()
	st, err := os.Stat(c.crt)
	if err != nil {
		if c.cert != nil {
			return c.cert, nil // keep serving the last one
		}
		return nil, fmt.Errorf("no certificate yet: %w", err)
	}
	if c.cert != nil && st.ModTime().Equal(c.mod) {
		return c.cert, nil
	}
	cert, err := tls.LoadX509KeyPair(c.crt, c.key)
	if err != nil {
		if c.cert != nil {
			return c.cert, nil // a half-written renewal: try again later
		}
		return nil, err
	}
	c.cert, c.mod = &cert, st.ModTime()
	return c.cert, nil
}

type tlsProxy struct {
	opts  ProxyOptions
	certs *certFile
	log   *slog.Logger
	dial  func(ctx context.Context) (net.Conn, error)
}

func (p *tlsProxy) serverConfig(alpn ...string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: alpn,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return p.certs.get()
		},
	}
}

// canTLS says whether a certificate is there to offer.
func (p *tlsProxy) canTLS() bool {
	if p.certs == nil {
		return false
	}
	_, err := p.certs.get()
	return err == nil
}

// handle serves one client connection.
func (p *tlsProxy) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(negotiationTimeout))
	var err error
	switch p.opts.Protocol {
	case "postgres":
		err = p.postgres(ctx, c)
	case "mysql":
		err = p.mysql(ctx, c)
	case "redis", "mongo":
		err = p.leadingTLS(ctx, c)
	default:
		_ = c.SetDeadline(time.Time{})
		err = p.forward(ctx, c, nil)
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		p.log.Debug("proxy connection", "protocol", p.opts.Protocol, "remote", c.RemoteAddr().String(), "err", err)
	}
}

// forward dials the target, writes what was already read from the client, and pipes both ways.
func (p *tlsProxy) forward(ctx context.Context, c net.Conn, prefix []byte) error {
	up, err := p.dial(ctx)
	if err != nil {
		return err
	}
	defer up.Close()
	if len(prefix) > 0 {
		if _, err := up.Write(prefix); err != nil {
			return err
		}
	}
	pipeBoth(c, up)
	return nil
}

// pipeBoth copies in both directions until both sides are done.
func pipeBoth(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go pipe(a, b)
	go pipe(b, a)
	wg.Wait()
}

// bufferedConn reads first what a bufio.Reader already holds.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b bufferedConn) CloseWrite() error {
	if cw, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return b.Conn.Close()
}

// startTLS completes the client's handshake and clears the negotiation deadline.
func (p *tlsProxy) startTLS(c net.Conn, cfg *tls.Config) (*tls.Conn, error) {
	tc := tls.Server(c, cfg)
	if err := tc.Handshake(); err != nil {
		return nil, fmt.Errorf("tls handshake: %w", err)
	}
	_ = tc.SetDeadline(time.Time{})
	return tc, nil
}

// ---- Postgres --------------------------------------------------------------------------------

const (
	pgSSLRequest    = 80877103
	pgGSSENCRequest = 80877104
	pgCancelRequest = 80877102
)

func (p *tlsProxy) postgres(ctx context.Context, c net.Conn) error {
	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	if err != nil {
		return err
	}
	if first[0] == 0x16 { // direct TLS (Postgres 17 clients, sslnegotiation=direct)
		if !p.canTLS() {
			return errors.New("direct TLS without a certificate")
		}
		tc, err := p.startTLS(bufferedConn{c, br}, p.serverConfig("postgresql"))
		if err != nil {
			return err
		}
		return p.forward(ctx, tc, nil)
	}
	for range 3 { // SSLRequest and GSSENCRequest may each come once before the startup packet
		hdr := make([]byte, 8)
		if _, err := io.ReadFull(br, hdr); err != nil {
			return err
		}
		length, code := binary.BigEndian.Uint32(hdr[:4]), binary.BigEndian.Uint32(hdr[4:])
		switch {
		case length == 8 && code == pgSSLRequest:
			if !p.canTLS() {
				if _, err := c.Write([]byte{'N'}); err != nil {
					return err
				}
				continue
			}
			// Nothing may follow an SSLRequest before the handshake (CVE-2021-23214): bytes
			// already buffered would be read as if they came inside TLS.
			if br.Buffered() > 0 {
				return errors.New("data after SSLRequest")
			}
			if _, err := c.Write([]byte{'S'}); err != nil {
				return err
			}
			tc, err := p.startTLS(c, p.serverConfig())
			if err != nil {
				return err
			}
			return p.forward(ctx, tc, nil)
		case length == 8 && code == pgGSSENCRequest:
			if _, err := c.Write([]byte{'N'}); err != nil {
				return err
			}
		case code == pgCancelRequest && length == 16:
			rest := make([]byte, 8)
			if _, err := io.ReadFull(br, rest); err != nil {
				return err
			}
			_ = c.SetDeadline(time.Time{})
			return p.forward(ctx, bufferedConn{c, br}, append(hdr, rest...))
		default: // a startup packet in plaintext
			if p.opts.RequireTLS {
				_, _ = c.Write(pgError("28000", "this port requires TLS: connect with sslmode=require"))
				return nil
			}
			_ = c.SetDeadline(time.Time{})
			return p.forward(ctx, bufferedConn{c, br}, hdr)
		}
	}
	return errors.New("too many negotiation requests")
}

// pgError is a FATAL ErrorResponse a client shows before the startup completes.
func pgError(code, msg string) []byte {
	var body []byte
	for _, f := range [][2]string{{"S", "FATAL"}, {"V", "FATAL"}, {"C", code}, {"M", msg}} {
		body = append(body, f[0][0])
		body = append(body, f[1]...)
		body = append(body, 0)
	}
	body = append(body, 0)
	out := []byte{'E', 0, 0, 0, 0}
	binary.BigEndian.PutUint32(out[1:], uint32(len(body)+4))
	return append(out, body...)
}

// ---- MySQL and MariaDB -----------------------------------------------------------------------

const mysqlClientSSL = 0x0800

// mysqlPacket reads one packet: a 3-byte length, a sequence number and the payload.
func mysqlPacket(r io.Reader) (raw []byte, seq byte, payload []byte, err error) {
	hdr := make([]byte, 4)
	if _, err = io.ReadFull(r, hdr); err != nil {
		return nil, 0, nil, err
	}
	n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return nil, 0, nil, err
	}
	return append(hdr, payload...), hdr[3], payload, nil
}

// mysqlGreetingSSL reads the capability flags of a server greeting (protocol 10).
func mysqlGreetingSSL(payload []byte) bool {
	if len(payload) < 1 || payload[0] != 10 {
		return false
	}
	i := 1
	for i < len(payload) && payload[i] != 0 { // server version, NUL-terminated
		i++
	}
	i += 1 + 4 + 8 + 1 // NUL, connection id, auth-plugin-data part 1, filler
	if i+2 > len(payload) {
		return false
	}
	return binary.LittleEndian.Uint16(payload[i:])&mysqlClientSSL != 0
}

func (p *tlsProxy) mysql(ctx context.Context, c net.Conn) error {
	up, err := p.dial(ctx)
	if err != nil {
		return err
	}
	defer up.Close()
	_ = up.SetDeadline(time.Now().Add(negotiationTimeout))
	greet, _, payload, err := mysqlPacket(up)
	if err != nil {
		return err
	}
	if _, err := c.Write(greet); err != nil {
		return err
	}
	if !mysqlGreetingSSL(payload) || !p.canTLS() {
		// No TLS to offer (an error packet, or a server without TLS): pass through.
		_ = c.SetDeadline(time.Time{})
		_ = up.SetDeadline(time.Time{})
		pipeBoth(c, up)
		return nil
	}
	br := bufio.NewReader(c)
	pkt, seq, body, err := mysqlPacket(br)
	if err != nil {
		return err
	}
	if len(body) == 32 && binary.LittleEndian.Uint32(body)&mysqlClientSSL != 0 {
		// The client starts its TLS handshake right after the request, without waiting for an
		// answer (MySQL sends none), so what is already buffered belongs to the handshake.
		//
		// The database gets the same request and a TLS client of its own, so it sees a secure
		// connection; its certificate is its own self-signed one, on the node's network.
		if _, err := up.Write(pkt); err != nil {
			return err
		}
		tu := tls.Client(up, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // the database's own certificate, on the node's network
		if err := tu.Handshake(); err != nil {
			return fmt.Errorf("tls to the database: %w", err)
		}
		_ = tu.SetDeadline(time.Time{})
		tc, err := p.startTLS(bufferedConn{c, br}, p.serverConfig())
		if err != nil {
			return err
		}
		pipeBoth(tc, tu)
		return nil
	}
	if p.opts.RequireTLS {
		_, _ = c.Write(mysqlError(seq+1, 3159, "HY000", "this port requires TLS: connect with ssl-mode=REQUIRED"))
		return nil
	}
	if _, err := up.Write(pkt); err != nil {
		return err
	}
	_ = c.SetDeadline(time.Time{})
	_ = up.SetDeadline(time.Time{})
	pipeBoth(bufferedConn{c, br}, up)
	return nil
}

// mysqlError is an ERR packet.
func mysqlError(seq byte, code uint16, state, msg string) []byte {
	body := []byte{0xff, byte(code), byte(code >> 8), '#'}
	body = append(body, state...)
	body = append(body, msg...)
	out := []byte{byte(len(body)), byte(len(body) >> 8), byte(len(body) >> 16), seq}
	return append(out, body...)
}

// ---- Redis and MongoDB: TLS from the first byte ---------------------------------------------

// isTLSRecord says whether b starts a TLS handshake record. A Redis command starts with a
// printable byte, and a MongoDB message with its little-endian length, which would have to be
// at least 64 KiB for its third byte to look like a TLS version.
func isTLSRecord(b []byte) bool {
	return len(b) >= 3 && b[0] == 0x16 && b[1] == 0x03 && b[2] >= 0x01 && b[2] <= 0x04
}

func (p *tlsProxy) leadingTLS(ctx context.Context, c net.Conn) error {
	br := bufio.NewReader(c)
	head, err := br.Peek(3)
	if err != nil {
		return err
	}
	if isTLSRecord(head) {
		if !p.canTLS() {
			return errors.New("TLS without a certificate")
		}
		tc, err := p.startTLS(bufferedConn{c, br}, p.serverConfig())
		if err != nil {
			return err
		}
		return p.forward(ctx, tc, nil)
	}
	if p.opts.RequireTLS {
		if p.opts.Protocol == "redis" {
			_, _ = c.Write([]byte("-ERR this port requires TLS: connect with rediss://\r\n"))
		}
		return nil
	}
	_ = c.SetDeadline(time.Time{})
	return p.forward(ctx, bufferedConn{c, br}, nil)
}
