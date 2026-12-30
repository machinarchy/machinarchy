package configs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// publishClient is the client that may send document: a secret reference needs
// the owner's login session, never an API token (ADR-079 section 2).
func publishClient(command *cobra.Command, f *cli.Factory, document string) (api.ConfigurationClient, error) {
	if shared.RefersToSecrets([]byte(document)) {
		f.RequireOwner()
	}
	_, client, err := shared.ConfigurationClient(command, f)

	return client, err
}

// textError explains a refused document. Everything that is wrong in it and its
// files comes at once; a server that does not know the files says only that it
// cannot read the request.
func textError(f *cli.Factory, action string, document api.ConfigurationText, err error) error {
	var found *api.ImportMistakes
	if errors.As(err, &found) {
		return shared.FileMistakes(f, found.Mistakes)
	}
	var refused *api.Error
	if len(document.Files) > 0 && errors.As(err, &refused) && refused.Status == 400 && refused.Message == "invalid request" {
		return clierr.Newf(clierr.ExitUsage, "upgrade the server, or write the text itself under  content: ",
			"this server does not know  contentFile  (it may predate it); nothing was saved")
	}

	return shared.ConfigurationError(action, err)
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
		newConfigsPublishCommand(f), newConfigsDeleteCommand(f), newConfigsDiffCommand(f),
		newConfigsValidateCommand(f))
	shared.CompleteChildren(command, completeConfigurationNames(f), "show", "revisions", "publish", "delete", "diff")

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
			if all, err := shared.AllConfigurations(ctx, configurations); err == nil {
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
	_, client, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	configurations, err := shared.AllConfigurations(command.Context(), client)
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
		shared.WriteLine(command.OutOrStdout(), "No configurations yet. Create one with: machinarchy configs create NAME --file FILE")

		return nil
	}
	rows := make([][]string, len(configurations))
	for i, c := range configurations {
		rows[i] = []string{sanitize.Line(c.Name), fmt.Sprint(c.LatestRevision), shared.LocalTime(c.CreatedAt)}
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
				if number, digest, err = shared.ParseRevision(wantedRevision); err != nil {
					return err
				}
			}
			_, client, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := shared.FindConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			var revision *api.ConfigurationRevision
			if digest != "" {
				revision, err = shared.RevisionByDigest(command.Context(), client, configuration.ID, digest)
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
			writeRevision(command.OutOrStdout(), configuration, revision, shared.NewPeople(command.Context(), f, client).Name(revision.CreatedBy))
			if revision.TextHidden {
				shared.WriteHiddenItems(command.OutOrStdout(), revision.Items)

				return nil
			}
			document, err := json.MarshalIndent(revision.Document, "", "  ")
			if err != nil {
				return err
			}
			shared.WriteLine(command.OutOrStdout(), sanitize.Text(string(document)))

			return nil
		},
	}
	command.Flags().StringVar(&wantedRevision, "revision", "", "Revision to show: a number or sha256:DIGEST (default the latest)")

	return command
}

// writeRevision writes what is known about a revision, without its document.
func writeRevision(out io.Writer, configuration *api.Configuration, revision *api.ConfigurationRevision, publisher string) {
	row := func(label, value string) { shared.WriteLine(out, fmt.Sprintf("%-11s%s", label, value)) }
	row("Name", sanitize.Line(configuration.Name))
	row("ID", sanitize.Line(configuration.ID))
	row("Revision", fmt.Sprintf("%d of %d", revision.Number, configuration.LatestRevision))
	row("SHA-256", sanitize.Line(revision.SHA256))
	row("Published", fmt.Sprintf("%s by %s", shared.LocalTime(revision.CreatedAt), publisher))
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
			_, client, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := shared.FindConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			revisions, err := shared.Collect(func(cursor string) (api.Page[api.ConfigurationRevision], error) {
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
			people := shared.NewPeople(command.Context(), f, client)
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
				rows[i] = []string{fmt.Sprint(r.Number), sanitize.Line(r.SHA256), shared.LocalTime(r.CreatedAt), people.Name(r.CreatedBy), commit, reviewed}
			}

			return printer.Table([]string{"REVISION", "SHA-256", "PUBLISHED", "BY", "COMMIT", "REVIEWED BY"}, rows)
		},
	}
}

func newConfigsCreateCommand(f *cli.Factory) *cobra.Command {
	var input documentFlags
	command := &cobra.Command{
		Use:   "create NAME --file FILE",
		Short: "Create a configuration with its first revision",
		Long: "Creates a configuration with its first revision from a YAML or JSON file. A complete example:\n" +
			"https://github.com/machinarchy/machinarchy/blob/main/docs/user/examples/configuration.yaml",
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
			document, source, err := input.read(command, f)
			if err != nil {
				return err
			}
			client, err := publishClient(command, f, document.Document)
			if err != nil {
				return err
			}
			if _, err := client.ListConfigurations(command.Context(), ""); err != nil {
				return shared.ConfigurationError("reach configurations", err)
			}
			configuration, err := client.CreateConfiguration(command.Context(), args[0], document, source, review)
			if err != nil {
				return textError(f, "create configuration", document, err)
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

			return shared.PrintStored(command, f, configuration, fmt.Sprintf("Created configuration %s, revision %d. No host is affected until it is assigned.",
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
			document, source, err := input.read(command, f)
			if err != nil {
				return err
			}
			client, err := publishClient(command, f, document.Document)
			if err != nil {
				return err
			}
			configuration, err := shared.FindConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			latest := configuration.LatestRevision
			if command.Flags().Changed("expected-revision") {
				latest = expected
			}
			revision, err := client.PublishConfigurationRevision(command.Context(), configuration.ID, latest, document, source, review)
			if err != nil {
				return textError(f, "publish revision", document, err)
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

			return shared.PrintStored(command, f, revision, message)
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
			_, client, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := shared.FindConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			prompt := fmt.Sprintf("Delete configuration %q and its %s?", sanitize.Line(configuration.Name),
				shared.Plural(int(min(configuration.LatestRevision, 1<<30)), "revision")) // #nosec G115 -- bounded above
			if err := f.RequireConfirmation(prompt); err != nil {
				return err
			}
			if err := client.DeleteConfiguration(command.Context(), configuration.ID, configuration.LatestRevision); err != nil {
				return shared.ConfigurationError("delete configuration", err)
			}
			shared.WriteLine(command.OutOrStdout(), "Deleted configuration "+sanitize.Line(configuration.Name)+".")

			return nil
		},
	}
}
