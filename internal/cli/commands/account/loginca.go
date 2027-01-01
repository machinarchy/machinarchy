package account

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// authorityWithFingerprint gets the authority that the server hands out and
// compares it (ADR-136 §4). Nothing secret has been asked for or sent yet.
// expectsOwn: a certificate that the computer trusts would be a surprise here.
func authorityWithFingerprint(ctx context.Context, endpoint api.Endpoint, fingerprint string, expectsOwn bool) (*api.Authority, error) {
	// What the computer or a saved file trusts has no say here.
	plain := api.Endpoint{URL: endpoint.URL, Timeout: endpoint.Timeout}
	authority, err := api.FetchAuthority(ctx, plain)
	if err == nil {
		if authority.Fingerprint() != fingerprint {
			// The one offered is not named: it would be pasted without a look
			// at the server.
			return nil, otherFingerprint(endpoint.URL)
		}

		return authority, nil
	}
	if !errors.Is(err, api.ErrNoAuthority) && !errors.Is(err, api.ErrOtherAuthority) {
		return nil, err
	}
	// The flag must never pass without having checked something.
	if api.Ping(ctx, plain) == nil {
		// A proxy that opens the encryption looks like this too, and chooses
		// whether an authority is offered, so going on without the flag is no
		// advice here.
		if expectsOwn || errors.Is(err, api.ErrOtherAuthority) {
			return nil, clierr.Detailed(clierr.ExitUnavailable,
				fmt.Errorf("the certificate of %s does not come from an authority with this fingerprint, but from another one that this computer trusts", endpoint.URL),
				"the server has a public certificate or one of your company now, or something in between opens the encryption, such as a company proxy",
				"Nothing was sent. Ask the person who runs the server which certificate it has.")
		}

		return nil, clierr.Detailed(clierr.ExitUsage,
			fmt.Errorf("--ca-fingerprint is not needed for %s: this computer trusts its certificate", endpoint.URL), "",
			"machinarchy login "+endpoint.URL)
	}
	if endpoint.CAOnly {
		return nil, noAuthorityForPin(endpoint.URL, err)
	}
	if errors.Is(err, api.ErrNoAuthority) {
		return nil, clierr.Detailed(clierr.ExitUnavailable,
			fmt.Errorf("%s does not hand out a certificate authority", endpoint.URL),
			"its docker-compose.yml may be an older one, or another proxy stands in front of it",
			"Fetch the newer compose file, or give the certificate of the authority:\n  machinarchy login "+endpoint.URL+" --ca-file ca.pem")
	}

	return nil, err
}

// noAuthorityForPin says why no authority could be checked for a server with a
// pin. Whoever is in between can cause it, and the alarm names the flag, so
// nothing here leads to --ca-file, which ends the pin.
func noAuthorityForPin(server string, err error) error {
	what := fmt.Errorf("%s does not hand out a certificate authority that can be checked", server)
	if errors.Is(err, api.ErrOtherAuthority) {
		what = errors.New(err.Error()) // without the advice that came with it
	}

	return clierr.Detailed(clierr.ExitUnavailable, what,
		"the certificate of the server has expired or has another fault, its docker-compose.yml is an older one, or somebody is in between",
		"Nothing was sent. Ask the person who runs the server to look at its certificate, or sign in from another network.")
}

// otherFingerprint says that the offered authority is not the one that was
// named.
func otherFingerprint(server string) error {
	return clierr.Detailed(clierr.ExitUnavailable,
		fmt.Errorf("the certificate authority of %s is not the one with this fingerprint", server),
		"the server was set up anew, the fingerprint belongs to another server, or somebody is in between",
		"`machinarchy server init` shows the fingerprint when it sets up a server. To look it up on the server's machine, in the folder of the server:\n"+
			"  "+api.FingerprintCommand)
}

// askAboutAuthority shows the fingerprint of the authority that the server
// hands out and lets the person decide, as SSH does (ADR-136 §3). It returns
// nil and no error when the server offers none. Only "yes" or the whole
// fingerprint goes on; no flag answers for the person. The name in the
// certificate is not shown, because anybody can choose it.
func askAboutAuthority(ctx context.Context, p *ui.Prompter, out io.Writer, style ui.Style, endpoint api.Endpoint) (*api.Authority, error) {
	authority, err := api.FetchAuthority(ctx, endpoint)
	if errors.Is(err, api.ErrNoAuthority) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	question := ui.Render(msg.Get("auth.own_authority"), style) +
		"\n  Fingerprint of its authority (SHA-256):\n  " + authority.Fingerprint() + "\n\n" +
		ui.Render(msg.Get("auth.compare_fingerprint"), style) +
		"\nOn the server's machine, in the folder of the server, this shows it:\n  " + api.FingerprintCommand + "\n\n"
	if _, err := io.WriteString(out, question); err != nil {
		return nil, err
	}
	answer, err := p.Line("Type yes if it is the same, or paste the fingerprint from the server", "")
	if err != nil {
		return nil, err
	}
	if answer == "yes" {
		return authority, nil
	}
	if pasted, err := api.ParseFingerprint(answer); err == nil {
		if pasted == authority.Fingerprint() {
			return authority, nil
		}

		return nil, otherFingerprint(endpoint.URL)
	}

	return nil, clierr.Detailed(clierr.ExitUnavailable,
		fmt.Errorf("the certificate authority of %s was not confirmed; nothing was saved", endpoint.URL), "",
		"machinarchy login "+endpoint.URL+" --ca-fingerprint FINGERPRINT")
}

// dropCredentialsOfAnotherAuthority removes what is saved for a server when
// the sign-in that has just worked trusts an authority that the saved file,
// previous, does not hold, or that ends a pin: then what the computer trusts
// counts too. A sign-in that names no authority keeps the saved one.
func dropCredentialsOfAnotherAuthority(f *cli.Factory, name, previous string, pinned bool, o loginOptions) error {
	var now []byte
	switch {
	case o.forgetCA, pinned && o.caFile != "":
		if f.Credentials() == nil {
			return errors.New("no credential store is available")
		}

		return f.Credentials().Delete(name)
	case o.authority != nil:
		now = o.authority.PEM()
	case o.caFile != "":
		data, err := os.ReadFile(o.caFile) // #nosec G304 -- the CA file the person chose with --ca-file
		if err != nil {
			return fmt.Errorf("read the CA file: %w", err)
		}
		now = data
	default:
		return nil
	}
	before := certificatesIn(previous)
	for certificate := range certificatesOf(now) {
		if !before[certificate] {
			if f.Credentials() == nil {
				return errors.New("no credential store is available")
			}

			return f.Credentials().Delete(name)
		}
	}

	return nil
}

// certificatesIn is the certificates of a saved CA file; none when there is no
// file.
func certificatesIn(path string) map[string]bool {
	data, err := os.ReadFile(path) // #nosec G304 -- the CA file saved for a server
	if path == "" || err != nil {
		return nil
	}

	return certificatesOf(data)
}

func certificatesOf(data []byte) map[string]bool {
	certificates := map[string]bool{}
	for block, rest := pem.Decode(data); block != nil; block, rest = pem.Decode(rest) {
		certificates[string(block.Bytes)] = true
	}

	return certificates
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
