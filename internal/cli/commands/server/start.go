package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// up is how the server is started; it returns when the server is healthy.
var up = []string{"up", "--detach", "--wait"}

// start brings the server up with its first owner, checks the sign-in, and
// starts it again without the owner's password. Every step can be repeated.
func (i *initializer) start(ctx context.Context, p plan, format output.Format) error {
	i.say("Getting the images (Machinarchy %s) ...", p.version)
	// An exact version never changes, so an image that is here is the right one.
	if err := i.docker.show(ctx, i.docker.composeCommand(ctx, true, "pull", "--policy", "missing")); err != nil {
		return i.failed(ctx, "the images could not be fetched", "Look at the lines above, and check that this computer can reach ghcr.io and docker.io.")
	}

	running := false
	if p.started != "" {
		id, err := i.docker.output(ctx, i.docker.composeCommand(ctx, true, "ps", "--quiet", "--status", "running", serverService))
		if err != nil {
			return i.failed(ctx, "docker does not say whether the server runs: "+err.Error(), "")
		}
		running = id != ""
	} else if err := i.mark(&p, startedCheck); err != nil {
		return err
	}
	if !running { // a second container could not have the server's address
		if err := i.checkSettings(ctx); err != nil {
			return err
		}
	}

	if err := i.mark(&p, startedUp); err != nil {
		return err
	}
	i.say("Starting the server ...")
	if err := i.docker.show(ctx, i.docker.composeCommand(ctx, true, up...)); err != nil {
		return i.notStarted(ctx, true)
	}
	var fingerprint string
	if p.site.https == httpsOwn {
		var err error
		if fingerprint, err = i.fetchAuthority(ctx); err != nil {
			return err
		}
	}
	endpoint, reached, err := i.checkSignIn(ctx, p)
	if err != nil {
		return err
	}

	// Once more without the owner's password, so that no container holds it.
	if err := i.docker.show(ctx, i.docker.composeCommand(ctx, false, up...)); err != nil {
		return i.notStarted(ctx, false)
	}

	done := summary{URL: p.site.url(), Username: p.ownerName, Password: p.ownerPassword, Directory: i.dir, Reached: reached,
		CAFile: endpoint.CAFile, CAFingerprint: fingerprint, handsOut: i.handsOutAuthority()}
	if p.ownerChosen {
		done.Password = ""
	}
	out := i.command.OutOrStdout()
	if format == output.FormatTable {
		err = done.print(out, i.factory.StyleFor(out))
	} else {
		printer, perr := i.factory.Printer(out, output.FormatTable)
		if perr != nil {
			return perr
		}
		err = printer.Document(done)
	}
	if err != nil {
		return err
	}
	// Last: until the password was shown, the file is the only place that has it.
	for _, name := range []string{firstStartFile, ownerFile} {
		if err := os.Remove(filepath.Join(i.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return clierr.Newf(clierr.ExitFailure, "Delete it yourself.", "the server runs, but %s could not be deleted: %w", name, err)
		}
	}

	return nil
}

// mark notes how far this folder's server got, for the next try.
func (i *initializer) mark(p *plan, started string) error {
	if p.started == started {
		return nil
	}
	p.started = started

	return fsutil.WriteAtomic(filepath.Join(i.dir, ownerFile), []byte(p.ownerEnv()), 0o700, 0o600)
}

// checkSettings asks the server itself whether it would start with its
// settings (`check-config`, cmd/monolith).
func (i *initializer) checkSettings(ctx context.Context) error {
	_, err := i.docker.output(ctx, i.docker.composeCommand(ctx, true,
		"run", "--rm", "--no-deps", "--no-TTY", serverService, "check-config"))
	if err == nil {
		return nil
	}
	switch mistakes := settingMistakes(err); len(mistakes) {
	case 0:
		return i.failed(ctx, "the settings could not be checked: "+err.Error(), "")
	case 1:
		return i.failed(ctx, "the server does not accept its settings: "+mistakes[0], i.whereToCorrect())
	default:
		return i.failed(ctx, fmt.Sprintf("the server does not accept %d of its settings", len(mistakes)),
			i.whereToCorrect()+"\n  "+strings.Join(mistakes, "\n  "))
	}
}

// settingMistakes returns the lines with which `check-config` refused the
// settings, one for each mistake, and none when it was docker that failed. What
// docker said before them is left out.
func settingMistakes(err error) []string {
	var failure *dockerError
	if !errors.As(err, &failure) {
		return nil
	}
	_, refusal, _ := strings.Cut(failure.said, "The settings are not valid: ")
	var mistakes []string
	for line := range strings.Lines(refusal) {
		if line = sanitize.Bounded(strings.TrimSpace(line), 800); line != "" {
			mistakes = append(mistakes, line)
		}
	}

	return mistakes
}

func (i *initializer) whereToCorrect() string {
	if i.options.file != "" {
		return "Correct them in " + i.options.file + ", or in the file that it names."
	}

	return "Correct them in " + settingsFile + "; a secret is in " + secretsFile + ", the first owner in " + ownerFile + "."
}

// failed says what went wrong and that nothing is lost.
func (i *initializer) failed(ctx context.Context, what, next string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	return clierr.Detailed(clierr.ExitFailure, errors.New(what), "",
		strings.TrimSpace(next+"\nThe files stay in "+shared.ShellQuote(i.dir)+". Then go on with the same command:\n  "+i.again()))
}

const logLines = "20"

// notStarted shows the end of the log, where the reason is.
func (i *initializer) notStarted(ctx context.Context, first bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	logs, err := i.docker.output(ctx, i.docker.composeCommand(ctx, first, "logs", "--no-color", "--tail", logLines))
	if err == nil && logs != "" {
		i.say("\nThe last lines of the log:\n%s\n", sanitize.Text(logs))
	}

	return i.failed(ctx, "the server did not start",
		"Look at the lines above. What they mean: https://github.com/machinarchy/machinarchy/blob/main/docs/operator/install.md#when-it-does-not-start")
}

// authorityPath is where the compose file hands out the certificate of the
// server's own authority (ADR-136 §1).
const authorityPath = "/install/ca.crt"

// tries is how often something is tried that needs a moment after the start.
const tries = 15

func (i *initializer) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(i.pc.pause):
		return nil
	}
}

