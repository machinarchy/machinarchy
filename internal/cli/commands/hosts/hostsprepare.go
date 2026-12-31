package hosts

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	lookTimeoutSeconds = 60
	maxPrepareHosts    = 50
)

// hostPreparer is the part of the client that this command needs.
type hostPreparer interface {
	PrepareHosts(ctx context.Context, input api.HostPreparationInput) (*api.HostPreparation, error)
}

type prepareOptions struct {
	access, selector string
	assignments      []string
	allow, drop      []string
	dropUnused       bool
	remove           bool
}

func newHostsPrepareCommand(f *cli.Factory) *cobra.Command {
	var o prepareOptions
	command := &cobra.Command{
		Use:   "prepare [NAME...] [-l TAGS] [--access NAME] [--for ASSIGNMENT] [--allow LINE] [--drop LINE | --drop-unused | --remove]",
		Short: "Prepare hosts for tasks that need root (owner only; over SSH it needs approval)",
		Long: "Installs or updates the root executor service on SSH hosts, without the agent, and adds the exact lines to\n" +
			"each host's own list of what the service may do. Lines that somebody wrote there by hand stay.\n" +
			"It first looks at each host's list with the host's normal access entry, which changes nothing, and shows what\n" +
			"stays, what is added and what is taken out. --dry-run stops there.\n" +
			"Then the run waits for another owner:  machinarchy run ID --approve. The only owner confirms it with the same\n" +
			"command, by naming what gets root and with a code, for at most 10 hosts. It logs in once with --access, a\n" +
			"separate access entry whose login can run sudo without a password.\n\n" +
			"--for adds what an assignment needs; without names or -l it takes the hosts of the assignment.\n" +
			"--allow adds one line: a task name, or a task for one exact target, such as 'config.apply group web'.\n" +
			"--drop and --drop-unused take out lines that hosts prepare added. Without any of them only the program and key are renewed.\n\n" +
			"For hosts with the agent, --for prints a command instead, with one --allow for each line and no token. Whoever is\n" +
			"root there runs it: the server cannot write that list. It needs no --access and no approval, and the audit trail\n" +
			"says which lines were handed out and to whom.",
		Example: "  machinarchy hosts prepare --for web-nginx --access sudo-admin --dry-run\n" +
			"  machinarchy hosts prepare web-03 --for web-nginx --access sudo-admin\n" +
			"  machinarchy hosts prepare web-07 --for web-nginx        # a host with the agent\n" +
			"  machinarchy hosts prepare -l tier=web --access sudo-admin --allow executor.probe\n" +
			"  machinarchy hosts prepare web-01 --access sudo-admin --drop-unused\n" +
			"  machinarchy hosts prepare web-01 --access sudo-admin --remove",
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			if err := o.check(command, args); err != nil {
				return err
			}

			return prepareHosts(command, f, args, o)
		},
	}
	flags := command.Flags()
	flags.StringVar(&o.access, "access", "", "Access entry (name or ID) whose login can use sudo")
	if err := command.RegisterFlagCompletionFunc("access", shared.CompleteAccessNames(f, false)); err != nil {
		panic(err.Error()) // the flag was defined just above
	}
	flags.StringVarP(&o.selector, "tagged", "l", "", "Prepare the hosts with these tags, for example tier=web")
	cli.CompleteFlag(command, "tagged", shared.CompleteTags(f))
	flags.StringArrayVar(&o.assignments, "for", nil, "Add the lines this assignment needs (repeatable)")
	cli.CompleteFlag(command, "for", shared.CompleteAssignmentNames(f))
	flags.StringArrayVar(&o.allow, "allow", nil, "Add this line to the list (repeatable)")
	flags.StringArrayVar(&o.drop, "drop", nil, "Take out this line that hosts prepare added (repeatable)")
	flags.BoolVar(&o.dropUnused, "drop-unused", false, "Take out the lines that no assignment of the host needs any more")
	flags.BoolVar(&o.remove, "remove", false, "Uninstall the root executor")

	return command
}

