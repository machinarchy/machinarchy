package hosts

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// explain says what was not read and which keys the file names.
func (s source) explain(w io.Writer) {
	if len(s.notes) > 0 {
		_, _ = fmt.Fprintf(w, "Not read from the file:\n  %s\n", strings.Join(firstNotes(s.notes), "\n  "))
	}
	hints := make([]string, 0, len(s.keys.paths))
	for _, path := range s.keys.paths {
		hints = append(hints, shorten(path)+" for "+someHosts(s.keys.hosts[path]))
	}
	if len(hints) > 0 {
		_, _ = fmt.Fprintf(w, "Private keys that the file names (they are not read; 'machinarchy access add NAME --key-file FILE' stores one):\n  %s\n", strings.Join(firstNotes(hints), "\n  "))
	}
}

func someHosts(names []string) string {
	const shown = 3
	more := ""
	if len(names) > shown {
		names, more = names[:shown], fmt.Sprintf(" and %d more", len(names)-shown)
	}
	short := make([]string, len(names))
	for i, name := range names {
		short[i] = shorten(name)
	}

	return strings.Join(short, ", ") + more
}

// chooseImportAccess gives every host without an access entry the one of
// --access. Without the flag, a file of ssh or Ansible (ask) leads to one
// question per login; where nobody can answer, the hosts stay without an
// entry, as with our own formats.
func chooseImportAccess(command *cobra.Command, f *cli.Factory, client api.Client, records []importRecord, access string, ask bool) error {
	if access = strings.TrimSpace(access); access != "" {
		for i := range records {
			if records[i].Access == "" {
				records[i].Access = access
			}
		}

		return nil
	}
	prompter := f.Prompter()
	if !ask || !prompter.Interactive || f.Yes() || f.DryRun() {
		return nil
	}
	entries, err := shared.Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
		return client.ListAccessProfiles(command.Context(), cursor)
	})
	if err != nil {
		return fmt.Errorf("list access entries: %w", err)
	}
	if len(entries) == 0 {
		_, _ = fmt.Fprintln(command.ErrOrStderr(), "There is no access entry yet, so the hosts get none. 'machinarchy access add' makes one; then import with --access NAME.")

		return nil
	}

	var users []string
	hosts := map[string][]int{}
	for i, r := range records {
		if hosts[r.User] == nil {
			users = append(users, r.User)
		}
		hosts[r.User] = append(hosts[r.User], i)
	}
	for _, user := range users {
		choice, err := pickAccess(prompter, accessQuestion(user, hosts[user], records), entries)
		if errors.Is(err, ui.ErrBack) || errors.Is(err, ui.ErrAborted) {
			return clierr.Newf(clierr.ExitFailure, "", "stopped; nothing was written")
		}
		if err != nil {
			return err
		}
		for _, i := range hosts[user] {
			records[i].Access = choice
		}
	}

	return nil
}

func accessQuestion(user string, hosts []int, records []importRecord) string {
	login := "without a login in the file"
	if user != "" {
		login = "with the login " + sanitize.Line(user)
	}
	names := make([]string, len(hosts))
	for n, i := range hosts {
		names[n] = records[i].Name
	}

	return fmt.Sprintf("Access entry for %s %s (%s)?", shared.Plural(len(names), "host"), login, someHosts(names))
}

const maxAccessChoices = 20

// pickAccess returns an entry, or "" for none.
func pickAccess(prompter *ui.Prompter, question string, entries []api.AccessProfile) (string, error) {
	if len(entries) > maxAccessChoices {
		answer, err := prompter.Line(question+" Its name, or - for none", "-")
		if answer == "-" {
			answer = ""
		}

		return answer, err
	}
	options := []string{"none"}
	for _, entry := range entries {
		options = append(options, sanitize.Line(entry.Name))
	}
	n, err := prompter.Choice(question, options, 0)
	if err != nil || n == 0 {
		return "", err
	}

	return entries[n-1].ID, nil
}