// fetchAuthority copies the certificate of Caddy's own authority, never its
// key, next to the files, and returns its fingerprint. It comes out of the
// container on this computer, so nobody can stand between. Caddy makes it just
// after its start.
func (i *initializer) fetchAuthority(ctx context.Context) (string, error) {
	target := filepath.Join(i.dir, authorityFile)
	for try := 1; ; try++ {
		_, err := i.docker.output(ctx, i.docker.composeCommand(ctx, true, "cp",
			proxyService+":/data/caddy/pki/authorities/local/root.crt", authorityFile))
		if err == nil {
			if fingerprint := api.SavedFingerprint(target); fingerprint != "" {
				return fingerprint, os.Chmod(target, 0o600)
			}
			err = errors.New("it is not one certificate")
		}
		if try == tries {
			return "", i.failed(ctx, "the certificate of the server could not be read: "+err.Error(), "")
		}
		if err := i.wait(ctx); err != nil {
			return "", err
		}
	}
}

// handsOutAuthority reports whether another computer can fetch the authority's
// certificate, which --ca-fingerprint needs. An unfinished folder of an older
// command has a compose file without it.
func (i *initializer) handsOutAuthority() bool {
	compose, err := readSmall(filepath.Join(i.dir, composeFile))

	return err == nil && strings.Contains(string(compose), "handle "+authorityPath+" ")
}

// checkSignIn signs in as the new owner through the public API, and returns
// how it did. reached is false when the address does not lead to the server
// from here, which can be right: a public name may work only from outside, or
// not yet. The owner exists then too, because the server makes it before it
// says that it is healthy.
func (i *initializer) checkSignIn(ctx context.Context, p plan) (endpoint api.Endpoint, reached bool, err error) {
	endpoint = api.Endpoint{URL: p.site.url(), Timeout: 5 * time.Second}
	authority := filepath.Join(i.dir, authorityFile)
	switch p.site.https {
	case httpsOwn:
		endpoint.CAFile = authority
	case httpsProxy:
		// The proxy may not know the server yet, so ask the server itself.
		direct := api.Endpoint{URL: "http://" + loopback + ":" + strconv.Itoa(p.site.proxyPort), Timeout: endpoint.Timeout}
		if err := i.signIn(ctx, p, direct, tries); err != nil {
			return endpoint, false, i.signInFailed(ctx, err)
		}
		if err := i.signIn(ctx, p, endpoint, 1); err != nil {
			i.say("The server runs, but %s does not lead to it from here yet: %s", endpoint.URL, sanitize.Line(err.Error()))
			i.say("Check the proxy: https://github.com/machinarchy/machinarchy/blob/main/docs/operator/settings.md#behind-a-reverse-proxy")

			return endpoint, false, ctx.Err()
		}

		return endpoint, true, nil
	case httpsCertificate:
		if i.signIn(ctx, p, endpoint, 1) == nil {
			return endpoint, true, nil
		}
		// This computer may not know who signed it: trust exactly this one.
		if err := fsutil.WriteAtomic(authority, []byte(p.secrets[tlsCert]+"\n"), 0o700, 0o600); err != nil {
			return endpoint, false, err
		}
		endpoint.CAFile = authority
	}

	err = i.signIn(ctx, p, endpoint, tries)
	switch {
	case err == nil:
		return endpoint, true, nil
	case ctx.Err() != nil || clierr.ExitCode(err) == clierr.ExitAuth:
		return endpoint, false, i.signInFailed(ctx, err)
	}
	i.say("The server runs, but this computer cannot open %s: %s", p.site.url(), sanitize.Line(err.Error()))
	if p.site.local() {
		return endpoint, false, i.failed(ctx, "the sign-in could not be checked", "")
	}
	i.say("Check that the address leads to this computer and that ports 80 and 443 are open. Caddy says more: docker compose logs caddy")

	return endpoint, false, nil
}

// signIn tries to sign in and ends the session again. A wrong password is not
// tried twice.
func (i *initializer) signIn(ctx context.Context, p plan, endpoint api.Endpoint, times int) error {
	for try := 1; ; try++ {
		result, err := i.pc.login(ctx, endpoint, p.ownerName, p.ownerPassword)
		if err == nil {
			i.endSession(ctx, endpoint, result.Token)

			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if try == times || clierr.ExitCode(err) == clierr.ExitAuth {
			return err
		}
		if err := i.wait(ctx); err != nil {
			return err
		}
	}
}

func (i *initializer) signInFailed(ctx context.Context, err error) error {
	if clierr.ExitCode(err) != clierr.ExitAuth {
		return i.failed(ctx, "the sign-in could not be checked: "+sanitize.Line(err.Error()), "")
	}

	return i.failed(ctx, "the server runs, but its owner has another name or password than "+ownerFile+" says",
		"If you changed the password already, you are done: delete "+ownerFile+" and "+firstStartFile+
			", then run `docker compose up --detach --wait` in the folder.\n"+
			"If the PostgreSQL database holds an earlier server, its owners are still there, and it needs its own encryption secret.")
}
