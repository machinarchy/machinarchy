package agentgateway

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// PinnedServerProtocol is what an agent offers beside h2 when it accepts a
// certificate that the controller key signed. It is never chosen (ADR-135 §1).
const PinnedServerProtocol = "machinarchy-pinned"

// pinnedServerName is how such an agent knows the own certificate.
const pinnedServerName = "machinarchy-agent-gateway"

const (
	ownCertificateLife  = 7 * 24 * time.Hour
	ownCertificateRenew = 24 * time.Hour
	ownCertificateRetry = time.Minute
)

// ServerCertificates chooses the certificate of the agent port: one that the
// controller key signed for agents that ask for it or when there are no files,
// else the files. The private key of the own one is only in memory.
type ServerCertificates struct {
	gateway *Gateway
	files   *tls.Certificate

	mu       sync.Mutex
	own      *tls.Certificate
	made     time.Time
	retry    time.Time
	signedBy ed25519.PublicKey
}

// NewServerCertificates takes the certificate files, or nil without any, and
// says through registerer when the certificates in use end.
func (g *Gateway) NewServerCertificates(files *tls.Certificate, registerer prometheus.Registerer) *ServerCertificates {
	s := &ServerCertificates{gateway: g, files: files}
	s.register(registerer, "own", func() float64 {
		certificate, err := s.current()
		if err != nil {
			return 0
		}
		return float64(certificate.Leaf.NotAfter.Unix())
	})
	if files != nil && files.Leaf != nil {
		ends := float64(files.Leaf.NotAfter.Unix())
		s.register(registerer, "files", func() float64 { return ends })
	}
	return s
}

func (s *ServerCertificates) register(registerer prometheus.Registerer, certificate string, value func() float64) {
	if registerer == nil {
		return
	}
	gauge := prometheus.NewGaugeFunc(prometheus.GaugeOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
		Name: "certificate_not_after_seconds", Help: "When the certificate of the agent port ends, as a Unix time.",
		ConstLabels: prometheus.Labels{"certificate": certificate}}, value)
	if err := registerer.Register(gauge); err != nil {
		var already prometheus.AlreadyRegisteredError
		if !errors.As(err, &already) {
			panic(err) // programming error: conflicting metric definitions
		}
	}
}

// Get is tls.Config.GetCertificate.
func (s *ServerCertificates) Get(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if s.files != nil && !slices.Contains(hello.SupportedProtos, PinnedServerProtocol) {
		return s.files, nil
	}
	return s.current()
}

// current is the own certificate, made anew every day and at once when another
// signing key is active. If the signer fails, the one in use stays while it is
// valid and its key still active.
func (s *ServerCertificates) current() (*tls.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.gateway.now()
	signer := s.gateway.signer() // one key for this certificate
	key, ok := signer.Public().(ed25519.PublicKey)
	if !ok || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("make the certificate of the agent port: no active signing key")
	}
	usable := s.own != nil && key.Equal(s.signedBy) && now.Before(s.own.Leaf.NotAfter)
	if usable && ((now.Sub(s.made) < ownCertificateRenew && !now.Before(s.made)) || now.Before(s.retry)) {
		return s.own, nil
	}
	certificate, err := ownCertificate(signer, now)
	if err != nil {
		if !usable {
			return nil, fmt.Errorf("make the certificate of the agent port: %w", err)
		}
		s.retry = now.Add(ownCertificateRetry)
		s.gateway.logger.Warn("could not renew the certificate of the agent port; the one in use stays",
			"notAfter", s.own.Leaf.NotAfter, "error", err)
		return s.own, nil
	}
	s.own, s.made, s.retry, s.signedBy = certificate, now, time.Time{}, key
	return s.own, nil
}

// ownCertificate is a new key in memory, signed with the key agents pin. What
// is signed is DER and starts unlike every protocol message.
func ownCertificate(signer crypto.Signer, now time.Time) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: pinnedServerName},
		DNSNames: []string{pinnedServerName}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(ownCertificateLife),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	issuer := &x509.Certificate{Subject: pkix.Name{CommonName: "machinarchy-controller"},
		PublicKey: signer.Public(), PublicKeyAlgorithm: x509.Ed25519}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, key.Public(), signer)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, nil
}
