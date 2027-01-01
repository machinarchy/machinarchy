package api

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

const (
	installerTimeout  = 15 * time.Second
	maxInstallerBytes = 1 << 20
)

// Installer is what a machine gets that asks for the installer.
type Installer struct {
	SHA256 string
	// RedirectsTo is set when the address answers with a redirect, which the
	// command does not follow.
	RedirectsTo string
}

// FetchInstaller asks for the installer as a machine will: without a
// credential and without following a redirect. With trust it accepts the
// certificates that this server is trusted by, else only those that every
// computer knows.
func FetchInstaller(ctx context.Context, address string, trust *profile.Target) (Installer, error) {
	client := &http.Client{
		Timeout:       installerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if trust != nil {
		transport, err := transportOf(*trust)
		if err != nil {
			return Installer{}, err
		}
		client.Transport = transport
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Installer{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		var asked *url.Error // it repeats the address
		if errors.As(err, &asked) {
			err = asked.Err
		}
		return Installer{}, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		to := response.Header.Get("Location")
		if to == "" {
			to = "another address"
		}
		return Installer{RedirectsTo: to}, nil
	}
	if response.StatusCode != http.StatusOK {
		return Installer{}, fmt.Errorf("it answered %d", response.StatusCode)
	}
	script, err := io.ReadAll(io.LimitReader(response.Body, maxInstallerBytes+1))
	if err != nil {
		return Installer{}, err
	}
	if len(script) > maxInstallerBytes {
		return Installer{}, errors.New("the answer is too large for an installer")
	}
	sum := sha256.Sum256(script)
	return Installer{SHA256: hex.EncodeToString(sum[:])}, nil
}

// CertificateRefused says that a connection failed because of the certificate
// of the other side.
func CertificateRefused(err error) bool {
	var refused *tls.CertificateVerificationError
	return errors.As(err, &refused)
}
