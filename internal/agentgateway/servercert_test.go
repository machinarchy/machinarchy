package agentgateway

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

// switchSigner is a controller key that can change or fail, and keeps what it
// was last asked to sign.
type switchSigner struct {
	key  ed25519.PrivateKey
	fail bool
	last []byte
}

func (s *switchSigner) Public() crypto.PublicKey { return s.key.Public() }

func (s *switchSigner) Sign(r io.Reader, message []byte, opts crypto.SignerOpts) ([]byte, error) {
	if s.fail {
		return nil, errors.New("signer unavailable")
	}
	s.last = slices.Clone(message)
	return s.key.Sign(r, message, opts)
}

func newSigner(t *testing.T) *switchSigner {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &switchSigner{key: key}
}

func certGateway(signer crypto.Signer, now *time.Time) *Gateway {
	return &Gateway{cfg: Config{Signer: signer}, logger: slog.Default(), now: func() time.Time { return *now }}
}

var pinnedHello = &tls.ClientHelloInfo{SupportedProtos: []string{"h2", PinnedServerProtocol}}

func mustGet(t *testing.T, s *ServerCertificates, hello *tls.ClientHelloInfo) *tls.Certificate {
	t.Helper()
	certificate, err := s.Get(hello)
	if err != nil {
		t.Fatal(err)
	}
	return certificate
}

