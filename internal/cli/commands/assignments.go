package commands

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// The `assignments` commands pin a Configuration revision to hosts in detect
// or enforce mode (ADR-078). In detect mode only `apply` changes a host, as a
// plan showed; `plan` observes them.

// assignmentFlags are the definition flags of create and update.
type assignmentFlags struct {
	configuration, on, except, mode string
	groups                          []string
	revision                        string
	// revisionNumber and revisionDigest are revision, parsed by check.
	revisionNumber             uint64
	revisionDigest             string
	maxTargets, maxBatchSize   int
	localConvergence           bool
	localInterval, localWindow time.Duration
}

func (o *assignmentFlags) register(command *cobra.Command, f *cli.Factory) {
	flags := command.Flags()
	flags.StringVar(&o.configuration, "configuration", "", "Configuration name or ID")
	flags.StringVar(&o.revision, "revision", "", "Revision to pin: a number or sha256:DIGEST (default the latest of a newly chosen configuration)")
	flags.StringVar(&o.on, "on", "", "Which hosts: host names, a pattern like web-*, tags like tier=web, or all")
	flags.StringVar(&o.except, "except", "", "Leave these hosts out (names or patterns)")
	flags.StringArrayVar(&o.groups, "group", nil, "Which hosts: those of this group (repeatable)")
	flags.StringVar(&o.mode, "mode", "", "detect (default: only record drift) or enforce (apply drifted items on its own, a few times, with backoff)")
	flags.IntVar(&o.maxTargets, "max-targets", 0, "Refuse the assignment when it matches more hosts than this, 1 to 200")
	flags.IntVar(&o.maxBatchSize, "max-batch-size", 0, "Change at most this many hosts at once, in an apply or in each rollout batch (detect mode; 0 removes the limit)")
	flags.BoolVar(&o.localConvergence, "local-convergence", false, "Let each agent re-apply a signed catalog of this enforce assignment on its own (--local-convergence=false turns it off)")
	flags.DurationVar(&o.localInterval, "local-interval", 0, "How often an agent re-applies its catalog, 5m to 24h (default 15m)")
	flags.DurationVar(&o.localWindow, "local-window", 0, "How long each catalog stays valid, at least twice the interval, at most 24h (default 1h)")
	registerGroupFlagCompletion(command, f, "group")
}

// apply copies the local convergence flags that were set into spec.
func (o *assignmentFlags) applyLocal(command *cobra.Command, spec *api.ConfigAssignmentSpec) {
	flags := command.Flags()
	if flags.Changed("local-convergence") {
		spec.LocalConvergence = o.localConvergence
		if !o.localConvergence {
			spec.LocalIntervalSeconds, spec.LocalWindowSeconds = 0, 0
		}
	}
	if flags.Changed("local-interval") {
		spec.LocalIntervalSeconds = int(o.localInterval / time.Second)
	}
	if flags.Changed("local-window") {
		spec.LocalWindowSeconds = int(o.localWindow / time.Second)
	}
}

// check refuses flag values before anything is sent.
func (o *assignmentFlags) check(command *cobra.Command) error {
	flags := command.Flags()
	if flags.Changed("revision") {
		var err error
		if o.revisionNumber, o.revisionDigest, err = parseRevision(o.revision); err != nil {
			return err
		}
	}
	switch {
	// An empty --on next to --group (an unset variable) would silently widen
	// the assignment to the whole groups.
	case flags.Changed("on") && strings.TrimSpace(o.on) == "":
		return clierr.Usagef("--on needs a target")
	case flags.Changed("except") && !flags.Changed("on") && !flags.Changed("group"):
		return clierr.Usagef("--except needs --on or --group")
	case flags.Changed("mode") && o.mode != "detect" && o.mode != "enforce":
		return clierr.Usagef("--mode is detect or enforce")
	case flags.Changed("max-targets") && (o.maxTargets < 1 || o.maxTargets > maxRunTargets):
		return clierr.Usagef("--max-targets must be 1 to %d", maxRunTargets)
	case flags.Changed("max-batch-size") && (o.maxBatchSize < 0 || o.maxBatchSize > maxRunTargets):
		return clierr.Usagef("--max-batch-size must be 0 (no limit) to %d", maxRunTargets)
	case flags.Changed("local-interval") && (o.localInterval < 5*time.Minute || o.localInterval > 24*time.Hour):
		return clierr.Usagef("--local-interval must be 5m to 24h")
	case flags.Changed("local-window") && (o.localWindow <= 0 || o.localWindow > 24*time.Hour):
		return clierr.Usagef("--local-window must be at most 24h")
	}

	return nil
}

