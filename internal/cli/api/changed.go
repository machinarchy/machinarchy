package api

import (
	"encoding/pem"
	"errors"
	"fmt"
	"os"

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
func changedAuthority(server, savedAs, caFile string, err error) error {
	if savedAs == "" || !UnknownAuthority(server, err) {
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

// connectError classifies a failure to reach the endpoint.
func (e Endpoint) connectError(err error) error {
	if e.Authority == nil {
		if alarm := changedAuthority(e.URL, e.SavedAs, e.CAFile, err); alarm != nil {
			return alarm
		}
	}

	return connectError(e.URL, err)
}