func signedBy(leaf *x509.Certificate, key crypto.PublicKey) bool {
	issuer := &x509.Certificate{PublicKey: key, PublicKeyAlgorithm: x509.Ed25519}
	return issuer.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

func TestServerCertificatesChoice(t *testing.T) {
	signer, now := newSigner(t), time.Now()
	files := &tls.Certificate{Certificate: [][]byte{{1}}, Leaf: &x509.Certificate{NotAfter: now.Add(time.Hour)}}
	withFiles := certGateway(signer, &now).NewServerCertificates(files, nil)
	old := &tls.ClientHelloInfo{SupportedProtos: []string{"h2"}}
	if mustGet(t, withFiles, old) != files {
		t.Fatal("an agent that does not ask for the own certificate must get the files")
	}
	own := mustGet(t, withFiles, pinnedHello)
	if own == files || !signedBy(own.Leaf, signer.Public()) {
		t.Fatal("a new agent must get a certificate signed by the controller key")
	}
	without := certGateway(signer, &now).NewServerCertificates(nil, nil)
	if !signedBy(mustGet(t, without, old).Leaf, signer.Public()) {
		t.Fatal("without files every agent gets the own certificate")
	}
}

func TestServerCertificatesOwn(t *testing.T) {
	signer, now := newSigner(t), time.Now()
	certificates := certGateway(signer, &now).NewServerCertificates(nil, nil)
	first := mustGet(t, certificates, pinnedHello)
	leaf := first.Leaf
	if !slices.Equal(leaf.DNSNames, []string{"machinarchy-agent-gateway"}) || leaf.IsCA ||
		!slices.Equal(leaf.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) {
		t.Fatalf("leaf = %v ca=%v usage=%v", leaf.DNSNames, leaf.IsCA, leaf.ExtKeyUsage)
	}
	if life := leaf.NotAfter.Sub(now); life > 7*24*time.Hour || life < 7*24*time.Hour-time.Minute {
		t.Fatalf("life = %v, want 7 days", life)
	}
	now = now.Add(23 * time.Hour)
	if mustGet(t, certificates, pinnedHello) != first {
		t.Fatal("made again within a day")
	}
	now = now.Add(2 * time.Hour)
	daily := mustGet(t, certificates, pinnedHello)
	if daily == first {
		t.Fatal("not made again after a day")
	}
	// Another signing key becomes active.
	signer.key = newSigner(t).key
	rotated := mustGet(t, certificates, pinnedHello)
	if rotated == daily || !signedBy(rotated.Leaf, signer.Public()) {
		t.Fatal("not made again when the signing key changed")
	}
	// Two servers with one key have two private keys.
	other := mustGet(t, certGateway(signer, &now).NewServerCertificates(nil, nil), pinnedHello)
	if other.PrivateKey.(interface{ Equal(crypto.PrivateKey) bool }).Equal(rotated.PrivateKey) {
		t.Fatal("two servers share a private key")
	}
}

func TestServerCertificatesSignerFailure(t *testing.T) {
	signer, now := newSigner(t), time.Now()
	certificates := certGateway(signer, &now).NewServerCertificates(nil, nil)
	first := mustGet(t, certificates, pinnedHello)
	signer.fail = true
	now = now.Add(25 * time.Hour)
	if mustGet(t, certificates, pinnedHello) != first {
		t.Fatal("a signer that fails must leave the valid certificate in use")
	}
	now = now.Add(8 * 24 * time.Hour)
	if _, err := certificates.Get(pinnedHello); err == nil {
		t.Fatal("an expired certificate was served")
	}
	// A certificate of the old key is not served after the key changed.
	signer.fail = false
	mustGet(t, certificates, pinnedHello)
	signer.key, signer.fail = newSigner(t).key, true
	if _, err := certificates.Get(pinnedHello); err == nil {
		t.Fatal("a certificate of the replaced key was served")
	}
}

// A message can never pass as a certificate, or the other way round.
func TestServerCertificateIsNoMessage(t *testing.T) {
	signer, now := newSigner(t), time.Now()
	leaf := mustGet(t, certGateway(signer, &now).NewServerCertificates(nil, nil), pinnedHello).Leaf
	certificateInput := slices.Clone(signer.last)
	if _, err := agentv1.SealWith(signer, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "r", AgentID: "a", LeaseID: "l", AgentVersion: "1.0.0", SentAt: now}); err != nil {
		t.Fatal(err)
	}
	messageInput := signer.last
	// A certificate is signed over a DER sequence, a message over the text of
	// the protocol: neither input can be the other.
	if certificateInput[0] != 0x30 || string(messageInput[:len("machinarchy-agent/v1")]) != "machinarchy-agent/v1" {
		t.Fatalf("inputs start with %x and %q", certificateInput[0], messageInput[:20])
	}
	if _, err := x509.ParseCertificate(messageInput); err == nil {
		t.Fatal("a message parsed as a certificate")
	}
	forged := *leaf
	forged.RawTBSCertificate = messageInput
	if signedBy(&forged, signer.Public()) {
		t.Fatal("the signature of a certificate fits a message")
	}
	if ed25519.Verify(signer.key.Public().(ed25519.PublicKey), messageInput, leaf.Signature) {
		t.Fatal("the certificate signature verifies a message")
	}
}

func TestServerCertificateMetric(t *testing.T) {
	signer, now := newSigner(t), time.Now()
	registry := prometheus.NewRegistry()
	files := &tls.Certificate{Leaf: &x509.Certificate{NotAfter: time.Unix(1000, 0)}}
	certificates := certGateway(signer, &now).NewServerCertificates(files, registry)
	gather := func() map[string]float64 {
		t.Helper()
		families, err := registry.Gather()
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]float64{}
		for _, family := range families {
			if family.GetName() == "machinarchy_agent_gateway_certificate_not_after_seconds" {
				for _, m := range family.Metric {
					values[m.Label[0].GetValue()] = m.GetGauge().GetValue()
				}
			}
		}
		return values
	}
	values := gather()
	own := mustGet(t, certificates, pinnedHello).Leaf.NotAfter
	if values["files"] != 1000 || values["own"] != float64(own.Unix()) {
		t.Fatalf("metric = %v, own ends %d", values, own.Unix())
	}
	// Scraping makes the daily certificate too, so a server without new
	// connections does not report an end that means nothing.
	now = now.Add(9 * 24 * time.Hour)
	if got := gather()["own"]; got <= float64(now.Unix()) {
		t.Fatalf("own = %v, want a certificate that is valid at %d", got, now.Unix())
	}
}