// pinned is the number --revision names, looking a digest up in the configuration.
func (o *assignmentFlags) pinned(ctx context.Context, client api.ConfigurationClient, configurationID string) (uint64, error) {
	if o.revisionDigest == "" {
		return o.revisionNumber, nil
	}
	revision, err := revisionByDigest(ctx, client, configurationID, o.revisionDigest)
	if err != nil {
		return 0, err
	}

	return revision.Number, nil
}

// findAssignment reads one assignment by name or ID.
func findAssignment(ctx context.Context, client api.ConfigurationClient, ref string) (*api.ConfigAssignment, error) {
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not an assignment name or ID", sanitize.Line(ref))
	}
	assignment, err := client.GetConfigAssignment(ctx, ref)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy assignments",
			"no assignment %q (a server older than configurations answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read assignment: %w", err)
	}

	return assignment, nil
}

func allAssignments(ctx context.Context, client api.ConfigurationClient) ([]api.ConfigAssignment, error) {
	assignments, err := collect(func(cursor string) (api.Page[api.ConfigAssignment], error) {
		return client.ListConfigAssignments(ctx, cursor)
	})
	if err != nil {
		return nil, configurationError("reach configurations", err)
	}
	slices.SortFunc(assignments, func(a, b api.ConfigAssignment) int { return strings.Compare(a.Name, b.Name) })

	return assignments, nil
}

// NewAssignmentsCommand manages which hosts a configuration revision is for.
func NewAssignmentsCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "assignments",
		Short: "List and manage which hosts a configuration is for",
		Long: "An assignment pins one revision of a configuration to hosts. In detect mode (the default) it records what should be\n" +
			"there and changes nothing; in enforce mode the server also applies drifted items on its own. Where applying needs approval, or a host is in a protected\n" +
			"environment, an enforce assignment only records drift until an owner other than its last editor runs `assignments approve`. For a revision with secret references only an owner's login session may write\n" +
			"it, and the exact hosts shown are accepted.",
		Example: "  machinarchy assignments\n  machinarchy assignments create web-motd --configuration motd --on tier=web --max-targets 10\n" +
			"  machinarchy assignments show web-motd\n  machinarchy assignments plan web-motd\n  machinarchy assignments apply PLAN-ID",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return listAssignments(command, f)
		},
	}
	command.AddCommand(newAssignmentShowCommand(f), newAssignmentCreateCommand(f), newAssignmentUpdateCommand(f),
		newAssignmentDeleteCommand(f), newAssignmentPlanCommand(f), newAssignmentApplyCommand(f), newAssignmentDriftCommand(f),
		newAssignmentApproveCommand(f), newAssignmentPauseCommand(f), newAssignmentResumeCommand(f), newAssignmentRolloutCommand(f),
		newAssignmentDecisionsCommand(f), newAssignmentPromoteCommand(f), newAssignmentRollbackCommand(f))
	completeChildren(command, completeAssignmentNames(f), "show", "update", "promote", "rollback", "delete", "plan", "drift", "approve", "pause", "resume", "decisions")

	return command
}

