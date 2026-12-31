package account

import (
	"bufio"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/shell"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

type passwordOptions struct {
	stdin  bool
	revoke bool
	// revokeSet says that --revoke-tokens was given, so nothing is asked.
	revokeSet bool
}

// NewPasswordCommand changes the password of the signed-in account.
func NewPasswordCommand(f *cli.Factory) *cobra.Command {
	var o passwordOptions
	command := &cobra.Command{
		Use:   "password [--revoke-tokens] [--password-stdin]",
		Short: "Change your password",
		Long: "Changes the password of your account on the active server. It needs a login session and your current password.\n" +
			"Every login session of your account ends, on every computer, so you sign in again with the new password.\n" +
			"API tokens, device tokens included, keep working unless you end them with --revoke-tokens.\n" +
			"The passwords are typed without echo, or read from stdin with --password-stdin: the current one on the\n" +
			"first line, the new one on the second. They are never taken from a flag or the environment.",
		Example: "  machinarchy password\n" +
			"  machinarchy password --revoke-tokens\n" +
			"  " + shell.Pipe("machinarchy password --password-stdin", "OLD", "NEW"),
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			o.revokeSet = command.Flags().Changed("revoke-tokens")

			return runPassword(command, f, o)
		},
	}
	command.Flags().BoolVar(&o.stdin, "password-stdin", false, "Read the current and the new password from stdin, one per line")
	command.Flags().BoolVar(&o.revoke, "revoke-tokens", false, "Also end all your API tokens, device tokens included")

	return command
}

func runPassword(command *cobra.Command, f *cli.Factory, o passwordOptions) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	name, session, err := sessionClient(f, "changing your password", "change a password")
	if err != nil {
		return err
	}
	client, ok := session.(api.PasswordClient)
	if !ok {
		return errors.New("this client cannot change a password")
	}

	current, replacement, err := readPasswordChange(command, f.Prompter(), &o)
	if err != nil {
		return err
	}

	change, err := client.ChangePassword(command.Context(), current, replacement, o.revoke)
	if err != nil {
		return passwordFailed(err, name)
	}
	if err := forgetEnded(f, name, o.revoke && change.RevokedTokens != nil); err != nil {
		return err
	}

	if printer.Format() != output.FormatTable {
		err = printer.Document(change)
	} else {
		err = printPasswordChange(command, f, name, change)
	}
	if err != nil || (change.RevokedTokens != nil && change.LiveTokens != nil) {
		return err
	}
	// On stderr, so a script reading the document is told too.
	errOut := command.ErrOrStderr()
	_, err = fmt.Fprint(errOut, ui.Render(msg.Get("auth.password_tokens_unknown").With(msg.Vars{"server": name}), f.StyleFor(errOut)))

	return err
}

// sessionClient returns a client that uses the saved login session of the
// selected server, whatever other credential is at hand: only a session may
// change a password or manage sessions. doing and do name that for the refusal.
func sessionClient(f *cli.Factory, doing, do string) (string, api.Client, error) {
	store := f.Config()
	name := store.ResolveServerName()
	server, saved := store.Server(name)
	var session *cred.Credential
	if saved {
		entry, err := f.Credentials().Get(name)
		if err != nil {
			return "", nil, err
		}
		session = entry.Session
	}
	if session == nil || session.Expired(f.Now()) {
		next := "machinarchy login"
		if saved {
			next += " " + name
		}

		return "", nil, clierr.Detailed(clierr.ExitAuth, errors.New(doing+" needs a login session"),
			"an API token cannot "+do+", and no session that still works is saved", next)
	}
	if err := profile.CheckTransport(server.URL, server.InsecureHTTP); err != nil {
		return "", nil, err
	}

	client, err := f.ClientFor(profile.Target{ServerName: name, Server: server.URL, Token: session.Secret, Kind: cred.KindSession,
		RequestTimeout: requestTimeout(store), CAFile: store.CAPath(server.CAFile), CAOnly: server.CAOnly})
	if err != nil {
		return "", nil, err
	}

	return name, client, nil
}

