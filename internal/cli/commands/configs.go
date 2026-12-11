package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// The `configs` commands manage Configurations (ADR-076). They only store
// desired state: nothing on any host changes.

// maxConfigurationDocument is the server's bound on a submitted document
// (ADR-077 section 2).
const maxConfigurationDocument = 256 << 10

// configurationError names the refusals a person can act on; anything else is
// passed on.
func configurationError(action string, err error) error {
	var apiErr *api.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &apiErr) && apiErr.Status == 404 && action == "reach configurations":
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server stores no configurations (it may predate them)")
	case errors.As(err, &apiErr) && apiErr.Status == 409 && apiErr.Field("code") == "targets_changed":
		return clierr.Newf(clierr.ExitConflict, "run the command again to see the new set of hosts",
			"the set of hosts changed while you were deciding. Nothing was saved")
	}

	return fmt.Errorf("%s: %w", action, err)
}

func configurationClient(command *cobra.Command, f *cli.Factory) (api.Client, api.ConfigurationClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, nil, err
	}
	configurations, ok := client.(api.ConfigurationClient)
	if !ok {
		return nil, nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with configurations")
	}

	return client, configurations, nil
}

// findConfiguration reads one Configuration by name or ID.
func findConfiguration(ctx context.Context, client api.ConfigurationClient, ref string) (*api.Configuration, error) {
	// Configuration names have the syntax of group names (ADR-076 rule 1).
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a configuration name or ID", sanitize.Line(ref))
	}
	configuration, err := client.GetConfiguration(ctx, ref)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy configs",
			"no configuration %q (a server older than configurations answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}

	return configuration, nil
}

func allConfigurations(ctx context.Context, client api.ConfigurationClient) ([]api.Configuration, error) {
	configurations, err := collect(func(cursor string) (api.Page[api.Configuration], error) {
		return client.ListConfigurations(ctx, cursor)
	})
	if err != nil {
		return nil, configurationError("reach configurations", err)
	}
	slices.SortFunc(configurations, func(a, b api.Configuration) int { return strings.Compare(a.Name, b.Name) })

	return configurations, nil
}

// readDocument reads a YAML or JSON document from a file, or stdin for "-".
// The server parses and validates it.
func readDocument(command *cobra.Command, file string) (string, error) {
	if file == "" {
		return "", clierr.Usagef("give the document with --file FILE, or --file - to read it from standard input")
	}
	reader := command.InOrStdin()
	if file != "-" {
		// #nosec G304 -- the operator names the file to publish.
		opened, err := os.Open(file)
		if err != nil {
			return "", clierr.Usage(err)
		}
		defer func() { _ = opened.Close() }() // read-only: a close error cannot lose data
		reader = opened
	}
	read, err := io.ReadAll(io.LimitReader(reader, maxConfigurationDocument+1))
	if err != nil {
		return "", fmt.Errorf("read the document: %w", err)
	}
	if len(read) > maxConfigurationDocument {
		return "", clierr.Usagef("the document is larger than %d bytes", maxConfigurationDocument)
	}

	return string(read), nil
}

// refersToSecrets reports whether a document has an item with a secret
// reference. It only chooses the credential to send: the server decides, and a
// document this cannot read is refused there.
func refersToSecrets(document []byte) bool {
	var parsed struct {
		Items []struct {
			Spec map[string]any `yaml:"spec"`
		} `yaml:"items"`
	}
	if yaml.Unmarshal(document, &parsed) != nil {
		return false
	}
	for _, item := range parsed.Items {
		if _, ok := item.Spec["contentFrom"]; ok {
			return true
		}
	}

	return false
}

// publishClient is the client that may send document: a secret reference needs
// the owner's login session, never an API token (ADR-079 section 2).
func publishClient(command *cobra.Command, f *cli.Factory, document string) (api.ConfigurationClient, error) {
	if refersToSecrets([]byte(document)) {
		f.RequireOwner()
	}
	_, client, err := configurationClient(command, f)

	return client, err
}

