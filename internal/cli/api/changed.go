package api

import (
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"

	"crypto/tls"
	"crypto/x509"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// FingerprintCommand shows the fingerprint of a server's own authority, on the
// server's machine and in the folder of the server.
const FingerprintCommand = "docker compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt | openssl x509 -noout -fingerprint -sha256"

// SavedFingerprint is the fingerprint of the one certificate in a saved CA
// file. It is empty when there is no such file, or it holds none or several.
func SavedFingerprint(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the CA file saved for a server
	if err != nil {
		return ""
	}
	block, rest := pem.Decode(data)
	if block == nil {
		return ""
	}
	if another, _ := pem.Decode(rest); another != nil {
		return ""
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}

	return (&Authority{certificate: certificate}).Fingerprint()
}

// changedAuthority is the alarm of ADR-136 §5, or nil when err is something
// else. A saved server whose certificate now comes from an unknown signer was
// set up anew, or somebody is in between. There is no question, and the new
// fingerprint is not named: it would be pasted without a look at the server.
// Whoever is in between chooses the certificate, so another fault beside the
// signer, such as an old date, does not hide the alarm.
func changedAuthority(server, savedAs, caFile string, only bool, err error) error {
	if savedAs == "" {
		return nil
	}
	onlyFault := UnknownAuthority(server, err)
	if !onlyFault && !otherSigner(caFile, only, err) {
		return nil
	}
	why := "the server was set up anew, or somebody is in between"
	switch fingerprint := SavedFingerprint(caFile); {
	case fingerprint != "":
		why += "; trusted until now (SHA-256): " + fingerprint
	case caFile == "":
		why += "; until now it had a certificate that this computer trusted by itself"
	default:
		why += "; trusted until now: the certificates in " + caFile
	}
	if !onlyFault {
		why += "; also, " + certificateReason(server, err)
	}
	var refused *certificateError
	if !errors.As(err, &refused) {
		refused = &certificateError{cause: err}
	}

	return clierr.Detailed(clierr.ExitUnavailable,
		&certificateError{
			message: fmt.Sprintf("the certificate authority of %s is not the one you trusted for this server", server),
			cause:   refused.cause,
		},
		why,
		"Nothing was sent. Look up the fingerprint on the server's machine, in the folder of the server:\n"+
			"  "+FingerprintCommand+"\n"+
			"then: machinarchy login "+savedAs+" --ca-fingerprint FINGERPRINT")
}

// otherSigner reports whether the certificates that err refused lead to none of
// the authorities that count for the server, whatever else is wrong with them:
// the name is not looked at, and the time is one at which they were valid.
func otherSigner(caFile string, only bool, err error) bool {
	var refused *tls.CertificateVerificationError
	if !errors.As(err, &refused) || len(refused.UnverifiedCertificates) == 0 {
		return false
	}
	pool, poolErr := trustedPool(caFile, only)
	if poolErr != nil {
		return false
	}
	leaf, intermediates := refused.UnverifiedCertificates[0], x509.NewCertPool()
	for _, certificate := range refused.UnverifiedCertificates[1:] {
		intermediates.AddCert(certificate)
	}
	for _, at := range []time.Time{leaf.NotBefore, leaf.NotAfter, time.Now()} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, Intermediates: intermediates, CurrentTime: at,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err == nil {
			return false
		}
	}

	return true
}

// connectError classifies a failure to reach the endpoint.
func (e Endpoint) connectError(err error) error {
	if e.Authority == nil {
		if alarm := changedAuthority(e.URL, e.SavedAs, e.CAFile, e.CAOnly, err); alarm != nil {
			return alarm
		}
	}
	var refused *tls.CertificateVerificationError
	if e.Authority != nil && errors.As(err, &refused) {
		// FetchAuthority has seen a certificate that leads to this authority.
		return clierr.Detailed(clierr.ExitUnavailable,
			&certificateError{message: fmt.Sprintf("the certificate of %s has changed since its authority was checked (%s)", e.URL, certificateReason(e.URL, err)), cause: err},
			"somebody may be in between now",
			"This request was not sent. Sign in from another network, or ask the person who runs the server.")
	}
	if e.CAOnly && errors.As(err, &refused) {
		// The right signer with a bad certificate. Anybody can show an old one of
		// the server, so nothing here may lead to --ca-file, which ends the pin.
		return clierr.Detailed(clierr.ExitUnavailable,
			&certificateError{message: fmt.Sprintf("the certificate of %s is not trusted (%s)", e.URL, certificateReason(e.URL, err)), cause: err},
			"it comes from the authority you trusted, but it has expired, is for another address or has another fault",
			"Nothing was sent. Ask the person who runs the server to look at its certificate, and check the clock of this computer.")
	}

	return connectError(e.URL, err)
}
