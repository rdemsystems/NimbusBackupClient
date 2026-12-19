package webui

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testDirectory is a DirectoryAuth for the server at u, trusting caFile.
func testDirectory(t *testing.T, u, caFile string) *DirectoryAuth {
	t.Helper()
	d, err := NewDirectoryAuth(DirectoryConfig{URLs: []string{u}, CAFile: caFile, BaseDN: "dc=pbstest,dc=internal",
		AdminGroup: "admins", UserTemplate: "{user}@pbstest.internal", Timeout: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// listen serves each connection with serve until the test ends.
func listen(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return l.Addr().String()
}

// A server on ldap:// that will not start TLS is never used in plain text:
// one that closes the connection, and one that says nothing (the time limit
// covers StartTLS).
func TestDialStartTLSRefused(t *testing.T) {
	closing := listen(t, func(c net.Conn) { _ = c.Close() })
	silent := listen(t, func(c net.Conn) {
		_, _ = io.Copy(io.Discard, c)
		_ = c.Close()
	})
	for name, addr := range map[string]string{"closes": closing, "silent": silent} {
		d := testDirectory(t, "ldap://"+addr, "")
		start := time.Now()
		c, err := d.dialTLS("ldap://" + addr)
		if err == nil {
			_ = c.Close()
			t.Errorf("%s: connected without TLS", name)
			continue
		}
		if !strings.Contains(err.Error(), "StartTLS") {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: took %s", name, d)
		}
	}
}

// A server whose certificate names another host is refused, even with its
// own certificate authority trusted.
func TestDialWrongHostname(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "dc1.other.example"},
		DNSNames: []string{"dc1.other.example"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	addr := listen(t, func(c net.Conn) {
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		_ = tc.Handshake()
		_ = tc.Close()
	})
	_, port, _ := net.SplitHostPort(addr)
	u := "ldaps://localhost:" + port
	d := testDirectory(t, u, ca)
	c, err := d.dialTLS(u)
	if err == nil {
		_ = c.Close()
		t.Fatal("connected to a server whose certificate names another host")
	}
	if !strings.Contains(err.Error(), "certificate") {
		t.Errorf("refusal: %v", err)
	}
}
