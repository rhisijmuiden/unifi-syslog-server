// SPDX-License-Identifier: AGPL-3.0-or-later

package tlscert

import (
	"crypto/tls"
	"crypto/x509"
	"testing"
)

func newCert(t *testing.T) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	certPEM, keyPEM, err := selfSigned()
	if err != nil {
		t.Fatal(err)
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return c, x
}

func TestPinMatchesLeafOnly(t *testing.T) {
	_, real := newCert(t)
	_, attacker := newCert(t)
	cfg := ClientConfig("server.example", Pin(real))

	if err := cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{real}}); err != nil {
		t.Fatalf("real server rejected: %v", err)
	}
	// A man in the middle presents its own leaf and appends the real
	// server's (public) certificate as an "intermediate".
	if err := cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{attacker, real}}); err == nil {
		t.Fatal("pin matched a non-leaf certificate")
	}
}
