package assignments

import (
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
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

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
	waitForHosts               bool
}

func (o *assignmentFlags) register(command *cobra.Command, f *cli.Factory) {
	flags := command.Flags()
	flags.StringVar(&o.configuration, "configuration", "", "Configuration name or ID")
	flags.StringVar(&o.revision, "revision", "", "Revision to pin: a number or sha256:DIGEST (default the latest of a newly chosen configuration)")
	flags.StringVar(&o.on, "on", "", "Which hosts: host names, a pattern like web-*, tags like tier=web, or all")
	flags.StringVar(&o.except, "except", "", "Leave these hosts out (names or patterns)")
	flags.StringArrayVar(&o.groups, "group", nil, "Which hosts: those of this group (repeatable)")
	flags.StringVar(&o.mode, "mode", "", "detect (default: only record drift) or enforce (apply drifted items on its own, a few times, with backoff)")
	cli.CompleteFlag(command, "mode", cli.CompleteFixed("detect", "enforce"))
	flags.BoolVar(&o.waitForHosts, "wait-for-hosts", false, "Also accept it when no host matches yet; it then waits for the first one in its env")
	flags.IntVar(&o.maxTargets, "max-targets", 0, "Refuse the assignment when it matches more hosts than this, 1 to 200")
	flags.IntVar(&o.maxBatchSize, "max-batch-size", 0, "Change at most this many hosts at once, in an apply or in each rollout batch (detect mode; 0 removes the limit)")
	flags.BoolVar(&o.localConvergence, "local-convergence", false, "Let each agent re-apply a signed catalog of this enforce assignment on its own (--local-convergence=false turns it off)")
	flags.DurationVar(&o.localInterval, "local-interval", 0, "How often an agent re-applies its catalog, 5m to 2h (default 15m)")
	flags.DurationVar(&o.localWindow, "local-window", 0, "How long each catalog stays valid, at least twice the interval, at most 4h (default 1h)")
	shared.RegisterGroupFlagCompletion(command, f, "group")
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
		if o.revisionNumber, o.revisionDigest, err = shared.ParseRevision(o.revision); err != nil {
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
	case flags.Changed("max-targets") && (o.maxTargets < 1 || o.maxTargets > shared.MaxRunTargets):
		return clierr.Usagef("--max-targets must be 1 to %d", shared.MaxRunTargets)
	case flags.Changed("max-batch-size") && (o.maxBatchSize < 0 || o.maxBatchSize > shared.MaxRunTargets):
		return clierr.Usagef("--max-batch-size must be 0 (no limit) to %d", shared.MaxRunTargets)
	case flags.Changed("local-interval") && (o.localInterval < 5*time.Minute || o.localInterval > 2*time.Hour):
		return clierr.Usagef("--local-interval must be 5m to 2h")
	case flags.Changed("local-window") && (o.localWindow <= 0 || o.localWindow > 4*time.Hour):
		return clierr.Usagef("--local-window must be at most 4h")
	}

	return nil
}

// pinned is the number --revision names, looking a digest up in the configuration.
func (o *assignmentFlags) pinned(ctx context.Context, client api.ConfigurationClient, configurationID string) (uint64, error) {
	if o.revisionDigest == "" {
		return o.revisionNumber, nil
	}
	revision, err := shared.RevisionByDigest(ctx, client, configurationID, o.revisionDigest)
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
		newAssignmentDeleteCommand(f), newAssignmentPlanCommand(f), newAssignmentPlansCommand(f), newAssignmentApplyCommand(f), shared.NewAssignmentDriftCommand(f),
		newAssignmentApproveCommand(f), newAssignmentPauseCommand(f), newAssignmentResumeCommand(f), newAssignmentRolloutCommand(f),
		newAssignmentDecisionsCommand(f), newAssignmentPromoteCommand(f), newAssignmentRollbackCommand(f), newAssignmentAllowListCommand(f))
	shared.CompleteChildren(command, shared.CompleteAssignmentNames(f), "show", "update", "promote", "rollback", "delete", "plan", "drift", "approve", "pause", "resume", "decisions", "allow-list")
	shared.CompleteChildren(command, shared.CompletePlanIDs(f), "apply")

	return command
}