func completeAssignmentNames(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if configurations, ok := client.(api.ConfigurationClient); ok {
			if all, err := allAssignments(ctx, configurations); err == nil {
				for _, assignment := range all {
					names = append(names, assignment.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func listAssignments(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	_, client, err := configurationClient(command, f)
	if err != nil {
		return err
	}
	assignments, err := allAssignments(command.Context(), client)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(assignments)
	}
	if f.Config().Quiet() {
		names := make([]string, len(assignments))
		for i, assignment := range assignments {
			names[i] = sanitize.Line(assignment.Name)
		}

		return printer.IDs(names)
	}
	if len(assignments) == 0 {
		writeLine(command.OutOrStdout(), "No assignments yet. Create one with: machinarchy assignments create NAME --configuration NAME --on HOST --max-targets 1")

		return nil
	}
	configurations, err := allConfigurations(command.Context(), client)
	if err != nil {
		return err
	}
	rows := make([][]string, len(assignments))
	for i, a := range assignments {
		name := a.ConfigurationID
		if at := slices.IndexFunc(configurations, func(c api.Configuration) bool { return c.ID == a.ConfigurationID }); at >= 0 {
			name = configurations[at].Name
		}
		rows[i] = []string{sanitize.Line(a.Name), sanitize.Line(name), fmt.Sprint(a.Revision), sanitize.Line(a.Mode),
			ruleText(a.Targets), fmt.Sprint(a.MaxTargets)}
	}

	return printer.Table([]string{"NAME", "CONFIG", "REVISION", "MODE", "TARGETS", "MAX"}, rows)
}

func newAssignmentShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show an assignment and the hosts that need acceptance again",
		Example: "  machinarchy assignments show web-motd\n  machinarchy assignments show web-motd -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, configurations, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), configurations, args[0])
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(a)
			}

			return showAssignment(command, client, configurations, *a)
		},
	}
}

func showAssignment(command *cobra.Command, client api.Client, configurations api.ConfigurationClient, a api.ConfigAssignment) error {
	configuration, err := findConfiguration(command.Context(), configurations, a.ConfigurationID)
	if err != nil {
		return err
	}
	names := map[string]string{}
	if len(a.AcceptedHosts) > 0 {
		hosts, err := listAllHosts(command.Context(), client, api.HostQuery{})
		if err != nil {
			return fmt.Errorf("list hosts: %w", err)
		}
		for _, host := range hosts {
			names[host.Metadata.ID] = host.Metadata.Name
		}
	}
	// A host that is gone is shown by its ID.
	name := func(id string) string {
		if known := names[id]; known != "" {
			return known
		}

		return id
	}
	accepted := make([]string, len(a.AcceptedHosts))
	for i, host := range a.AcceptedHosts {
		accepted[i] = name(host.HostID)
	}
	required := make([]string, len(a.AcceptanceRequired))
	for i, id := range a.AcceptanceRequired {
		required[i] = name(id)
	}
	editor := fmt.Sprintf("user %d", a.UpdatedBy)
	if a.UpdatedByTokenID != 0 {
		editor += fmt.Sprintf(" with API token %d", a.UpdatedByTokenID)
	}

	out := command.OutOrStdout()
	row := func(label, value string) { writeLine(out, fmt.Sprintf("%-11s%s", label, value)) }
	row("Name", sanitize.Line(a.Name))
	row("ID", sanitize.Line(a.ID))
	row("Config", fmt.Sprintf("%s, revision %d of %d", sanitize.Line(configuration.Name), a.Revision, configuration.LatestRevision))
	row("Mode", sanitize.Line(a.Mode))
	row("Targets", fmt.Sprintf("%s (at most %d hosts)", ruleText(a.Targets), a.MaxTargets))
	if a.MaxBatchSize > 0 {
		row("Batch max", fmt.Sprintf("%d hosts at once", a.MaxBatchSize))
	}
	row("Confirmed", valueOrDash(sanitize.Line(strings.Join(a.ConfirmEnvironment, ", "))))
	if a.LocalConvergence {
		row("Local", fmt.Sprintf("agents re-apply a signed catalog every %s, valid %s", time.Duration(a.LocalIntervalSeconds)*time.Second, time.Duration(a.LocalWindowSeconds)*time.Second))
	}
	if len(accepted) > 0 {
		row("Accepted", summarize(accepted, 10))
	}
	row("Edited", fmt.Sprintf("%s by %s", scheduleTime(a.UpdatedAt), editor))
	row("Version", fmt.Sprint(a.ResourceVersion))
	if a.Enforcement != nil {
		row("Enforce", enforcementText(a.Enforcement))
	}
	if len(required) > 0 {
		row("Re-accept", fmt.Sprintf("%s: changed since acceptance. An owner runs: machinarchy assignments update %s --accept",
			summarize(required, 10), sanitize.Line(a.Name)))
	}

	return nil
}