// check refuses what the server would refuse, before anything is sent.
func (o *prepareOptions) check(command *cobra.Command, args []string) error {
	switch {
	case len(args) > 0 && o.selector != "":
		return clierr.Usagef("give host names, or -l TAGS")
	case len(args) == 0 && o.selector == "" && len(o.assignments) == 0:
		return clierr.Usagef("give host names, -l TAGS, or --for ASSIGNMENT for the hosts of an assignment")
	case o.access == "" && len(o.assignments) == 0:
		return errNoSudoAccess()
	case o.remove && (len(o.assignments) > 0 || len(o.drop) > 0 || o.dropUnused || command.Flags().Changed("allow")):
		return clierr.Usagef("--remove takes no lines: it uninstalls the root executor")
	}
	var lines []string
	for _, text := range o.allow {
		// Task names alone may be given as a list, as before.
		parts := []string{text}
		if !strings.Contains(strings.TrimSpace(text), " ") {
			parts = strings.Split(text, ",")
		}
		for _, line := range parts {
			switch line = strings.TrimSpace(line); line {
			case "":
				return clierr.Newf(clierr.ExitUsage, "machinarchy hosts prepare NAME --access ENTRY --drop LINE",
					"--allow adds a line and cannot be empty; to take lines out use --drop or --drop-unused")
			case "config.observe", "config.apply":
				return clierr.Newf(clierr.ExitUsage, "machinarchy hosts prepare --for ASSIGNMENT --access ENTRY",
					"--allow cannot take %s alone: a host allows it for each item. --for adds the lines an assignment needs", line)
			}
			lines = append(lines, line)
		}
	}
	o.allow = lines

	return nil
}

// errNoSudoAccess: only hosts with the agent are prepared without that entry.
func errNoSudoAccess() error {
	return clierr.Usagef("--access is required: the access entry whose login can use sudo")
}

func prepareHosts(command *cobra.Command, f *cli.Factory, args []string, o prepareOptions) error {
	ctx, out := command.Context(), f.Streams.ErrOut
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return err
	}
	preparer, ok := client.(hostPreparer)
	if !ok {
		return clierr.Newf(clierr.ExitFailure, "", "this client cannot prepare hosts")
	}
	profileID := ""
	if o.access != "" {
		if profileID, err = shared.ResolveProfile(command, client, o.access); err != nil {
			return err
		}
	}
	renv, err := shared.NewRunEnv(ctx, f, client)
	if err != nil {
		return err
	}
	rule, set, err := hostsForTheRun(command, f, client, renv, args, &o)
	if err != nil || set == nil {
		return err
	}
	// The look opens connections, so a protected env is confirmed before it.
	if err := confirmEnvsOf(f, renv, set.Hosts); err != nil {
		return err
	}
	quiet := f.Config().Quiet()
	if !quiet {
		shared.WriteLine(out, "Looking at the list of "+shared.Plural(len(set.Hosts), "host")+". This changes nothing.")
	}
	look, err := lookAtHosts(command, f, client, rule, set)
	if err != nil {
		return err
	}

	input := api.HostPreparationInput{LookID: look.ID, AccessProfileID: profileID, Assignments: o.assignments, Allow: o.allow, Drop: o.drop,
		DropUnused: o.dropUnused, Remove: o.remove, ValidateOnly: true}
	shown, err := preparer.PrepareHosts(ctx, input)
	if err != nil {
		return fmt.Errorf("work out the lists: %w", err)
	}
	if f.DryRun() {
		if printer, err := f.Printer(command.OutOrStdout(), output.FormatTable); err == nil && printer.Format() != output.FormatTable {
			return printer.Document(shown)
		}
	}
	// Also with --quiet: nobody is asked about lines that were not shown.
	shared.WritePreparation(out, shown.PrepareInput, shared.PrepareHostNames(look))
	if len(shown.UsersWithUnknownGroups) > 0 {
		shared.WriteLine(out, fmt.Sprintf("A host may have to take other groups away from %s. Each of those groups needs one more line: --allow 'config.apply group NAME'.",
			shared.Summarize(shown.UsersWithUnknownGroups, maxPrepareHosts)))
	}
	if f.DryRun() {
		shared.WriteLine(out, "Nothing was changed (--dry-run).")

		return nil
	}
	question := "Ask another owner to approve it?"
	if shared.SoleOwner(ctx, client) {
		question = "Ask for it? Then you confirm it yourself, with a code from your authenticator app."
	}
	if err := f.RequireConfirmation(question); err != nil {
		return err
	}
	input.ValidateOnly = false
	made, err := preparer.PrepareHosts(ctx, input)
	if err != nil {
		return fmt.Errorf("prepare the hosts (if the answer was lost, the run may exist: machinarchy run --state PendingApproval): %w", err)
	}
	if err := shared.CheckOperation(made.Operation, "POST /api/v1/managed/host-preparations"); err != nil {
		return err
	}
	if !reflect.DeepEqual(made.PrepareInput, shown.PrepareInput) {
		// Something changed in between, such as the revision of the assignment.
		shared.WriteLine(out, "")
		shared.WriteLine(out, "Careful: this is not what you confirmed, because something changed meanwhile. The run waits with this:")
		shared.WritePreparation(out, made.PrepareInput, shared.PrepareHostNames(look))
		shared.WriteLine(out, "If you do not want that:  machinarchy run "+shared.ShortRunID(made.Operation.ID)+" --cancel")
	}
	pending := shared.ReportPendingApproval(command, f, client, made.Operation, quiet)
	if !quiet {
		shared.WriteLine(out, "Whoever controls the server can use the sudo login as long as its access entry is stored. When the hosts are prepared, remove it:  machinarchy access remove "+
			sanitize.Line(o.access))
	}

	return pending
}