// NewConfigsCommand manages desired state documents.
func NewConfigsCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "configs",
		Short: "List and publish configurations (desired state documents)",
		Long: "A configuration is a named list of numbered revisions that never change. Publishing one touches no host:\n" +
			"an assignment pins a revision to hosts. A document with secret references needs the owner's login session.",
		Example: "  machinarchy configs\n  machinarchy configs create motd --file motd.yaml\n  machinarchy configs show motd",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return listConfigurations(command, f)
		},
	}
	command.AddCommand(newConfigsShowCommand(f), newConfigsRevisionsCommand(f), newConfigsCreateCommand(f),
		newConfigsPublishCommand(f), newConfigsDeleteCommand(f))
	completeChildren(command, completeConfigurationNames(f), "show", "revisions", "publish", "delete")

	return command
}

func completeConfigurationNames(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if configurations, ok := client.(api.ConfigurationClient); ok {
			if all, err := allConfigurations(ctx, configurations); err == nil {
				for _, configuration := range all {
					names = append(names, configuration.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func listConfigurations(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	_, client, err := configurationClient(command, f)
	if err != nil {
		return err
	}
	configurations, err := allConfigurations(command.Context(), client)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(configurations)
	}
	if f.Config().Quiet() {
		names := make([]string, len(configurations))
		for i, configuration := range configurations {
			names[i] = sanitize.Line(configuration.Name)
		}

		return printer.IDs(names)
	}
	if len(configurations) == 0 {
		writeLine(command.OutOrStdout(), "No configurations yet. Create one with: machinarchy configs create NAME --file FILE")

		return nil
	}
	rows := make([][]string, len(configurations))
	for i, c := range configurations {
		rows[i] = []string{sanitize.Line(c.Name), fmt.Sprint(c.LatestRevision), scheduleTime(c.CreatedAt)}
	}

	return printer.Table([]string{"NAME", "REVISION", "CREATED"}, rows)
}

// configurationView is a Configuration with one of its revisions.
type configurationView struct {
	api.Configuration `yaml:",inline"`
	Revision          *api.ConfigurationRevision `json:"revision" yaml:"revision"`
}

func newConfigsShowCommand(f *cli.Factory) *cobra.Command {
	var wantedRevision string
	command := &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a configuration and the document of one revision",
		Example: "  machinarchy configs show motd\n  machinarchy configs show motd --revision 2 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			var number uint64
			var digest string
			if command.Flags().Changed("revision") {
				if number, digest, err = parseRevision(wantedRevision); err != nil {
					return err
				}
			}
			_, client, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := findConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			var revision *api.ConfigurationRevision
			if digest != "" {
				revision, err = revisionByDigest(command.Context(), client, configuration.ID, digest)
			} else {
				if !command.Flags().Changed("revision") {
					number = configuration.LatestRevision
				}
				if revision, err = client.GetConfigurationRevision(command.Context(), configuration.ID, number); err != nil {
					err = fmt.Errorf("read revision %d: %w", number, err)
				}
			}
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(configurationView{Configuration: *configuration, Revision: revision})
			}
			document, err := json.MarshalIndent(revision.Document, "", "  ")
			if err != nil {
				return err
			}
			out := command.OutOrStdout()
			row := func(label, value string) { writeLine(out, fmt.Sprintf("%-11s%s", label, value)) }
			row("Name", sanitize.Line(configuration.Name))
			row("ID", sanitize.Line(configuration.ID))
			row("Revision", fmt.Sprintf("%d of %d", revision.Number, configuration.LatestRevision))
			row("SHA-256", sanitize.Line(revision.SHA256))
			row("Published", fmt.Sprintf("%s by user %d", scheduleTime(revision.CreatedAt), revision.CreatedBy))
			if source := revision.Source; source != nil {
				// What the publisher reported; the server verified none of it.
				row("Commit", sanitize.Line(source.Commit))
				row("Path", sanitize.Line(source.Path))
				row("Repository", sanitize.Line(source.Repository))
			}
			if review := revision.Review; review != nil {
				row("Review", sanitize.Line(review.URL))
				row("Approvers", sanitize.Line(strings.Join(review.Approvers, ", ")))
			}
			writeLine(out, sanitize.Text(string(document)))

			return nil
		},
	}
	command.Flags().StringVar(&wantedRevision, "revision", "", "Revision to show: a number or sha256:DIGEST (default the latest)")

	return command
}

// parseRevision reads --revision: a number from 1, or "sha256:" and a full
// document digest.
func parseRevision(value string) (number uint64, digest string, err error) {
	if hex, found := strings.CutPrefix(value, "sha256:"); found {
		if len(hex) != 64 || strings.Trim(hex, "0123456789abcdef") != "" {
			return 0, "", clierr.Usagef("--revision sha256: needs all 64 lowercase hexadecimal characters of the digest")
		}

		return 0, value, nil
	}
	number, err = strconv.ParseUint(value, 10, 63)
	if err != nil || number == 0 {
		return 0, "", clierr.Usagef("--revision must be 1 or more, or sha256:DIGEST")
	}

	return number, "", nil
}

// revisionByDigest reads the newest revision whose document has the digest.
func revisionByDigest(ctx context.Context, client api.ConfigurationClient, configurationID, digest string) (*api.ConfigurationRevision, error) {
	revision, err := client.GetConfigurationRevisionByDigest(ctx, configurationID, digest)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy configs revisions NAME", "no revision of this configuration has that digest")
	}
	if err != nil {
		return nil, fmt.Errorf("read revision by digest: %w", err)
	}

	return revision, nil
}

func newConfigsRevisionsCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "revisions NAME",
		Short:   "List the revisions of a configuration",
		Example: "  machinarchy configs revisions motd",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, client, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := findConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			revisions, err := collect(func(cursor string) (api.Page[api.ConfigurationRevision], error) {
				return client.ListConfigurationRevisions(command.Context(), configuration.ID, cursor)
			})
			if err != nil {
				return fmt.Errorf("list revisions: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(revisions)
			}
			if f.Config().Quiet() {
				numbers := make([]string, len(revisions))
				for i, revision := range revisions {
					numbers[i] = fmt.Sprint(revision.Number)
				}

				return printer.IDs(numbers)
			}
			rows := make([][]string, len(revisions))
			for i, r := range revisions {
				commit := "-"
				if r.Source != nil {
					commit = sanitize.Line(fmt.Sprintf("%.12s", r.Source.Commit))
				}
				reviewed := "-"
				if r.Review != nil {
					reviewed = sanitize.Line(strings.Join(r.Review.Approvers, ", "))
				}
				rows[i] = []string{fmt.Sprint(r.Number), sanitize.Line(r.SHA256), scheduleTime(r.CreatedAt), fmt.Sprintf("user %d", r.CreatedBy), commit, reviewed}
			}

			return printer.Table([]string{"REVISION", "SHA-256", "PUBLISHED", "BY", "COMMIT", "REVIEWED BY"}, rows)
		},
	}
}

// printStored prints the document with -o, else message.
func printStored(command *cobra.Command, f *cli.Factory, value any, message string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(value)
	}
	writeLine(command.OutOrStdout(), message)

	return nil
}

func newConfigsCreateCommand(f *cli.Factory) *cobra.Command {
	var input documentFlags
	command := &cobra.Command{
		Use:   "create NAME --file FILE",
		Short: "Create a configuration with its first revision",
		Example: "  machinarchy configs create motd --file motd.yaml\n  cat motd.yaml | machinarchy configs create motd --file -\n" +
			"  machinarchy configs create motd --file motd.yaml --git",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q cannot be a configuration name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(args[0]))
			}
			review, err := input.review(command)
			if err != nil {
				return err
			}
			document, source, err := input.read(command)
			if err != nil {
				return err
			}
			client, err := publishClient(command, f, document)
			if err != nil {
				return err
			}
			if _, err := client.ListConfigurations(command.Context(), ""); err != nil {
				return configurationError("reach configurations", err)
			}
			configuration, err := client.CreateConfiguration(command.Context(), args[0], document, source, review)
			if err != nil {
				return configurationError("create configuration", err)
			}
			if review != nil {
				first, err := client.GetConfigurationRevision(command.Context(), configuration.ID, 1)
				if err != nil {
					return fmt.Errorf("configuration %s was created, but whether its review was recorded could not be read: %w",
						sanitize.Line(configuration.Name), err)
				}
				if first.Review == nil {
					return reviewDropped(first.Number)
				}
			}

			return printStored(command, f, configuration, fmt.Sprintf("Created configuration %s, revision %d. No host is affected until it is assigned.",
				sanitize.Line(configuration.Name), configuration.LatestRevision))
		},
	}
	input.register(command)

	return command
}

