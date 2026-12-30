package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// ADR-136: a server with an IP address or an inner name has a certificate
// authority of its own, which no computer knows. The server hands out that
// authority's certificate, and a fingerprint, not the way the certificate came,
// decides whether it is trusted.

const (
	authorityPath = "/install/ca.crt"
	// maxAuthorityBytes bounds what is read over the connection without a check.
	maxAuthorityBytes = 64 << 10
)

// ErrNoAuthority says that the server hands out no authority's certificate
// that could be used.
var ErrNoAuthority = errors.New("the server offers no certificate authority")

// ErrOtherAuthority says that the certificate of the server does not lead to
// the authority that it hands out.
var ErrOtherAuthority = errors.New("the certificate does not lead to the offered authority")

// Authority is the certificate of an authority that a server handed out. It has
// been checked, and the server's own certificate leads to it.
type Authority struct {
	certificate *x509.Certificate
}

// PEM is the certificate as it is saved: what was compared and used. It is nil
// for no authority.
func (a *Authority) PEM() []byte {
	if a == nil {
		return nil
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.certificate.Raw})
}

// Fingerprint is the SHA-256 of the whole certificate, written as openssl and
// browsers write it: "4F:0A:…".
func (a *Authority) Fingerprint() string {
	sum := sha256.Sum256(a.certificate.Raw)

	return writeFingerprint(sum[:])
}

// ParseFingerprint reads the SHA-256 fingerprint of a certificate, with or
// without colons, in either case, and gives it as Fingerprint does. A part of
// one is refused: it could be matched by trying.
func ParseFingerprint(text string) (string, error) {
	sum, err := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(text), ":", ""))
	if err != nil || len(sum) != sha256.Size {
		return "", errors.New("not a SHA-256 fingerprint of a certificate: 64 hexadecimal digits, as in 4F:0A:…")
	}

	return writeFingerprint(sum), nil
}

func writeFingerprint(sum []byte) string {
	var out strings.Builder
	for i, b := range sum {
		if i > 0 {
			out.WriteByte(':')
		}
		fmt.Fprintf(&out, "%02X", b)
	}

	return out.String()
}

// FetchAuthority asks the server at e for its authority's certificate and
// connects once more, with the full check and that authority only, to see that
// the server's certificate leads to it and fits the address. It sends no
// password, token or cookie. The caller still has to compare the fingerprint
// before it trusts the result.
func FetchAuthority(ctx context.Context, e Endpoint) (*Authority, error) {
	address, err := url.Parse(strings.TrimRight(e.URL, "/"))
	if err != nil {
		return nil, clierr.Usage(fmt.Errorf("parse the server address: %w", err))
	}
	if address.Scheme != "https" {
		return nil, ErrNoAuthority
	}
	// A name and password in the address would be sent as a sign-in.
	address.User = nil
	e.URL = address.String()
	if err := refuseHTTPSProxy(ctx, e.URL); err != nil {
		return nil, err
	}

	data, err := fetchOfferedCertificate(ctx, e)
	if err != nil {
		return nil, err
	}
	certificate, err := parseAuthority(data, time.Now())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoAuthority, err)
	}

	authority := &Authority{certificate: certificate}
	checked := e
	checked.Authority = authority
	if err := Ping(ctx, checked); err != nil {
		var certificateFault *certificateError
		if !errors.As(err, &certificateFault) {
			return nil, err
		}

		return nil, clierr.Detailed(clierr.ExitUnavailable,
			&certificateError{
				message: fmt.Sprintf("the certificate of %s does not lead to the authority that it hands out (%s)", e.URL, certificateReason(e.URL, certificateFault.cause)),
				cause:   ErrOtherAuthority,
			},
			"something between this computer and the server may be opening the encryption, such as a company proxy, or the server is not set up as it should be",
			"Sign in from another network, or give the authority's certificate yourself:\n  machinarchy login "+e.URL+" --ca-file ca.pem")
	}

	return authority, nil
}