// hostsForTheRun are the hosts over SSH, and o keeps only their assignments. For
// those with the agent it prints the command first; nil means no others are left.
func hostsForTheRun(command *cobra.Command, f *cli.Factory, client api.Client, renv shared.RunEnv, args []string, o *prepareOptions) (rule api.TargetRule, set *api.TargetSet, err error) {
	ctx := command.Context()
	rule = api.TargetRule{Include: args, Selector: o.selector}
	if len(args) > 0 || o.selector != "" {
		if set, err = previewPrepare(ctx, client, rule); err != nil || len(o.assignments) == 0 {
			return rule, set, err
		}
	}
	split, err := splitForPrepare(ctx, client, set, *o)
	if err != nil {
		return rule, nil, err
	}
	if len(split.agents) > 0 {
		if err := confirmAndPrepareAgents(command, f, client, renv, split, *o); err != nil || len(split.ssh) == 0 {
			return rule, nil, err
		}
		shared.WriteLine(command.ErrOrStderr(), "")
	} else if set != nil {
		return rule, set, nil
	}
	rule, o.assignments = api.TargetRule{Include: split.ssh}, split.sshAssignments
	set, err = previewPrepare(ctx, client, rule)

	return rule, set, err
}

func previewPrepare(ctx context.Context, client api.Client, rule api.TargetRule) (*api.TargetSet, error) {
	set, err := shared.PreviewRule(ctx, client, rule)
	if err != nil {
		return nil, err
	}
	if len(set.Hosts) > maxPrepareHosts {
		return nil, clierr.Newf(clierr.ExitUsage, "name some of them, or use -l TAGS", "one run prepares at most %d hosts, and these are %d", maxPrepareHosts, len(set.Hosts))
	}
	return set, nil
}

func confirmEnvsOf(f *cli.Factory, renv shared.RunEnv, hosts []api.Host) error {
	for _, env := range shared.ProtectedEnvsOf(f, renv.Index, hosts) {
		if err := shared.ConfirmProtectedEnv(f, env, true); err != nil {
			return err
		}
	}
	return nil
}