func newConfigsPublishCommand(f *cli.Factory) *cobra.Command {
	var input documentFlags
	var expected uint64
	command := &cobra.Command{
		Use:   "publish NAME --file FILE",
		Short: "Publish a new revision of a configuration",
		Long: "Adds a revision. Assignments keep the revision they pin until you move them with assignments update.\n" +
			"--expected-revision refuses the publish when someone else published since you looked.\n" +
			"--git reads the file from a commit (HEAD, or --git-rev) instead of the working tree and records the commit,\n" +
			"path and repository on the revision. It publishes nothing when the latest revision already holds the document,\n" +
			"so a pipeline can run it on every merge. --review-url and --reviewed-by also record who reviewed the change;\n" +
			"with them it publishes when the latest revision has no review. The server does not verify what is recorded.",
		Example: "  machinarchy configs publish motd --file motd.yaml\n  machinarchy configs publish motd --file motd.yaml --expected-revision 3\n" +
			"  machinarchy configs publish motd --file motd.yaml --git\n" +
			"  machinarchy configs publish motd --file motd.yaml --git --review-url https://git.example.com/ops/config/pull/42 --reviewed-by alice",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			review, err := input.review(command)
			if err != nil {
				return err
			}
			document, source, err := input.read(command)
			if err != nil {
				return err
			}
			client, err := publishClient(command, f, document)
			if err != nil {
				return err
			}
			configuration, err := findConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			latest := configuration.LatestRevision
			if command.Flags().Changed("expected-revision") {
				latest = expected
			}
			revision, err := client.PublishConfigurationRevision(command.Context(), configuration.ID, latest, document, source, review)
			if err != nil {
				return configurationError("publish revision", err)
			}
			if review != nil && revision.Review == nil {
				return reviewDropped(revision.Number)
			}

			message := fmt.Sprintf("Published revision %d of %s. Assignments stay on their revision.",
				revision.Number, sanitize.Line(configuration.Name))
			if source != nil && revision.Number == latest {
				message = fmt.Sprintf("Nothing published: revision %d of %s already holds this document.",
					revision.Number, sanitize.Line(configuration.Name))
			}

			return printStored(command, f, revision, message)
		},
	}
	input.register(command)
	command.Flags().Uint64Var(&expected, "expected-revision", 0, "Latest revision you saw (default the latest now)")

	return command
}

// reviewDropped says that a server from before reviews stored a revision
// without the one that was sent (ADR-094 §1).
func reviewDropped(number uint64) error {
	return clierr.Newf(clierr.ExitFailure, "upgrade the server",
		"the review was not recorded: revision %d may have been published without it", number)
}

func newConfigsDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete a configuration and all its revisions",
		Long:    "Refused while an assignment uses it. No host is changed.",
		Example: "  machinarchy configs delete motd",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, client, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := findConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			prompt := fmt.Sprintf("Delete configuration %q and its %s?", sanitize.Line(configuration.Name),
				plural(int(min(configuration.LatestRevision, 1<<30)), "revision")) // #nosec G115 -- bounded above
			if err := f.RequireConfirmation(prompt); err != nil {
				return err
			}
			if err := client.DeleteConfiguration(command.Context(), configuration.ID, configuration.LatestRevision); err != nil {
				return configurationError("delete configuration", err)
			}
			writeLine(command.OutOrStdout(), "Deleted configuration "+sanitize.Line(configuration.Name)+".")

			return nil
		},
	}
}