// secretRevision reports whether a stored revision refers to a secret.
func secretRevision(ctx context.Context, client api.ConfigurationClient, configurationID string, number uint64) (bool, error) {
	revision, err := client.GetConfigurationRevision(ctx, configurationID, number)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return false, clierr.Newf(clierr.ExitNotFound, "machinarchy configs revisions NAME", "no revision %d of this configuration", number)
	}
	if err != nil {
		return false, fmt.Errorf("read revision %d: %w", number, err)
	}
	document, err := json.Marshal(revision.Document)
	if err != nil {
		return false, err
	}

	return refersToSecrets(document), nil
}

// saveAssignment previews the hosts of spec's rule, asks for the go-ahead and
// calls save with the hash that binds the rule to the preview. With secrets it
// sends the owner's login session.
func saveAssignment(command *cobra.Command, f *cli.Factory, client api.Client, renv runEnv, spec api.ConfigAssignmentSpec,
	envTotal int, secrets bool, prompt string, save func(api.ConfigurationClient, string) error) error {
	ctx := command.Context()
	if secrets {
		f.RequireOwner()
	}
	_, writer, err := configurationClient(command, f)
	if err != nil {
		return err
	}
	set, err := previewRule(ctx, client, spec.Targets)
	if err != nil {
		return err
	}
	if len(set.Hosts) > spec.MaxTargets {
		return clierr.Usagef("this matches %d hosts now, more than --max-targets %d", len(set.Hosts), spec.MaxTargets)
	}

	request := &runRequest{rule: spec.Targets, title: "Assign to", envName: renv.scope.env, envTotal: envTotal}
	protected := protectedEnvsOf(f, renv.index, set.Hosts)
	showPreview(f, renv.scope, request, set, renv.index, protected)
	writeLine(f.Streams.ErrOut, fmt.Sprintf("  Targets   %s: at most %d hosts", ruleText(spec.Targets), spec.MaxTargets))
	if spec.MaxBatchSize > 0 {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("  Batch max %d hosts at once", spec.MaxBatchSize))
	}
	if spec.Mode == "enforce" {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("  Mode      enforce, revision %d: drifted items are applied on their own, at most 3 times each", spec.Revision))
	} else {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("  Mode      detect, revision %d: no host is changed", spec.Revision))
	}
	if secrets {
		writeLine(f.Streams.ErrOut, "  Secrets   you accept these exact hosts to receive secret content")
	}
	for _, env := range protected {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("Your confirmation of env %q is stored with the assignment.", sanitize.Line(env)))
	}
	if f.DryRun() {
		writeLine(f.Streams.ErrOut, "Dry run: nothing was saved.")

		return nil
	}
	if err := confirmRun(f, request, set, protected, prompt); err != nil {
		return err
	}

	return save(writer, set.TargetsHash)
}

