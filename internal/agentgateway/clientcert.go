package agentgateway

import "crypto/ed25519"

// ClientCert describes the TLS client certificate of one agent call
// (ADR-069). The transport fills it in after TLS has proven that the caller
// holds the private key; no chain, name or validity date is checked. The zero
// value is a call without a certificate where none is required.
type ClientCert struct {
	// Presented is true when the caller sent a certificate.
	Presented bool
	// Key is its public key; nil when it is not an Ed25519 key.
	Key ed25519.PublicKey
	// Required refuses a call without a certificate.
	Required bool
	// Address is the IP address the call came from, "" when unknown. It is not
	// part of the certificate; it says where a machine is (ADR-134 §2).
	Address string
}

// Certificate check outcomes, also the metric label values.
const (
	certPresented = "presented"
	certMissing   = "missing"
	certMismatch  = "mismatch"
)

// checkClientCert refuses a certificate that does not hold the key of the
// agent the signed message names, and a missing one where it is required.
func (g *Gateway) checkClientCert(method string, cert ClientCert, agentKey ed25519.PublicKey) error {
	outcome, allowed := certPresented, true
	switch {
	case !cert.Presented:
		outcome, allowed = certMissing, !cert.Required
	case !cert.Key.Equal(agentKey):
		outcome, allowed = certMismatch, false
	}
	g.metrics.clientCerts.WithLabelValues(method, outcome).Inc()
	if !allowed {
		g.logger.Warn("agent call refused: client certificate", "method", method, "outcome", outcome)
		return ErrNotAuthorized
	}
	return nil
}