// fetchOfferedCertificate is the only connection of the CLI that does not check
// the server's certificate, and this is all it can do: one GET of one path,
// without a credential, a cookie or a body, following no redirect, reading at
// most maxAuthorityBytes. What it returns is not trusted.
func fetchOfferedCertificate(ctx context.Context, e Endpoint) ([]byte, error) {
	transport, err := clonedTransport()
	if err != nil {
		return nil, err
	}
	// InsecureSkipVerify: the authority is what is being fetched, so nothing
	// can check this connection. Its fingerprint decides (ADR-136 §2).
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} // #nosec G402 -- see above
	transport.DisableKeepAlives = true
	transport.MaxResponseHeaderBytes = maxAuthorityBytes
	client := &http.Client{
		Transport:     transport,
		Timeout:       e.timeout(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL+authorityPath, nil)
	if err != nil {
		return nil, clierr.Usage(fmt.Errorf("build request: %w", err))
	}
	request.Header.Set("User-Agent", defaultUserAgent())

	response, err := client.Do(request)
	if err != nil {
		return nil, connectError(e.URL, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, ErrNoAuthority
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAuthorityBytes+1))
	if err != nil {
		return nil, connectError(e.URL, err)
	}
	if len(data) > maxAuthorityBytes {
		return nil, ErrNoAuthority
	}

	return data, nil
}

// refuseHTTPSProxy stops when the server is reached through a proxy that is
// itself spoken to over TLS. Go uses one set of TLS settings for both, so the
// connections of FetchAuthority would not check the proxy as they should, and
// would send it its password.
func refuseHTTPSProxy(ctx context.Context, server string) error {
	transport, err := clonedTransport()
	if err != nil || transport.Proxy == nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server, nil)
	if err != nil {
		return clierr.Usage(fmt.Errorf("build request: %w", err))
	}
	proxy, err := transport.Proxy(request)
	if err != nil {
		return connectError(server, err)
	}
	if proxy == nil || proxy.Scheme != "https" {
		return nil
	}

	return clierr.Detailed(clierr.ExitUnavailable,
		errors.New("the server's certificate authority cannot be fetched through an https:// proxy"),
		"this computer is set to reach the server through a proxy that is itself spoken to over TLS",
		"Give the authority's certificate yourself:\n  machinarchy login "+server+" --ca-file ca.pem")
}

// parseAuthority takes exactly one certificate of an authority, signed by
// itself and valid at now, and nothing before or after it.
func parseAuthority(data []byte, now time.Time) (*x509.Certificate, error) {
	data = bytes.TrimSpace(data)
	// pem.Decode skips a block it cannot read, so the beginnings are counted.
	if !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) || bytes.Count(data, []byte("-----BEGIN")) != 1 {
		return nil, errors.New("not a certificate")
	}
	block, rest := pem.Decode(data)
	if block == nil || len(rest) != 0 || len(block.Headers) != 0 || block.Type != "CERTIFICATE" {
		return nil, errors.New("not exactly one certificate")
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	switch {
	case !certificate.BasicConstraintsValid || !certificate.IsCA:
		return nil, errors.New("not the certificate of an authority")
	case !bytes.Equal(certificate.RawIssuer, certificate.RawSubject) || certificate.CheckSignatureFrom(certificate) != nil:
		return nil, errors.New("not signed by itself")
	case now.Before(certificate.NotBefore) || now.After(certificate.NotAfter):
		return nil, errors.New("not valid today")
	}

	return certificate, nil
}

// UnknownAuthority reports whether the only fault of the certificate that err
// refused is that this computer does not know who signed it. The words of the
// check do not tell: macOS calls a Caddy certificate of an unknown authority
// only "not trusted", and may say "unknown authority" for a certificate with
// another fault too. So the certificates that the server sent are checked
// again, with the topmost of them taken as trusted: only a chain that is then
// good for this address had no other fault.
func UnknownAuthority(server string, err error) bool {
	var refused *tls.CertificateVerificationError
	if !errors.As(err, &refused) || len(refused.UnverifiedCertificates) == 0 {
		return false
	}
	address, parseErr := url.Parse(server)
	if parseErr != nil {
		return false
	}

	chain := refused.UnverifiedCertificates
	roots, intermediates := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(chain[len(chain)-1])
	for _, certificate := range chain[1:] {
		intermediates.AddCert(certificate)
	}
	// A pool of our own, so this is Go's check on every system.
	_, err = chain[0].Verify(x509.VerifyOptions{DNSName: address.Hostname(), Roots: roots, Intermediates: intermediates})

	return err == nil
}

func (e Endpoint) timeout() time.Duration {
	if e.Timeout <= 0 {
		return profile.DefaultRequestTimeout
	}

	return e.Timeout
}
