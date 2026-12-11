package agent

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// testCert writes a CA-signed certificate for host into dir as the agent does, and returns the CA.
func testCert(t *testing.T, dir, host string) *x509.CertPool {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	_ = os.WriteFile(filepath.Join(dir, host+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(filepath.Join(dir, host+".key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return pool
}

// startProxy runs a proxy in front of backend and returns its address.
func startProxy(t *testing.T, opts ProxyOptions, backend func(net.Conn)) string {
	t.Helper()
	bl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := bl.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); backend(c) }()
		}
	}()
	pl, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := pl.Addr().String()
	pl.Close()
	opts.Listen, opts.Target = addr, bl.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); bl.Close() })
	go func() { _ = RunProxy(ctx, opts, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	for range 50 {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return addr
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("proxy did not start")
	return ""
}

// pgBackend answers a startup packet with an error naming what it saw, so a client's error
// shows that its startup reached the database (in plaintext, behind the proxy).
func pgBackend(c net.Conn) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return
	}
	rest := make([]byte, binary.BigEndian.Uint32(hdr)-4)
	if _, err := io.ReadFull(c, rest); err != nil {
		return
	}
	user := ""
	fields := strings.Split(string(rest[4:]), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] == "user" {
			user = fields[i+1]
		}
	}
	_, _ = c.Write(pgError("42000", "backend reached by "+user))
}

func TestProxyPostgresTLS(t *testing.T) {
	dir := t.TempDir()
	pool := testCert(t, dir, "localhost")
	addr := startProxy(t, ProxyOptions{Protocol: "postgres", TLSDir: dir, TLSHost: "localhost", RequireTLS: true}, pgBackend)
	_, port, _ := net.SplitHostPort(addr)

	connect := func(params string) error {
		cfg, err := pgx.ParseConfig("postgres://alice:pw@localhost:" + port + "/db?" + params)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.TLSConfig != nil {
			cfg.TLSConfig.RootCAs = pool
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err == nil {
			conn.Close(ctx)
		}
		return err
	}
	// verify-full against the proxy's certificate, then the startup reaches the database.
	if err := connect("sslmode=verify-full"); err == nil || !strings.Contains(err.Error(), "backend reached by alice") {
		t.Fatalf("verify-full: %v", err)
	}
	// Postgres 17's direct TLS.
	if err := connect("sslmode=verify-full&sslnegotiation=direct"); err == nil || !strings.Contains(err.Error(), "backend reached by alice") {
		t.Fatalf("direct TLS: %v", err)
	}
	// Plaintext is refused with an explanation.
	if err := connect("sslmode=disable"); err == nil || !strings.Contains(err.Error(), "requires TLS") {
		t.Fatalf("plaintext with require: %v", err)
	}
}

func TestProxyPostgresPlaintextAllowed(t *testing.T) {
	dir := t.TempDir()
	testCert(t, dir, "localhost")
	addr := startProxy(t, ProxyOptions{Protocol: "postgres", TLSDir: dir, TLSHost: "localhost"}, pgBackend)
	_, port, _ := net.SplitHostPort(addr)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := pgx.Connect(ctx, "postgres://bob:pw@localhost:"+port+"/db?sslmode=disable")
	if err == nil || !strings.Contains(err.Error(), "backend reached by bob") {
		t.Fatalf("plaintext: %v", err)
	}
	// Without a certificate the proxy says no to SSLRequest, and prefer falls back.
	addr2 := startProxy(t, ProxyOptions{Protocol: "postgres", TLSDir: t.TempDir(), TLSHost: "localhost"}, pgBackend)
	_, port2, _ := net.SplitHostPort(addr2)
	_, err = pgx.Connect(ctx, "postgres://carol:pw@localhost:"+port2+"/db?sslmode=prefer")
	if err == nil || !strings.Contains(err.Error(), "backend reached by carol") {
		t.Fatalf("no certificate, prefer: %v", err)
	}
}

func TestProxyLeadingTLS(t *testing.T) {
	dir := t.TempDir()
	pool := testCert(t, dir, "localhost")
	echo := func(c net.Conn) {
		line, _ := bufio.NewReader(c).ReadString('\n')
		_, _ = c.Write([]byte("+got " + line))
	}
	addr := startProxy(t, ProxyOptions{Protocol: "redis", TLSDir: dir, TLSHost: "localhost", RequireTLS: true}, echo)

	tc, err := tls.Dial("tcp", addr, &tls.Config{RootCAs: pool, ServerName: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tc.Write([]byte("PING\r\n"))
	got, _ := bufio.NewReader(tc).ReadString('\n')
	tc.Close()
	if got != "+got PING\r\n" {
		t.Fatalf("over TLS: %q", got)
	}

	pc, _ := net.Dial("tcp", addr)
	_, _ = pc.Write([]byte("PING\r\n"))
	got, _ = bufio.NewReader(pc).ReadString('\n')
	pc.Close()
	if !strings.Contains(got, "requires TLS") {
		t.Fatalf("plaintext with require: %q", got)
	}

	open := startProxy(t, ProxyOptions{Protocol: "mongo", TLSDir: dir, TLSHost: "localhost"}, echo)
	pc, _ = net.Dial("tcp", open)
	_, _ = pc.Write([]byte("hello\n"))
	got, _ = bufio.NewReader(pc).ReadString('\n')
	pc.Close()
	if got != "+got hello\n" {
		t.Fatalf("plaintext allowed: %q", got)
	}
}

func TestIsTLSRecord(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		want bool
	}{
		{[]byte{0x16, 0x03, 0x01}, true},
		{[]byte{0x16, 0x03, 0x03}, true},
		{[]byte("*1\r"), false},
		{[]byte{0x16, 0x03, 0x00}, false}, // a 790-byte MongoDB message
		{[]byte{0x16, 0x01, 0x00}, false}, // a 278-byte MongoDB message
	} {
		if got := isTLSRecord(c.b); got != c.want {
			t.Errorf("%x: got %v", c.b, got)
		}
	}
}

// mysqlBackend greets with TLS on, upgrades on the client's request with its own self-signed
// certificate, and echoes one line inside TLS; a plaintext client gets its line echoed too.
func mysqlBackend(t *testing.T, offerTLS bool) func(net.Conn) {
	dir := t.TempDir()
	testCert(t, dir, "db")
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "db.crt"), filepath.Join(dir, "db.key"))
	if err != nil {
		t.Fatal(err)
	}
	return func(c net.Conn) {
		caps := uint16(0x0200)
		if offerTLS {
			caps |= mysqlClientSSL
		}
		g := []byte{10}
		g = append(g, "9.7.0"...)
		g = append(g, 0, 1, 0, 0, 0)
		g = append(g, "12345678"...)
		g = append(g, 0, byte(caps), byte(caps>>8))
		_, _ = c.Write(append([]byte{byte(len(g)), 0, 0, 0}, g...))
		_, _, body, err := mysqlPacket(c)
		if err != nil {
			return
		}
		var rw io.ReadWriter = c
		if len(body) == 32 {
			ts := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
			if ts.Handshake() != nil {
				return
			}
			rw = ts
			if _, _, body, err = mysqlPacket(ts); err != nil {
				return
			}
		}
		_, _ = rw.Write(append([]byte("echo:"), body...))
	}
}

