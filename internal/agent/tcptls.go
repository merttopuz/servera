package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/tayfunerbilen/servera/internal/protocol"
)

// ---- Certificates for TCP proxies (ADR 0037) -------------------------------------------------
//
// The edge obtains a certificate for each TCP proxy host. The agent copies that one certificate
// and key out of the edge's store into tcpTLSDir, the only directory proxy containers mount, so a
// proxy reachable from the internet never holds the keys of other domains.

// tcpTLSSubdir is the directory under the agent's data directory that proxies mount read-only.
const tcpTLSSubdir = "tcp-tls"

// edgeCertIssuers are where Caddy files a certificate, by issuer: Let's Encrypt, its staging
// environment, and Caddy's own CA.
var edgeCertIssuers = []string{
	"acme-v02.api.letsencrypt.org-directory",
	"acme-staging-v02.api.letsencrypt.org-directory",
	"local",
}

// tcpCertHosts are the certificates the node's TCP proxies present.
func tcpCertHosts(proxies []protocol.Proxy) []CertHost {
	var out []CertHost
	seen := map[string]bool{}
	for _, p := range proxies {
		if p.TLSHost == "" || seen[p.TLSHost] {
			continue
		}
		seen[p.TLSHost] = true
		out = append(out, CertHost{Host: p.TLSHost, TLS: p.TLS})
	}
	return out
}

// syncTCPCerts copies each host's newest certificate from the edge into dataDir/tcp-tls and
// removes the files of hosts no longer used. A certificate the edge has not obtained yet is
// skipped: the proxy declines TLS until it arrives.
func (r *Runtime) syncTCPCerts(ctx context.Context, dataDir string, hosts []CertHost) error {
	dir := filepath.Join(dataDir, tcpTLSSubdir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	keep := map[string]bool{}
	var errs []error
	for _, h := range hosts {
		name := certFileName(h.Host)
		keep[name+".crt"], keep[name+".key"] = true, true
		crt, key, err := r.edgeCert(ctx, h.Host)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if crt == nil {
			continue // not obtained yet
		}
		if cur, err := os.ReadFile(filepath.Join(dir, name+".crt")); err == nil && bytes.Equal(cur, crt) {
			continue
		}
		// The key first, then the certificate whose change the proxy watches.
		if err := writeFileAtomic(filepath.Join(dir, name+".key"), key); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := writeFileAtomic(filepath.Join(dir, name+".crt"), crt); err != nil {
			errs = append(errs, err)
		}
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !keep[e.Name()] {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return errors.Join(errs...)
}

// edgeCert reads host's certificate and key from the edge's store, the one valid the longest
// when several issuers have one; nil when there is none yet.
func (r *Runtime) edgeCert(ctx context.Context, host string) (crt, key []byte, err error) {
	var best time.Time
	for _, issuer := range edgeCertIssuers {
		files, err := r.copyEdgeDir(ctx, "/data/caddy/certificates/"+issuer+"/"+host)
		if err != nil {
			return nil, nil, err
		}
		c, k := files[host+".crt"], files[host+".key"]
		if c == nil || k == nil {
			continue
		}
		pair, err := tls.X509KeyPair(c, k)
		if err != nil {
			continue
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil || !leaf.NotAfter.After(best) {
			continue
		}
		best, crt, key = leaf.NotAfter, c, k
	}
	return crt, key, nil
}

// copyEdgeDir returns the files of a directory in the edge container; none if it does not exist.
func (r *Runtime) copyEdgeDir(ctx context.Context, path string) (map[string][]byte, error) {
	res, err := r.docker.CopyFromContainer(ctx, edgeContainer, client.CopyFromContainerOptions{SourcePath: path})
	if err != nil {
		if strings.Contains(err.Error(), "No such container") || strings.Contains(strings.ToLower(err.Error()), "could not find the file") ||
			strings.Contains(strings.ToLower(err.Error()), "not found") {
			return nil, nil
		}
		return nil, err
	}
	defer res.Content.Close()
	out := map[string][]byte{}
	tr := tar.NewReader(res.Content)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || h.Size > 1<<20 {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		out[filepath.Base(h.Name)] = b
	}
}

// writeFileAtomic replaces path with data, readable by its owner only.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