func listAssignments(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	_, client, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	assignments, err := shared.AllAssignments(command.Context(), client)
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
		shared.WriteLine(command.OutOrStdout(), "No assignments yet. Create one with: machinarchy assignments create NAME --configuration NAME --on HOST --max-targets 1")

		return nil
	}
	configurations, err := shared.AllConfigurations(command.Context(), client)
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
			shared.RuleText(a.Targets), fmt.Sprint(a.MaxTargets)}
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
			client, configurations, err := shared.ConfigurationClient(command, f)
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

			return showAssignment(command, f, client, configurations, *a)
		},
	}
}

func showAssignment(command *cobra.Command, f *cli.Factory, client api.Client, configurations api.ConfigurationClient, a api.ConfigAssignment) error {
	configuration, err := shared.FindConfiguration(command.Context(), configurations, a.ConfigurationID)
	if err != nil {
		return err
	}
	names := map[string]string{}
	if len(a.AcceptedHosts) > 0 {
		hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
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
	people := shared.NewPeople(command.Context(), f, client)
	editor := people.Actor(api.PlanActor{UserID: a.UpdatedBy, APITokenID: a.UpdatedByTokenID})

	out := command.OutOrStdout()
	row := func(label, value string) { shared.WriteLine(out, fmt.Sprintf("%-11s%s", label, value)) }
	row("Name", sanitize.Line(a.Name))
	row("ID", sanitize.Line(a.ID))
	row("Config", fmt.Sprintf("%s, revision %d of %d", sanitize.Line(configuration.Name), a.Revision, configuration.LatestRevision))
	row("Mode", sanitize.Line(a.Mode))
	row("Targets", fmt.Sprintf("%s (at most %d hosts)", shared.RuleText(a.Targets), a.MaxTargets))
	if a.WaitingForHosts {
		row("Hosts", "none matches yet; it waits for the first one")
	}
	if a.MaxBatchSize > 0 {
		row("Batch max", fmt.Sprintf("%d hosts at once", a.MaxBatchSize))
	}
	row("Confirmed", shared.ValueOrDash(sanitize.Line(strings.Join(a.ConfirmEnvironment, ", "))))
	if a.LocalConvergence {
		row("Local", fmt.Sprintf("agents re-apply a signed catalog every %s, valid %s", time.Duration(a.LocalIntervalSeconds)*time.Second, time.Duration(a.LocalWindowSeconds)*time.Second))
	}
	if len(accepted) > 0 {
		row("Accepted", shared.Summarize(accepted, 10))
	}
	row("Edited", fmt.Sprintf("%s by %s", shared.LocalTime(a.UpdatedAt), editor))
	row("Version", fmt.Sprint(a.ResourceVersion))
	if a.Enforcement != nil {
		row("Enforce", enforcementText(people, a.Enforcement))
	}
	if len(required) > 0 {
		row("Re-accept", fmt.Sprintf("%s: changed since acceptance. An owner runs: machinarchy assignments update %s --accept",
			shared.Summarize(required, 10), sanitize.Line(a.Name)))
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

	return shared.RefersToSecrets(document), nil
}

func newAssignmentDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete an assignment",
		Long:    "No host is changed.",
		Example: "  machinarchy assignments delete web-motd",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, client, err := shared.ConfigurationClient(command, f)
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
				return shared.ConfigurationError("delete assignment", err)
			}
			shared.WriteLine(command.OutOrStdout(), "Deleted assignment "+sanitize.Line(a.Name)+". No host was changed.")

			return nil
		},
	}
}

// enforcementText says whether an enforce assignment acts.
func enforcementText(people *shared.People, e *api.EnforcementStatus) string {
	switch e.State {
	case "active":
		return enforcementReleased(people, e)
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
			"that match now. Any change to the assignment, or a protected host that newly matches, needs approval again. The\n" +
			"only owner confirms their own change instead, with a code from their authenticator app.",
		Example: "  machinarchy assignments show web-motd\n  machinarchy assignments approve web-motd",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			f.RequireOwner()
			_, client, err := shared.ConfigurationClient(command, f)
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
				return shared.ConfigurationError("approve enforcement", err)
			}
			text := "active"
			if approved.Enforcement != nil {
				text = enforcementText(shared.NewPeople(command.Context(), f, client), approved.Enforcement)
			}
			shared.WriteLine(command.OutOrStdout(), "Enforcement of "+sanitize.Line(approved.Name)+": "+text)

			return nil
		},
	}
}
