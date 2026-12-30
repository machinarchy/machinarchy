// Package rights shows who may do what.
package rights

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// NewRightsCommand shows who may do what, and what each role may do.
func NewRightsCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "rights [WHO]",
		Short: "See what you may do, and where",
		Long: "Shows your role in each environment and what each role may do. An owner who is signed in also sees every\n" +
			"member and API token, and can name one. With --env only the roles in that environment are shown.\n" +
			"It only shows: roles are given with 'machinarchy members'.",
		Example: "  machinarchy rights\n  machinarchy rights --env production\n  machinarchy rights dev",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			reader, ok := client.(api.RightsClient)
			if !ok {
				return errors.New("API client does not support rights")
			}
			environment, err := chosenEnvironment(command, client)
			if err != nil {
				return err
			}
			who := ""
			if len(args) == 1 {
				who = strings.TrimSpace(args[0])
			}
			rights, err := reader.Rights(command.Context(), who, environment)
			if err != nil {
				return fmt.Errorf("read rights: %w", err)
			}
			if who != "" && len(rights.Items) == 0 {
				return clierr.Detailed(clierr.ExitNotFound, fmt.Errorf("no member or token is named %q", sanitize.Line(who)), "", "machinarchy rights")
			}

			return show(command, f, rights)
		},
	}
}

// chosenEnvironment is the name of the environment given with --env on this
// command line. A default environment does not narrow the list.
func chosenEnvironment(command *cobra.Command, client api.Client) (string, error) {
	flag := command.Flags().Lookup("env")
	if flag == nil || !flag.Changed {
		return "", nil
	}
	value := strings.TrimSpace(flag.Value.String())
	if id, err := strconv.Atoi(value); err == nil {
		environments, err := client.ListEnvironments(command.Context())
		if err != nil {
			return "", fmt.Errorf("list environments: %w", err)
		}
		for _, e := range environments {
			if e.ID == id {
				return e.Name, nil
			}
		}
	}

	return value, nil
}

func show(command *cobra.Command, f *cli.Factory, rights *api.Rights) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(rights)
	}
	names := make([]string, 0, len(rights.Items))
	rows := make([][]string, 0, len(rights.Items))
	for _, s := range rights.Items {
		names = append(names, sanitize.Line(s.Name))
		rows = append(rows, row(s))
	}
	if f.Config().Quiet() {
		return printer.IDs(names)
	}
	if err := printer.Table([]string{"NAME", "TYPE", "ROLE", "ENVIRONMENTS"}, rows); err != nil {
		return err
	}
	_, err = fmt.Fprint(command.OutOrStdout(), roles(rights.May))

	return err
}

func row(s api.RightsSubject) []string {
	kind, role := s.Kind, s.Role
	if s.Kind == "token" {
		kind = "token of " + s.User
		if s.Only != "" {
			kind += ", only " + s.Only
		}
	}
	if s.Limited {
		role += ", limited"
	}
	in := make([]string, len(s.Environments))
	for i, e := range s.Environments {
		in[i] = e.Environment + ": " + e.Role
		switch e.From {
		case "environment":
			in[i] += " (set there)"
		case "token":
			in[i] += " (token)"
		}
	}

	return []string{sanitize.Line(s.Name), sanitize.Line(kind), sanitize.Line(role), sanitize.Line(strings.Join(in, ", "))}
}

// roles says what each role may do, under one heading for each role and place.
func roles(lines []api.RightsLine) string {
	var out strings.Builder
	out.WriteString("\nWhat each role may do:\n")
	for _, group := range []struct{ needs, where, heading string }{
		{"reader", "", "Everybody signed in"},
		{"operator", "environments", "Operator in every environment of the hosts"},
		{"operator", "somewhere", "Operator in one environment at least"},
		{"operator", "workspace", "Operator in the whole workspace"},
		{"owner", "", "Owner"},
	} {
		heading := group.heading
		for _, line := range lines {
			if line.Needs != group.needs || group.where != "" && line.Where != group.where {
				continue
			}
			if heading != "" {
				out.WriteString(heading + ":\n")
				heading = ""
			}
			out.WriteString("  " + sanitize.Line(line.Text) + "\n")
		}
	}

	return out.String()
}
