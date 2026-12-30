package account

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// NewSessionsCommand lists where the account is signed in with its password,
// and ends one of these sign-ins.
func NewSessionsCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "sessions",
		Short: "See where you are signed in",
		Long: "Lists where your account is signed in with its password: a browser or the CLI, from which address and since when.\n" +
			"API tokens are not in the list, device tokens included: see machinarchy tokens. To end every sign-in at once,\n" +
			"use machinarchy logout --everywhere.",
		Example: "  machinarchy sessions\n  machinarchy sessions end 3f9c2a71",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			_, _, sessions, err := ownSessions(command, f)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(sessions))
			ids := make([]string, 0, len(sessions))
			for _, s := range sessions {
				mark := ""
				if s.Current {
					mark = "this one"
				}
				ids = append(ids, s.ID)
				rows = append(rows, []string{shortSession(s.ID), signedInWith(s), shared.OrDash(sanitize.Line(s.ClientIP)),
					s.CreatedAt.Local().Format("2006-01-02 15:04"), mark})
			}

			return shared.PrintList(command, f, sessions, ids, []string{"ID", "SIGNED IN WITH", "ADDRESS", "SINCE", ""}, rows)
		},
	}
	command.AddCommand(newSessionsEndCommand(f))

	return command
}

func newSessionsEndCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "end ID",
		Short: "End one of your sign-ins",
		Long: "Ends one of your sign-ins, which stops working at once. The beginning of its ID is enough when it fits only one.\n" +
			"Ending the one this CLI uses signs you out, as machinarchy logout does.",
		Example: "  machinarchy sessions end 3f9c2a71",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			name, client, sessions, err := ownSessions(command, f)
			if err != nil {
				return err
			}
			target, err := pickSession(sessions, args[0])
			if err != nil {
				return err
			}
			if target.Current {
				return runLogout(command, f, false)
			}
			if err := client.RevokeSession(command.Context(), target.ID); err != nil {
				return fmt.Errorf("end the sign-in: %w", err)
			}

			return shared.PrintMessage(command, f, msg.Get("auth.session_ended").With(msg.Vars{"server": name, "client": signedInWith(target)}))
		},
	}
}

// ownSessions reads the caller's sign-ins with the saved login session.
func ownSessions(command *cobra.Command, f *cli.Factory) (string, api.AuthClient, []api.Session, error) {
	name, client, err := sessionClient(f, "seeing where you are signed in", "see or end sign-ins")
	if err != nil {
		return "", nil, nil, err
	}
	auth, ok := client.(api.AuthClient)
	if !ok {
		return "", nil, nil, errors.New("this client cannot list sessions")
	}
	sessions, err := auth.Sessions(command.Context())
	if err != nil {
		return "", nil, nil, fmt.Errorf("list your sign-ins: %w", err)
	}

	return name, auth, sessions, nil
}

// pickSession finds the one sign-in that id is, or begins.
func pickSession(sessions []api.Session, id string) (api.Session, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return api.Session{}, clierr.Usagef("the ID is empty")
	}
	var matches []api.Session
	for _, s := range sessions {
		if s.ID == id {
			return s, nil
		}
		if strings.HasPrefix(s.ID, id) {
			matches = append(matches, s)
		}
	}
	switch len(matches) {
	case 0:
		return api.Session{}, clierr.Detailed(clierr.ExitNotFound, fmt.Errorf("you have no sign-in with the ID %q", sanitize.Line(id)),
			"it may have ended", "machinarchy sessions")
	case 1:
		return matches[0], nil
	}

	return api.Session{}, clierr.Detailed(clierr.ExitUsage, fmt.Errorf("%d of your sign-ins have an ID that begins with %q", len(matches), sanitize.Line(id)),
		"give more of the ID", "machinarchy sessions -q")
}

// signedInWith is what the server says the session was made with. An older
// server sends only the header.
func signedInWith(s api.Session) string {
	if s.Client != "" {
		return sanitize.Line(s.Client)
	}

	return shared.OrDash(sanitize.Line(s.UserAgent))
}

func shortSession(id string) string {
	id = sanitize.Line(id)

	return id[:min(8, len(id))]
}
