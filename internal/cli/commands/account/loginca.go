package account

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// authorityWithFingerprint gets the authority that the server hands out and
// compares it (ADR-136 §4). Nothing secret has been asked for or sent yet.
func authorityWithFingerprint(ctx context.Context, endpoint api.Endpoint, fingerprint string) (*api.Authority, error) {
	// What the computer or a saved file trusts has no say here.
	plain := api.Endpoint{URL: endpoint.URL, Timeout: endpoint.Timeout}
	authority, err := api.FetchAuthority(ctx, plain)
	if err == nil {
		if authority.Fingerprint() != fingerprint {
			// The one offered is not named: it would be pasted without a look
			// at the server.
			return nil, clierr.Detailed(clierr.ExitUnavailable,
				fmt.Errorf("the certificate authority of %s is not the one with this fingerprint", endpoint.URL),
				"the server was set up anew, the fingerprint belongs to another server, or somebody is in between",
				"Look up the fingerprint on the server's machine, in the folder of the server:\n"+
					"  docker compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt | openssl x509 -noout -fingerprint -sha256")
		}

		return authority, nil
	}
	if !errors.Is(err, api.ErrNoAuthority) && !errors.Is(err, api.ErrOtherAuthority) {
		return nil, err
	}
	// The flag must never pass without having checked something.
	if api.Ping(ctx, plain) == nil {
		return nil, clierr.Detailed(clierr.ExitUsage,
			fmt.Errorf("--ca-fingerprint is not needed for %s: this computer trusts its certificate", endpoint.URL), "",
			"machinarchy login "+endpoint.URL)
	}
	if errors.Is(err, api.ErrNoAuthority) {
		return nil, clierr.Detailed(clierr.ExitUnavailable,
			fmt.Errorf("%s does not hand out a certificate authority", endpoint.URL),
			"its docker-compose.yml may be an older one, or another proxy stands in front of it",
			"Fetch the newer compose file, or give the certificate of the authority:\n  machinarchy login "+endpoint.URL+" --ca-file ca.pem")
	}

	return nil, err
}

// copyCA copies a CA file to ca/NAME.pem next to the config file, 0600, and
// returns the path relative to the config directory.
func copyCA(store *profile.Store, name, source string) (string, error) {
	data, err := os.ReadFile(source) // #nosec G304 -- the CA file the person chose with --ca-file
	if err != nil {
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("read the CA file %q: %w", source, err), "", "Check the path.")
	}
	if !bytes.Contains(data, []byte("BEGIN CERTIFICATE")) {
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("the CA file %q holds no PEM certificate", source), "",
			"Give a PEM file with the certificate of your server's CA.")
	}

	return writeCA(store, name, data)
}

// writeCA writes the authority of a server to ca/NAME.pem, 0600.
func writeCA(store *profile.Store, name string, data []byte) (string, error) {
	relative := filepath.Join("ca", name+".pem")
	if err := fsutil.WriteAtomic(store.CAPath(relative), data, 0o700, 0o600); err != nil {
		return "", fmt.Errorf("save the CA file: %w", err)
	}

	return relative, nil
}
