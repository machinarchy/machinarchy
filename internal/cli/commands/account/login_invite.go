package account

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/shell"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// acceptInvite redeems an emailed invitation: it reads the token, the
// username to choose and the new password (twice), creates the account, and
// returns the options for the sign-in that follows. On a terminal everything
// is asked, the token and the passwords hidden. Without one, stdin carries the
// token on its first line and the password on its second, and --username
// names the account, so no secret is ever a flag:
//
//	printf '%s\n%s\n' "$TOKEN" "$PASSWORD" | machinarchy login SERVER --invite --username alice
func acceptInvite(ctx context.Context, command *cobra.Command, f *cli.Factory, p *ui.Prompter, endpoint api.Endpoint, o loginOptions) (loginOptions, error) {
	var token, password string
	username := strings.TrimSpace(o.username)

	if p.Interactive {
		var err error
		if token, err = p.Secret("Invitation token"); err != nil {
			return o, err
		}
		if username == "" {
			if username, err = p.Line("Choose a username", ""); err != nil {
				return o, err
			}
		}
		if password, err = p.Secret("Choose a password (12 to 72 characters)"); err != nil {
			return o, err
		}
		again, err := p.Secret("Repeat the password")
		if err != nil {
			return o, err
		}
		if again != password {
			return o, clierr.Usagef("the two passwords differ; nothing was created")
		}
	} else {
		if username == "" {
			return o, shared.InputRequired("--username", shell.Pipe("machinarchy login SERVER --invite --username alice", "TOKEN", "PASSWORD"))
		}
		reader := bufio.NewReader(io.LimitReader(shared.Input(command.InOrStdin()), profile.MaxTokenBytes+maxPasswordInput+4))
		var err error
		if token, err = readLine(reader); err != nil || token == "" {
			return o, shared.InputRequired("the invitation token on the first line of stdin", shell.Pipe("machinarchy login SERVER --invite --username alice", "TOKEN", "PASSWORD"))
		}
		if password, err = readLine(reader); err != nil || password == "" {
			return o, shared.InputRequired("the new password on the second line of stdin", shell.Pipe("machinarchy login SERVER --invite --username alice", "TOKEN", "PASSWORD"))
		}
	}
	token = strings.TrimSpace(token)
	username = strings.TrimSpace(username)
	if token == "" || username == "" || password == "" {
		return o, clierr.Usagef("the token, the username and the password are all required")
	}

	accepted, err := api.AcceptInvitation(ctx, endpoint, token, username, password)
	if err != nil {
		return o, inviteFailed(err)
	}
	message := msg.Get("auth.invite_accepted").With(msg.Vars{"user": sanitize.Line(accepted.Username), "role": accepted.Role})
	if _, err := fmt.Fprint(command.OutOrStdout(), ui.Render(message, f.StyleFor(command.OutOrStdout()))); err != nil {
		return o, err
	}
	o.email, o.presetPassword = accepted.Username, password

	return o, nil
}

func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}

	return strings.TrimRight(line, "\r\n"), nil
}

// inviteFailed explains an invitation the server refused, without saying more
// than the server does about why a token is not valid.
func inviteFailed(err error) error {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.Status {
	case 404:
		return clierr.Detailed(clierr.ExitAuth, errors.New("the invitation is invalid or has expired"),
			"the token may be mistyped, already used, replaced by a newer one, or revoked; for a person added by an owner, the username must be the one the owner gave you",
			"Ask the person who invited or added you for a new invitation or token.")
	case 409:
		return clierr.Detailed(clierr.ExitUsage, errors.New("that username or email is already registered"),
			"the invitation is still valid", "Run it again with another --username.")
	}

	return err
}
