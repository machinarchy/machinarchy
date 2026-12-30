// Package files shows the files that configurations name.
package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// NewFilesCommand lists the files that configurations name.
func NewFilesCommand(f *cli.Factory) *cobra.Command {
	var host string
	command := &cobra.Command{
		Use:   "files",
		Short: "See the files that Machinarchy keeps, and where they are",
		Long: "Lists every file that a configuration names: one line for each path and configuration, with the version in\n" +
			"each environment, how many hosts have it and whether they were the same at the last check. Only those files\n" +
			"are listed: Machinarchy reads no others on a server.",
		Example: "  machinarchy files\n  machinarchy files --host web-01\n  machinarchy files show /etc/nginx/nginx.conf",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			client, reader, err := filesClient(command.Context(), f)
			if err != nil {
				return err
			}
			hostID := ""
			if host != "" {
				found, err := shared.FindHost(command.Context(), f, client, host)
				if err != nil {
					return err
				}
				hostID = found.Metadata.ID
			}
			entries, err := shared.Collect(func(cursor string) (api.Page[api.FileEntry], error) {
				return reader.ListFiles(command.Context(), hostID, cursor)
			})
			if err != nil {
				return fmt.Errorf("list files: %w", err)
			}

			return list(command, f, entries)
		},
	}
	command.Flags().StringVar(&host, "host", "", "Only the files of this host (name or ID)")
	if err := command.RegisterFlagCompletionFunc("host", shared.CompleteHostNames(f)); err != nil {
		panic(err)
	}
	command.AddCommand(newShowCommand(f))

	return command
}

func filesClient(ctx context.Context, f *cli.Factory) (api.Client, api.FilesClient, error) {
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return nil, nil, err
	}
	files, ok := client.(api.FilesClient)
	if !ok {
		return nil, nil, errors.New("API client does not support files")
	}

	return client, files, nil
}

// states are the words for what the last checks found.
func state(value string) string {
	switch value {
	case "compliant":
		return "same"
	case "drift":
		return "differs"
	case "error":
		return "check failed"
	}

	return "not checked"
}

// where says which version each environment has: "production: 3, staging: 4".
func where(entry api.FileEntry) string {
	parts := make([]string, len(entry.Environments))
	for i, e := range entry.Environments {
		parts[i] = e.Environment + ": " + versions(e.Versions)
	}
	if len(parts) == 0 {
		return "-"
	}

	return strings.Join(parts, ", ")
}

func versions(numbers []uint64) string {
	words := make([]string, len(numbers))
	for i, n := range numbers {
		words[i] = strconv.FormatUint(n, 10)
	}

	return strings.Join(words, " and ")
}

func list(command *cobra.Command, f *cli.Factory, entries []api.FileEntry) error {
	paths := make([]string, 0, len(entries))
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		// A path in two configurations is two lines and one name.
		if len(paths) == 0 || paths[len(paths)-1] != sanitize.Line(e.Path) {
			paths = append(paths, sanitize.Line(e.Path))
		}
		rows = append(rows, []string{sanitize.Line(e.Path), sanitize.Line(e.Configuration), sanitize.Line(where(e)),
			strconv.FormatUint(e.LatestVersion, 10), strconv.Itoa(e.Hosts), state(e.State)})
	}

	return shared.PrintList(command, f, entries, paths,
		[]string{"PATH", "CONFIGURATION", "IN USE", "NEWEST", "HOSTS", "LAST CHECK"}, rows)
}

func newShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "show PATH",
		Short: "Show one file: its text, who changed it when, and where it is",
		Long: "Shows the path in every configuration that names it: where it is, the versions in which the file changed, with\n" +
			"who published them and the commit, and its newest text. The text is shown to operators and owners; 'machinarchy\n" +
			"configs diff' shows what differs between two versions.",
		Example: "  machinarchy files show /etc/nginx/nginx.conf",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, reader, err := filesClient(command.Context(), f)
			if err != nil {
				return err
			}
			file, err := reader.ShowFile(command.Context(), args[0])
			if err != nil {
				return fmt.Errorf("show file: %w", err)
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(file)
			}
			for i, in := range file.Configurations {
				if i > 0 {
					fmt.Fprintln(command.OutOrStdout())
				}
				if err := show(command.OutOrStdout(), printer, in); err != nil {
					return err
				}
			}

			return nil
		},
	}
}

func show(out io.Writer, printer *output.Printer, in api.FileOfConfiguration) error {
	var head strings.Builder
	fmt.Fprintf(&head, "%s in %s, version %d\n", sanitize.Line(in.Path), sanitize.Line(in.Configuration), in.Version)
	if in.Version != in.LatestVersion {
		fmt.Fprintf(&head, "The newest version of the configuration, %d, no longer has this file.\n", in.LatestVersion)
	}
	for _, field := range [][2]string{{"mode", in.Mode}, {"owner", in.Owner}, {"group", in.Group}} {
		if field[1] != "" {
			fmt.Fprintf(&head, "%s %s, ", field[0], sanitize.Line(field[1]))
		}
	}
	text := strings.TrimSuffix(head.String(), ", ")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if len(in.Environments) == 0 {
		text += "On no host.\n"
	}
	for _, e := range in.Environments {
		hosts := "hosts"
		if e.Hosts == 1 {
			hosts = "host"
		}
		text += fmt.Sprintf("%s: version %s on %d %s\n", sanitize.Line(e.Environment), versions(e.Versions), e.Hosts, hosts)
	}
	text += "Last check: " + state(in.State)
	if in.CheckedAt != nil {
		text += ", " + in.CheckedAt.Local().Format("2006-01-02 15:04")
	}
	if _, err := fmt.Fprintln(out, text+"\n"); err != nil {
		return err
	}
	rows := make([][]string, len(in.Changes))
	for i, c := range in.Changes {
		commit := c.Commit
		if len(commit) > 12 {
			commit = commit[:12]
		}
		rows[i] = []string{strconv.FormatUint(c.Version, 10), sanitize.Line(c.Change), c.At.Local().Format("2006-01-02 15:04"),
			shared.OrDash(sanitize.Line(c.By)), shared.OrDash(sanitize.Line(commit))}
	}
	if err := printer.Table([]string{"VERSION", "CHANGE", "WHEN", "WHO", "COMMIT"}, rows); err != nil {
		return err
	}
	if in.OlderVersionsLeftOut {
		if _, err := fmt.Fprintln(out, "Older versions were left out: machinarchy configs revisions "+sanitize.Line(in.Configuration)+" lists all of them."); err != nil {
			return err
		}
	}

	return body(out, in)
}

// body prints the text of the file, without what could steer the terminal.
func body(out io.Writer, in api.FileOfConfiguration) error {
	var err error
	switch {
	case in.TextHidden:
		_, err = fmt.Fprintln(out, "\nYour role does not show the text. Operators and owners see it.")
	case in.FromSecret:
		_, err = fmt.Fprintln(out, "\nThe content comes from a stored secret and is not shown.")
	case in.Text != nil:
		_, err = fmt.Fprintf(out, "\n%s\n", strings.TrimSuffix(sanitize.Text(*in.Text), "\n"))
	}

	return err
}