func newAssignmentCreateCommand(f *cli.Factory) *cobra.Command {
	var o assignmentFlags
	command := &cobra.Command{
		Use:   "create NAME --configuration NAME (--on TARGET | --group NAME) --max-targets N",
		Short: "Assign a configuration revision to hosts",
		Long: "Shows the hosts that match now and asks before saving. The rule is stored, with the active env as part of it,\n" +
			"and --max-targets bounds it: a larger match is refused, never cut short. The revision is pinned; publishing a\n" +
			"new one moves nothing.",
		Example: "  machinarchy assignments create web-motd --configuration motd --on tier=web --max-targets 10\n" +
			"  machinarchy assignments create db-motd --configuration motd --revision 2 --group db --max-targets 3",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			name := args[0]
			flags := command.Flags()
			switch {
			case !target.GroupRef(name):
				return clierr.Usagef("%q cannot be an assignment name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(name))
			case o.configuration == "":
				return clierr.Usagef("say which configuration with --configuration")
			case !flags.Changed("on") && !flags.Changed("group"):
				return clierr.Usagef("say which hosts with --on or --group")
			case !flags.Changed("max-targets"):
				return clierr.Usagef("--max-targets is required: the most hosts the assignment may match")
			}
			if err := o.check(command); err != nil {
				return err
			}
			ctx := command.Context()
			client, configurations, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			if _, err := configurations.ListConfigAssignments(ctx, ""); err != nil {
				return configurationError("reach configurations", err)
			}
			configuration, err := findConfiguration(ctx, configurations, o.configuration)
			if err != nil {
				return err
			}
			spec := api.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Mode: cmp.Or(o.mode, "detect"), MaxTargets: o.maxTargets, MaxBatchSize: o.maxBatchSize}
			if spec.Revision, err = o.pinned(ctx, configurations, configuration.ID); err != nil {
				return err
			}
			o.applyLocal(command, &spec)
			if spec.Revision == 0 {
				spec.Revision = configuration.LatestRevision
			}
			secrets, err := secretRevision(ctx, configurations, configuration.ID, spec.Revision)
			if err != nil {
				return err
			}
			renv, err := newRunEnv(ctx, f, client)
			if err != nil {
				return err
			}
			var envTotal int
			if spec.Targets, envTotal, err = targetRule(ctx, client, renv, o.on, o.except, o.groups); err != nil {
				return err
			}

			return saveAssignment(command, f, client, renv, spec, envTotal, secrets, "Create it?", func(writer api.ConfigurationClient, hash string) error {
				a, err := writer.CreateConfigAssignment(ctx, name, spec, hash)
				if err != nil {
					return configurationError("create assignment", err)
				}

				return printStored(command, f, a, fmt.Sprintf("Created assignment %s of %s revision %d. No host is changed.",
					sanitize.Line(a.Name), sanitize.Line(configuration.Name), a.Revision))
			})
		},
	}
	o.register(command, f)

	return command
}

//nolint:gocognit // predates the limit; split when next reworked
func newAssignmentUpdateCommand(f *cli.Factory) *cobra.Command {
	var o assignmentFlags
	var accept bool
	command := &cobra.Command{
		Use:   "update NAME [flags]",
		Short: "Change an assignment; what you do not name stays as it is",
		Long: "Changes an assignment and makes you its last editor. --on and --group replace all of its hosts, in the\n" +
			"active env. --configuration without --revision pins the latest revision of that configuration. --accept saves it\n" +
			"unchanged, which is how an owner accepts hosts again after they changed. The name cannot change.",
		Example: "  machinarchy assignments update web-motd --revision 3\n" +
			"  machinarchy assignments update web-motd --max-targets 20\n" +
			"  machinarchy assignments update web-motd --accept",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			flags := command.Flags()
			if !accept && !slices.ContainsFunc([]string{"configuration", "revision", "on", "group", "except", "max-targets", "max-batch-size", "local-convergence", "local-interval", "local-window"}, flags.Changed) {
				return clierr.Usagef("say what to change, for example --revision or --on, or --accept")
			}
			if err := o.check(command); err != nil {
				return err
			}
			ctx := command.Context()
			client, configurations, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			current, err := findAssignment(ctx, configurations, args[0])
			if err != nil {
				return err
			}
			spec := current.ConfigAssignmentSpec
			if flags.Changed("configuration") {
				configuration, err := findConfiguration(ctx, configurations, o.configuration)
				if err != nil {
					return err
				}
				spec.ConfigurationID, spec.Revision = configuration.ID, configuration.LatestRevision
			}
			if flags.Changed("revision") {
				if spec.Revision, err = o.pinned(ctx, configurations, spec.ConfigurationID); err != nil {
					return err
				}
			}
			if flags.Changed("max-targets") {
				spec.MaxTargets = o.maxTargets
			}
			if flags.Changed("max-batch-size") {
				spec.MaxBatchSize = o.maxBatchSize
			}
			if flags.Changed("mode") {
				spec.Mode = o.mode
			}
			o.applyLocal(command, &spec)
			// Replacing secret content needs the owner as much as adding it.
			secrets, err := secretRevision(ctx, configurations, spec.ConfigurationID, spec.Revision)
			if err != nil {
				return err
			}
			replaced, err := secretRevision(ctx, configurations, current.ConfigurationID, current.Revision)
			if err != nil {
				return err
			}
			renv, err := newRunEnv(ctx, f, client)
			if err != nil {
				return err
			}
			var envTotal int
			if flags.Changed("on") || flags.Changed("group") {
				if spec.Targets, envTotal, err = targetRule(ctx, client, renv, o.on, o.except, o.groups); err != nil {
					return err
				}
			} else {
				// A stored rule is not narrowed by the env of this command.
				renv.scope.env, renv.envID = "", 0
			}

			return saveAssignment(command, f, client, renv, spec, envTotal, secrets || replaced, "Save it?", func(writer api.ConfigurationClient, hash string) error {
				a, err := writer.UpdateConfigAssignment(ctx, current.ID, current.ResourceVersion, spec, hash)
				if err != nil {
					return configurationError("update assignment", err)
				}

				return printStored(command, f, a, fmt.Sprintf("Updated assignment %s, revision %d. No host is changed.",
					sanitize.Line(a.Name), a.Revision))
			})
		},
	}
	o.register(command, f)
	command.Flags().BoolVar(&accept, "accept", false, "Save it unchanged, accepting the hosts shown again")

	return command
}

func newAssignmentDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete an assignment",
		Long:    "No host is changed.",
		Example: "  machinarchy assignments delete web-motd",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, client, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			if err := f.RequireConfirmation(fmt.Sprintf("Delete assignment %q?", sanitize.Line(a.Name))); err != nil {
				return err
			}
			if err := client.DeleteConfigAssignment(command.Context(), a.ID, a.ResourceVersion); err != nil {
				return configurationError("delete assignment", err)
			}
			writeLine(command.OutOrStdout(), "Deleted assignment "+sanitize.Line(a.Name)+". No host was changed.")

			return nil
		},
	}
}

// enforcementText says whether an enforce assignment acts.
func enforcementText(e *api.EnforcementStatus) string {
	switch e.State {
	case "active":
		if e.ApprovedBy != 0 {
			return fmt.Sprintf("active, approved by user %d", e.ApprovedBy)
		}
		return "active"
	case "awaiting_approval", "approval_outdated", "held", "paused":
		return sanitize.Line(e.State) + ": " + sanitize.Line(e.Message)
	}

	return "unknown (" + sanitize.Line(e.State) + "): records drift only"
}

func newAssignmentApproveCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "approve NAME",
		Short: "Approve enforcement of an assignment (owner, not its last editor)",
		Long: "Where applying needs approval under the run approval policy, or a matched host is in a protected environment, an\n" +
			"enforce assignment acts as detect until an owner other than the one who last changed it approves it here. The\n" +
			"approval covers exactly the version shown, its revision and maxTargets, and, in protected environments, the hosts\n" +
			"that match now. Any change to the assignment, or a protected host that newly matches, needs approval again.",
		Example: "  machinarchy assignments show web-motd\n  machinarchy assignments approve web-motd",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			f.RequireOwner()
			_, client, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			if err := f.RequireConfirmation(fmt.Sprintf("Approve enforcement of assignment %q (version %d, at most %d hosts)?",
				sanitize.Line(a.Name), a.ResourceVersion, a.MaxTargets)); err != nil {
				return err
			}
			approved, err := client.ApproveConfigEnforcement(command.Context(), a.ID, a.ResourceVersion)
			if err != nil {
				return configurationError("approve enforcement", err)
			}
			text := "active"
			if approved.Enforcement != nil {
				text = enforcementText(approved.Enforcement)
			}
			writeLine(command.OutOrStdout(), "Enforcement of "+sanitize.Line(approved.Name)+": "+text)

			return nil
		},
	}
}