// readPasswordChange reads the current and the new password, from stdin or from
// hidden prompts, and on a terminal asks about the API tokens.
func readPasswordChange(command *cobra.Command, p *ui.Prompter, o *passwordOptions) (current, replacement string, err error) {
	script := shell.Pipe("machinarchy password --password-stdin", "OLD", "NEW")

	if o.stdin {
		reader := bufio.NewReader(io.LimitReader(shared.Input(command.InOrStdin()), 2*maxPasswordInput+4))
		if current, err = readLine(reader); err != nil {
			return "", "", fmt.Errorf("read the passwords from stdin: %w", err)
		}
		if replacement, err = readLine(reader); err != nil {
			return "", "", fmt.Errorf("read the passwords from stdin: %w", err)
		}
		if current == "" || replacement == "" {
			return "", "", clierr.Usagef("stdin must hold the current password on the first line and the new one on the second")
		}

		return current, replacement, nil
	}

	current, err = p.Secret("Current password")
	if errors.Is(err, ui.ErrNoInput) {
		return "", "", shared.InputRequired("--password-stdin", script)
	}
	if err != nil {
		return "", "", err
	}
	if current == "" {
		return "", "", clierr.Usagef("the password is empty")
	}
	if replacement, err = p.Secret("New password (12 to 72 characters)"); err != nil {
		return "", "", err
	}
	again, err := p.Secret("Repeat the new password")
	if err != nil {
		return "", "", err
	}
	if again != replacement {
		return "", "", clierr.Usagef("the two new passwords differ; nothing was changed")
	}
	if !o.revokeSet {
		o.revoke, err = p.YesNo("Also end your API tokens? Every script and computer that uses one, this one included, needs a new one", false)
		if err != nil {
			return "", "", err
		}
	}

	return current, replacement, nil
}

// passwordFailed explains a change that did not succeed. An answer that never
// arrived leaves it open which password now works, and says so.
func passwordFailed(err error, server string) error {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return clierr.Detailed(clierr.ExitUnavailable, fmt.Errorf("could not confirm the password change: %w", err),
			"the password may or may not have changed", "Sign in to find out, with the new password first:\n  machinarchy login "+server)
	}

	switch apiErr.Status {
	case 400:
		return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("the password was not changed: %w", err), "", "machinarchy password")
	case 401:
		return clierr.Detailed(clierr.ExitAuth, errors.New("your session has ended; nothing was changed"), "", "machinarchy login "+server)
	case 403:
		return clierr.Detailed(clierr.ExitAuth, errors.New("the current password is not right; nothing was changed"), "", "machinarchy password")
	case 429:
		wait := "a moment"
		if apiErr.RetryAfter > 0 {
			wait = humanDuration(apiErr.RetryAfter)
		}

		return clierr.Detailed(clierr.ExitUnavailable, errors.New("too many wrong passwords; nothing was changed"), "try again in "+wait, "machinarchy password")
	}

	return err
}

// forgetEnded removes what the change made useless: the login session, and the
// device token this CLI created when the server ended the tokens. A token the
// person supplied stays: it may belong to another account.
func forgetEnded(f *cli.Factory, name string, tokensEnded bool) error {
	entry, err := f.Credentials().Get(name)
	if err != nil {
		return err
	}
	slots := []cred.Slot{cred.SlotSession}
	if tokensEnded && entry.Token != nil && entry.Token.Kind == cred.KindDeviceToken {
		slots = append(slots, cred.SlotToken)
	}

	return f.Credentials().Delete(name, slots...)
}

func printPasswordChange(command *cobra.Command, f *cli.Factory, name string, change *api.PasswordChange) error {
	detail := ""
	if change.RevokedTokens != nil && change.LiveTokens != nil {
		detail = fmt.Sprintf("API tokens ended: %d. API tokens that still work: %d.", *change.RevokedTokens, *change.LiveTokens)
	}
	out := command.OutOrStdout()
	_, err := fmt.Fprint(out, ui.Render(msg.Get("auth.password_changed").With(msg.Vars{"server": name, "detail": detail}), f.StyleFor(out)))

	return err
}