// splitForPrepare sorts the hosts of the assignments, or of set when hosts were
// named, before anything is shown. Hosts with SSH need --access.
func splitForPrepare(ctx context.Context, client api.Client, set *api.TargetSet, o prepareOptions) (prepareSplit, error) {
	lists, err := readAssignments(ctx, client, o.assignments)
	if err != nil {
		return prepareSplit{}, err
	}
	var named []string
	if set != nil {
		named = make([]string, len(set.Hosts))
		for i := range set.Hosts {
			named[i] = set.Hosts[i].Metadata.ID
		}
	}
	split := splitHosts(lists, o.assignments, named)
	switch {
	case len(split.unmatched) > 0:
		return split, clierr.Newf(clierr.ExitUsage, "machinarchy assignments show "+sanitize.Line(o.assignments[0]), "none of these assignments matches host %s", nameOfHost(set, split.unmatched[0]))
	case len(split.ssh)+len(split.agents) == 0:
		return split, clierr.Newf(clierr.ExitNotFound, "machinarchy assignments show "+sanitize.Line(o.assignments[0]), "no host matches now, so there is nothing to prepare")
	case len(split.ssh) > 0 && o.access == "":
		return split, errNoSudoAccess()
	case len(split.ssh) == 0 && (len(o.drop) > 0 || o.dropUnused):
		return split, clierr.Newf(clierr.ExitUsage, "", "these hosts have the agent, and lines are taken out by hand there, as root in /etc/machinarchy/executor/allow")
	case len(split.agents) > maxPrepareHosts:
		return split, clierr.Newf(clierr.ExitUsage, "name some of them, or use -l TAGS", "at most %d hosts are prepared at once, and %d have the agent", maxPrepareHosts, len(split.agents))
	}
	return split, nil
}

func nameOfHost(set *api.TargetSet, id string) string {
	for i := range set.Hosts {
		if set.Hosts[i].Metadata.ID == id {
			return sanitize.Line(set.Hosts[i].Metadata.Name)
		}
	}
	return sanitize.Line(id)
}

// confirmAndPrepareAgents prints the commands for the hosts with the agent.
func confirmAndPrepareAgents(command *cobra.Command, f *cli.Factory, client api.Client, renv shared.RunEnv, split prepareSplit, o prepareOptions) error {
	set, err := previewPrepare(command.Context(), client, api.TargetRule{Include: split.agents})
	if err != nil {
		return err
	}
	if err := confirmEnvsOf(f, renv, set.Hosts); err != nil {
		return err
	}
	if len(o.drop) > 0 || o.dropUnused {
		shared.WriteLine(command.ErrOrStderr(), "On hosts with the agent nothing is taken out: do that by hand, as root in /etc/machinarchy/executor/allow.")
	}
	return prepareAgents(command, f, client, split, o.allow, len(split.ssh) > 0)
}

// lookAtHosts reads the list of each host. A host whose list cannot be read ends
// the command: nothing is prepared without knowing what is there.
func lookAtHosts(command *cobra.Command, f *cli.Factory, client api.Client, rule api.TargetRule, set *api.TargetSet) (*api.Operation, error) {
	op, err := client.SubmitOperation(command.Context(), api.OperationInput{Targets: rule, ExpectTargetsHash: set.TargetsHash,
		Work: api.WorkOf(nil, &api.TaskSpec{Name: api.TaskExecutorLook, TimeoutSeconds: lookTimeoutSeconds}), IdempotencyKey: shared.NewIdempotencyKey()})
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == 409 && apiErr.Field("code") == "targets_changed" {
		return nil, clierr.Newf(clierr.ExitConflict, "run the command again", "the set of hosts changed meanwhile. Nothing was changed")
	}
	if err != nil {
		return nil, fmt.Errorf("look at the hosts: %w", err)
	}
	if err := shared.CheckOperation(op, "POST /api/v1/managed/operations"); err != nil {
		return nil, err
	}
	if op, err = shared.WatchRun(command, f, client, op.ID, shared.WatchOptions{}); err != nil {
		return nil, fmt.Errorf("look at the hosts: %w", err)
	}
	failed := 0
	for _, target := range op.Status.Targets {
		if target.State == "Succeeded" {
			continue
		}
		failed++
		why := strings.ToLower(target.State)
		if target.Result != nil && target.Result.ErrorClass != "" {
			why = target.Result.ErrorClass
			if explained := target.Result.Explanation; explained != nil {
				why += ": " + explained.Summary + " " + explained.Next
			}
		}
		shared.WriteLine(f.Streams.ErrOut, "  "+sanitize.Line(target.Spec.DisplayName)+"   "+sanitize.Line(why))
	}
	if failed > 0 {
		return nil, clierr.Newf(clierr.ExitFailure, "machinarchy run "+shared.ShortRunID(op.ID),
			"the list of %s could not be read. Nothing was changed", shared.Plural(failed, "host"))
	}

	return op, nil
}
