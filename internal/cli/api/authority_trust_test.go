package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// ADR-136 §4: an authority that was named is the only thing that counts, not
// added to what the computer knows or to a CA file.
func TestAnAuthorityIsTrustedAlone(t *testing.T) {
	authority := func(name string) *Authority {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{
			SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
			KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		}
		der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		certificate, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}

		return &Authority{certificate: certificate}
	}
	named, other := authority("named"), authority("other")
	caFile := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(caFile, other.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	want := x509.NewCertPool()
	want.AddCert(named.certificate)

	alone := func(what string, transport http.RoundTripper, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		cloned, ok := transport.(*http.Transport)
		if !ok || cloned.TLSClientConfig.InsecureSkipVerify || !cloned.TLSClientConfig.RootCAs.Equal(want) {
			t.Errorf("%s trusts more or less than the named authority", what)
		}
	}
	client, err := Endpoint{URL: "https://ops.lan", CAFile: caFile, Authority: named}.httpClient()
	if err != nil {
		t.Fatal(err)
	}
	alone("the sign-in", client.Transport, nil)
	transport, err := transportOf(profile.Target{CAFile: caFile, Authority: named.PEM()})
	alone("the requests after it", transport, err)
}
