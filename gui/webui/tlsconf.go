package webui

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Self-signed certificate files in the service's settings folder.
const (
	SelfCertFile = "web-cert.pem"
	SelfKeyFile  = "web-key.pem"
)

// selfCertRenew: a self-signed certificate this close to its end is made
// again at the next start.
const selfCertRenew = 30 * 24 * time.Hour

// SelfSignedTLS loads the web interface's self-signed certificate from dir,
// or makes one (ECDSA P-256, five years) when there is none or it is about to
// end. It names localhost, the computer's host name (and .local) and its
// addresses. The second result is the certificate's SHA-256 fingerprint, as
// browsers show it, for the log.
func SelfSignedTLS(dir string) (*tls.Config, string, error) {
	certPath, keyPath := filepath.Join(dir, SelfCertFile), filepath.Join(dir, SelfKeyFile)
	if c, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil && len(c.Certificate) > 0 {
		if leaf, err := x509.ParseCertificate(c.Certificate[0]); err == nil && time.Until(leaf.NotAfter) > selfCertRenew {
			return tlsConfig(&c), Fingerprint(c.Certificate[0]), nil
		}
	}
	certPEM, keyPEM, err := makeSelfSigned(time.Now())
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	if err := writePrivate(keyPath, keyPEM); err != nil {
		return nil, "", err
	}
	if err := writePrivate(certPath, certPEM); err != nil {
		return nil, "", err
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, "", err
	}
	return tlsConfig(&c), Fingerprint(c.Certificate[0]), nil
}

func tlsConfig(c *tls.Certificate) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{*c}, MinVersion: tls.VersionTLS12}
}

// writePrivate writes data through a temporary file readable by the owner
// only, then renames it over path.
func writePrivate(path string, data []byte) error {
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	// Synced before the rename, so a crash leaves the old file or the
	// new one, never a short one.
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- the service's own settings folder
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Fingerprint is the SHA-256 of a DER certificate as AA:BB:... .
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// HostNames are the names the computer answers to: its host name, the short
// name, both with .local, and localhost.
func HostNames() []string {
	names := []string{"localhost"}
	add := func(s string) {
		s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
		if s == "" {
			return
		}
		for _, n := range names {
			if n == s {
				return
			}
		}
		names = append(names, s)
	}
	if h, err := os.Hostname(); err == nil {
		add(h)
		short := h
		if i := strings.IndexByte(h, '.'); i > 0 {
			short = h[:i]
			add(short)
		}
		add(short + ".local")
	}
	// The full DNS name (on Windows os.Hostname is the short one).
	if f := fullDNSName(); f != "" {
		add(f)
	}
	return names
}

func makeSelfSigned(now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, nil, err
	}
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				ips = append(ips, n.IP)
			}
		}
	}
	names := HostNames()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: names[len(names)-1], Organization: []string{"Salvanza web interface"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              names,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), nil
}

// FileTLS uses the administrator's own certificate and key (PEM files, for
// example from an internal authority or Let's Encrypt). They are read again
// when the certificate file changes, so a renewed one is used without a
// restart.
func FileTLS(certFile, keyFile string) (*tls.Config, string, error) {
	r := &certReloader{cert: certFile, key: keyFile}
	c, err := r.get(nil)
	if err != nil {
		return nil, "", err
	}
	return &tls.Config{GetCertificate: r.get, MinVersion: tls.VersionTLS12}, Fingerprint(c.Certificate[0]), nil
}

type certReloader struct {
	cert, key string
	mu        sync.Mutex
	mod       time.Time
	cur       *tls.Certificate
}

func (r *certReloader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, err := os.Stat(r.cert)
	if err == nil && r.cur != nil && st.ModTime().Equal(r.mod) {
		return r.cur, nil
	}
	c, err := tls.LoadX509KeyPair(r.cert, r.key)
	if err != nil {
		if r.cur != nil {
			return r.cur, nil // keep the last good one
		}
		return nil, fmt.Errorf("web interface certificate: %w", err)
	}
	r.cur = &c
	if st != nil {
		r.mod = st.ModTime()
	}
	return r.cur, nil
}
