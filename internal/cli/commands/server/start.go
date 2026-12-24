package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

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
	local := p.site.local()

	i.say("Getting the images (Machinarchy %s) ...", p.version)
	// An exact version never changes, so an image that is here is the right one.
	if err := i.docker.show(ctx, i.docker.composeCommand(ctx, local, true, "pull", "--policy", "missing")); err != nil {
		return i.failed(ctx, "the images could not be fetched", "Look at the lines above, and check that this computer can reach ghcr.io and docker.io.")
	}

	running := false
	if p.started {
		id, err := i.docker.output(ctx, i.docker.composeCommand(ctx, local, true, "ps", "--quiet", "--status", "running", serverService))
		if err != nil {
			return i.failed(ctx, "docker does not say whether the server runs: "+err.Error(), "")
		}
		running = id != ""
	} else {
		// From here on the volumes are this server's.
		p.started = true
		if err := fsutil.WriteAtomic(filepath.Join(i.dir, ownerFile), []byte(p.ownerEnv()), 0o700, 0o600); err != nil {
			return err
		}
	}
	if !running { // a second container could not have the server's address
		if err := i.checkSettings(ctx, local); err != nil {
			return err
		}
	}

	i.say("Starting the server ...")
	if err := i.docker.show(ctx, i.docker.composeCommand(ctx, local, true, up...)); err != nil {
		return i.notStarted(ctx, local, true)
	}
	if p.site.ownAuthority {
		if err := i.fetchAuthority(ctx); err != nil {
			return err
		}
	}
	reached, err := i.checkSignIn(ctx, p)
	if err != nil {
		return err
	}

	// Once more without the owner's password, so that no container holds it.
	if err := i.docker.show(ctx, i.docker.composeCommand(ctx, local, false, up...)); err != nil {
		return i.notStarted(ctx, local, false)
	}

	done := summary{URL: p.site.url(), Username: owner, Password: p.ownerPassword, Directory: i.dir, CAFile: i.endpoint(p).CAFile, Reached: reached}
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

// checkSettings asks the server itself whether it would start with its
// settings (`check-config`, cmd/monolith).
func (i *initializer) checkSettings(ctx context.Context, local bool) error {
	_, err := i.docker.output(ctx, i.docker.composeCommand(ctx, local, true,
		"run", "--rm", "--no-deps", "--no-TTY", serverService, "check-config"))
	if err == nil {
		return nil
	}
	if _, reason, found := strings.Cut(err.Error(), "The settings are not valid: "); found {
		return i.failed(ctx, "the server does not accept its settings: "+reason, "Correct them in "+filepath.Join(i.dir, settingsFile)+".")
	}

	return i.failed(ctx, "the settings could not be checked: "+err.Error(), "")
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
func (i *initializer) notStarted(ctx context.Context, local, first bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	logs, err := i.docker.output(ctx, i.docker.composeCommand(ctx, local, first, "logs", "--no-color", "--tail", logLines))
	if err == nil && logs != "" {
		i.say("\nThe last lines of the log:\n%s\n", sanitize.Text(logs))
	}

	return i.failed(ctx, "the server did not start",
		"Look at the lines above. What they mean: https://github.com/machinarchy/machinarchy/blob/main/docs/operator/install.md#when-it-does-not-start")
}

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
// key, next to the files. Caddy makes it just after its start.
func (i *initializer) fetchAuthority(ctx context.Context) error {
	target := filepath.Join(i.dir, authorityFile)
	for try := 1; ; try++ {
		_, err := i.docker.output(ctx, i.docker.composeCommand(ctx, false, true, "cp",
			proxyService+":/data/caddy/pki/authorities/local/root.crt", authorityFile))
		if err == nil {
			return os.Chmod(target, 0o600)
		}
		if try == tries {
			return i.failed(ctx, "the certificate of the server could not be read: "+err.Error(), "")
		}
		if err := i.wait(ctx); err != nil {
			return err
		}
	}
}

// checkSignIn signs in as the new owner through the public API. reached is
// false when the address does not lead to the server from here, which can be
// right: a public name may work only from outside, or not yet. The owner exists
// then too, because the server makes it before it says that it is healthy.
func (i *initializer) checkSignIn(ctx context.Context, p plan) (reached bool, err error) {
	endpoint := i.endpoint(p)
	endpoint.Timeout = 5 * time.Second
	for try := 1; ; try++ {
		result, err := i.pc.login(ctx, endpoint, owner, p.ownerPassword)
		switch {
		case err == nil:
			i.endSession(ctx, endpoint, result.Token)

			return true, nil
		case ctx.Err() != nil:
			return false, ctx.Err()
		case clierr.ExitCode(err) == clierr.ExitAuth:
			return false, i.failed(ctx, "the server runs, but its owner has another password than the one in "+ownerFile,
				"If you changed it already, you are done: delete "+ownerFile+" and "+firstStartFile+
					", then run `docker compose up --detach --wait` in the folder.")
		case try == tries:
			i.say("The server runs, but this computer cannot open %s: %s", p.site.url(), sanitize.Line(err.Error()))
			if p.site.local() {
				return false, i.failed(ctx, "the sign-in could not be checked", "")
			}
			i.say("Check that the address leads to this computer and that ports 80 and 443 are open. Caddy says more: docker compose logs caddy")

			return false, nil
		}
		if err := i.wait(ctx); err != nil {
			return false, err
		}
	}
}