func mysqlRequest(seq byte, body []byte) []byte {
	return append([]byte{byte(len(body)), byte(len(body) >> 8), 0, seq}, body...)
}

func TestProxyMySQLTLS(t *testing.T) {
	dir := t.TempDir()
	pool := testCert(t, dir, "localhost")
	addr := startProxy(t, ProxyOptions{Protocol: "mysql", TLSDir: dir, TLSHost: "localhost", RequireTLS: true}, mysqlBackend(t, true))

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _, greet, err := mysqlPacket(c)
	if err != nil || !mysqlGreetingSSL(greet) {
		t.Fatalf("greeting: %v", err)
	}
	ssl := make([]byte, 32)
	binary.LittleEndian.PutUint32(ssl, 0x0200|mysqlClientSSL)
	_, _ = c.Write(mysqlRequest(1, ssl))
	tc := tls.Client(c, &tls.Config{RootCAs: pool, ServerName: "localhost"})
	if err := tc.Handshake(); err != nil {
		t.Fatalf("client handshake against the proxy's certificate: %v", err)
	}
	_, _ = tc.Write(mysqlRequest(2, []byte("login")))
	buf := make([]byte, 64)
	n, _ := tc.Read(buf)
	if string(buf[:n]) != "echo:login" {
		t.Fatalf("inside TLS on both legs: %q", buf[:n])
	}

	// Plaintext login with require: an ERR packet that says why.
	p, _ := net.Dial("tcp", addr)
	defer p.Close()
	_, _, _, _ = mysqlPacket(p)
	_, _ = p.Write(mysqlRequest(1, []byte("plain login")))
	_, seq, errPkt, err := mysqlPacket(p)
	if err != nil || errPkt[0] != 0xff || seq != 2 || !strings.Contains(string(errPkt), "requires TLS") {
		t.Fatalf("plaintext with require: seq %d %q %v", seq, errPkt, err)
	}

	// A server without TLS is passed through.
	plainAddr := startProxy(t, ProxyOptions{Protocol: "mysql", TLSDir: dir, TLSHost: "localhost", RequireTLS: true}, mysqlBackend(t, false))
	q, _ := net.Dial("tcp", plainAddr)
	defer q.Close()
	_, _, _, _ = mysqlPacket(q)
	_, _ = q.Write(mysqlRequest(1, []byte("old server")))
	n, _ = q.Read(buf)
	if string(buf[:n]) != "echo:old server" {
		t.Fatalf("server without TLS: %q", buf[:n])
	}
}

func TestCertFileReloads(t *testing.T) {
	dir := t.TempDir()
	testCert(t, dir, "h")
	cf := newCertFile(dir, "h")
	first, err := cf.get()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	testCert(t, dir, "h") // a renewal
	cf.checked = time.Time{}
	second, _ := cf.get()
	if string(first.Certificate[0]) == string(second.Certificate[0]) {
		t.Fatal("the renewed certificate was not loaded")
	}
	if newCertFile("", "h") != nil {
		t.Fatal("no directory, no certificate")
	}
}
