package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// endpointOf is the server to sign in to, with the authorities that count for
// it: those of the flags, else the saved ones.
func endpointOf(store *profile.Store, target loginTarget, o loginOptions) api.Endpoint {
	endpoint := api.Endpoint{URL: target.url, Timeout: requestTimeout(store), CAFile: store.CAPath(target.server.CAFile), CAOnly: target.server.CAOnly}
	switch {
	case o.caFile != "":
		endpoint.CAFile, endpoint.CAOnly = o.caFile, false
	case o.forgetCA:
		endpoint.CAFile, endpoint.CAOnly = "", false
	case target.existing:
		// Another signer than before is an alarm (ADR-136 §5). With --ca-file
		// or --forget-ca the person replaces the authority.
		endpoint.SavedAs = target.name
	default:
		endpoint.SavedAs = target.pinnedBy
	}

	return endpoint
}

// warnWithoutPin says, before a password is asked for, that --ca-file ends the
// pin of a saved server, or that a new one at a pinned address goes without it.
func warnWithoutPin(out io.Writer, f *cli.Factory, target loginTarget, o loginOptions) error {
	id, server := "auth.pin_ends", target.name
	if !target.existing {
		id, server = "auth.pin_unused", target.pinnedBy
	}
	if o.caFile == "" || !target.server.CAOnly {
		return nil
	}
	_, err := fmt.Fprint(out, ui.Render(msg.Get(id).With(msg.Vars{"server": server}), f.Style()))

	return err
}

// reach checks that the server answers, over a connection that is trusted
// before anything secret is asked for. When the server's own authority is what
// makes it trusted, because its fingerprint was given or confirmed, endpoint
// gets it and it is returned to be saved.
func reach(ctx context.Context, command *cobra.Command, f *cli.Factory, p *ui.Prompter, target loginTarget, o loginOptions, endpoint *api.Endpoint) (authority *api.Authority, err error) {
	errOut := command.ErrOrStderr()
	if o.caFingerprint != "" && !strings.HasPrefix(target.url, "https://") {
		return nil, clierr.Usagef("--ca-fingerprint needs an https:// address, not %s", target.url)
	}
	if _, err := fmt.Fprintf(errOut, "Checking %s ... ", target.url); err != nil {
		return nil, err
	}
	switch {
	case o.caFingerprint != "":
		authority, err = authorityWithFingerprint(ctx, *endpoint, o.caFingerprint, expectsOwnAuthority(target))
	default:
		err = api.Ping(ctx, *endpoint)
		if err != nil && mayAsk(p, target, o, err) {
			if _, printErr := fmt.Fprintln(errOut); printErr != nil {
				return nil, printErr
			}
			offered, askErr := askAboutAuthority(ctx, p, errOut, f.Style(), *endpoint)
			if askErr != nil {
				return nil, askErr
			}
			if offered != nil {
				authority, err = offered, nil
			}
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut)

		return nil, err
	}
	if authority != nil {
		endpoint.CAFile, endpoint.CAOnly, endpoint.Authority = "", false, authority
	}

	return authority, nil
}

// expectsOwnAuthority says that a certificate which the computer trusts is a
// surprise at this address: an authority is saved for it, or no public one signs
// for such an address.
func expectsOwnAuthority(target loginTarget) bool {
	address, err := url.Parse(target.url)

	return err != nil || target.server.CAFile != "" || target.sameAddress || profile.IsInner(address.Hostname())
}

// chooseServer works out which server to sign in to: the argument (a saved name
// or an address), the active server when there is no argument, or the answer
// to a question.
func chooseServer(p *ui.Prompter, store *profile.Store, o loginOptions) (loginTarget, error) {
	argument := strings.TrimSpace(o.serverArgument)

	if argument == "" && store.ActiveName() != "" {
		if saved, ok := store.Server(store.ActiveName()); ok {
			return loginTarget{name: store.ActiveName(), url: saved.URL, server: applyFlags(saved, o), existing: true}, nil
		}
	}

	if argument == "" {
		answer, err := p.Line("Server address (for example https://machinarchy.example.com)", "")
		if errors.Is(err, ui.ErrNoInput) {
			return loginTarget{}, clierr.Detailed(clierr.ExitUsage, errors.New("the server address is required when nothing can be asked"), "",
				"machinarchy login https://your-server")
		}
		if err != nil {
			return loginTarget{}, err
		}
		argument = answer
	}

	if saved, ok := store.Server(argument); ok {
		return loginTarget{name: argument, url: saved.URL, server: applyFlags(saved, o), existing: true}, nil
	}

	address, err := profile.NormalizeURL(argument)
	if err != nil {
		return loginTarget{}, err
	}
	if name, saved, ok := store.SavedAt(address); ok {
		return loginTarget{name: name, url: saved.URL, server: applyFlags(saved, o), existing: true}, nil
	}

	target := loginTarget{url: address, server: applyFlags(profile.Server{URL: address}, o)}
	for _, name := range store.ServerNames() {
		saved, _ := store.Server(name)
		target.sameAddress = target.sameAddress || profile.SameAddress(saved.URL, address)
	}
	// A pin is for the address, so another path does not go past it.
	if name, pinned, ok := store.PinnedAt(address); ok {
		target.pinnedBy = name
		target.server.CAFile, target.server.CAOnly = pinned.CAFile, true
	}

	return target, nil
}

func applyFlags(server profile.Server, o loginOptions) profile.Server {
	if o.insecureHTTP {
		server.InsecureHTTP = true
	}

	return server
}

// mayAsk says whether the person may decide about the server's authority
// (ADR-136 §3): the only fault of the certificate is that its signer is
// unknown, the address is one that can have no public certificate, the server
// is not saved yet, under another path neither, no authority was given, and
// there is somebody to ask. For every other name a new certificate is an alarm and not a question.
func mayAsk(p *ui.Prompter, target loginTarget, o loginOptions, err error) bool {
	address, parseErr := url.Parse(target.url)

	return p.Interactive && !target.existing && !target.sameAddress && o.caFile == "" && parseErr == nil &&
		profile.IsInner(address.Hostname()) && api.UnknownAuthority(target.url, err)
}

// chooseName decides what a new server is saved as.
func chooseName(p *ui.Prompter, store *profile.Store, target *loginTarget, o loginOptions) error {
	if target.existing {
		if o.name != "" && o.name != target.name {
			return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("%s is already saved as %q", target.url, target.name), "",
				"machinarchy login "+target.name)
		}

		return nil
	}

	name := o.name
	if name == "" {
		name = profile.DefaultServerName(target.url)
		if answer, err := p.Line("Name for this server", name); err == nil {
			name = answer
		} else if !errors.Is(err, ui.ErrNoInput) {
			return err
		}
	}
	if _, taken := store.Server(name); taken {
		return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("a server called %q is already saved for a different address", name), "",
			"machinarchy login "+target.url+" --name OTHER-NAME")
	}
	if err := profile.ValidateServerName(name); err != nil {
		return err
	}
	target.name = name

	return nil
}
