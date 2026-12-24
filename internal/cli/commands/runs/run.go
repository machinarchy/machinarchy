package runs

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// NewRunCommand is the one command for running, listing, following, retrying
// and cancelling runs (docs/reference/cli-spec/02-commands.md section 3.10).
func NewRunCommand(f *cli.Factory) *cobra.Command {
	var o shared.RunOptions
	command := &cobra.Command{
		Use:   "run [ID] [--on TARGET] [--group NAME]... [--except TARGET] [-- PROGRAM [ARG...]]",
		Short: "Run a program or capability on hosts, and list, follow, retry or cancel runs",
		Long: "Run a program on hosts, then wait and show what happened, grouped: hosts that printed the same are one line.\n" +
			"The program is an argument list, never a shell string. You see the hosts first and confirm; the run is bound to\n" +
			"the hosts you saw, so if the set changed meanwhile, nothing runs.\n\n" +
			"  run --on TARGET [--except TARGET] -- PROGRAM [ARG...]    run it, wait, show the grouped result\n" +
			"  run --on TARGET --do CAPABILITY [KEY=VALUE...]           run an agent capability\n" +
			"  run --template NAME [--param KEY=VALUE]... [--on TARGET] run a saved template (see templates)\n" +
			"  run --group NAME [--on TAGS] -- PROGRAM [ARG...]         run on the hosts of a group (see hosts groups)\n" +
			"  run                                                      the recent runs\n" +
			"  run ID                                                   the result of one run\n" +
			"  run ID --host NAME [--stream stdout|stderr] [--follow]   the full output of one host\n" +
			"  run ID --follow                                          watch a run that is going\n" +
			"  run ID --export FILE|-                                   save a finished run with its output as JSON\n" +
			"  run ID --approve | --reject                              (owner) decide a run that waits for approval\n" +
			"  run ID --retry-failed                                    run it again on the hosts that failed\n" +
			"  run ID --cancel                                          ask for the run to be cancelled\n\n" +
			"TARGET is host names (web-01,web-02), a name pattern (web-*), tags (tier=web or tier=web,region in (eu,us)),\n" +
			"or all. Names and tags are not mixed. The active env limits the hosts; --env any lifts it. A tag called env is\n" +
			"just a tag: use --env to pick an env. A run targets at most 200 hosts.\n" +
			"--group (repeatable) runs on the hosts of any of the groups; --on may then hold only tags, which narrow them.\n\n" +
			"A run is detached from your terminal with --detach, or when --timeout is above 15 minutes. Ctrl+C while\n" +
			"watching only stops the watching; the run keeps going. IDs are r- and the first characters, shown as r-xxxxxxxx.\n\n" +
			"The CLI never sends a run twice by itself. When no answer came it shows the --idempotency-key it sent, or use\n" +
			"your own: the same command with the same key returns the run already created, if the server honors keys.\n\n" +
			"Capabilities known today: " + strings.Join(shared.KnownCapabilities, ", ") + ". The server decides what it accepts; the\n" +
			"names and values are sent as you type them.\n\n" +
			"Exit codes: 0 every host succeeded, 8 some failed, 9 all failed, 5 --wait-timeout elapsed, 130 interrupted.",
		Example: "  machinarchy run --on tier=web -- systemctl is-active nginx\n" +
			"  machinarchy run --on 'web-*' --except web-02 -- uptime\n" +
			"  machinarchy run --on db-01 --do service.status service=postgresql.service\n" +
			"  machinarchy run --group web --group lb -- uptime\n" +
			"  machinarchy run --template restart --param unit=nginx --on tier=web\n" +
			"  machinarchy run --on all --detach -- /opt/backup/run.sh\n" +
			"  machinarchy run r-4k2p9x1a --host web-01\n" +
			"  machinarchy run r-4k2p9x1a --retry-failed",
		Args:        cobra.ArbitraryArgs,
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			return dispatchRun(command, f, &o, args)
		},
	}

	flags := command.Flags()
	flags.StringVar(&o.On, "on", "", "Where to run: host names, a pattern like web-*, tags like tier=web, or all")
	flags.StringVar(&o.Except, "except", "", "Leave these hosts out (names or patterns)")
	flags.StringArrayVar(&o.HostGroups, "group", nil, "Where to run: the hosts of this group (repeatable)")
	flags.StringVar(&o.Do, "do", "", "Run this agent capability instead of a program; inputs follow as KEY=VALUE")
	flags.StringVar(&o.InputJSON, "input-json", "", "With --do: the input as a JSON object, for values that are not text")
	flags.StringVar(&o.Template, "template", "", "Run this template (see templates); without --on, on its default target")
	flags.Uint64Var(&o.TemplateRevision, "revision", 0, "With --template: the revision to run (default the latest)")
	flags.StringArrayVar(&o.Params, "param", nil, "With --template: a parameter as KEY=VALUE (repeatable)")
	flags.StringVar(&o.Timeout, "timeout", "", "Time limit per host, like 90s, 15m or 2h (default 60s, at most 24h)")
	flags.StringVar(&o.Concurrency, "concurrency", "", fmt.Sprintf("Hosts to work on at once, 1 to %d, %d when watched (default %d, or all hosts when detached)", shared.MaxDetachedConcurrency, shared.MaxConcurrency, shared.DefaultAttachedConcurrency))
	flags.StringVar(&o.IdempotencyKey, "idempotency-key", "", "Name this submit so that sending it again returns the same run")
	flags.StringVar(&o.Reason, "reason", "", "Why, in one line (at most 200 characters), for whoever approves or reads the run. Do not write passwords here")
	flags.IntVar(&o.Retry, "retry", 0, "The program is safe to run again: try each host up to N times in all, 2 to 5")
	flags.StringVar(&o.RetryBackoff, "retry-backoff", "", "With --retry: wait before the second try, doubling after, like 30s (default 5s, at most 5m)")
	flags.BoolVar(&o.Detach, "detach", false, "Return as soon as the run is accepted; it keeps going on the hosts")
	flags.StringVar(&o.WaitTimeoutText, "wait-timeout", "", "Stop watching after this long and exit 5; the run keeps going")
	flags.BoolVar(&o.NoGroups, "no-groups", false, "Show one block per host instead of grouping hosts that printed the same")
	flags.StringVar(&o.Groups, "groups", "", "Show up to N groups, or all (default 10)")
	flags.BoolVar(&o.FailOnDrift, "fail-on-drift", false, "Exit 8 when hosts that succeeded printed different output")
	flags.BoolVarP(&o.Follow, "follow", "f", false, "Watch a run that is going (with --host: stream that host's output)")
	flags.BoolVar(&o.RetryFailed, "retry-failed", false, "Start a new run of the same command on the hosts that failed")
	flags.BoolVar(&o.IncludeUnknown, "include-unknown", false, "With --retry-failed: also hosts whose outcome is unknown (the command may have run)")
	flags.BoolVar(&o.IncludeCancelled, "include-cancelled", false, "With --retry-failed: also hosts that were cancelled")
	flags.BoolVar(&o.Cancel, "cancel", false, "Ask for the run to be cancelled, then watch it end")
	flags.BoolVar(&o.NoWait, "no-wait", false, "With --cancel: return as soon as the request is sent")
	flags.BoolVar(&o.Approve, "approve", false, "Owner: let a run that waits for approval start (not the one who started it)")
	flags.BoolVar(&o.Reject, "reject", false, "Owner: cancel a run that waits for approval; nothing runs")
	flags.StringVar(&o.ExportPath, "export", "", "Save a finished run and its output as JSON to this new file, or - for the terminal")
	flags.BoolVar(&o.Force, "force", false, "With --export: replace an existing file")
	flags.StringVar(&o.Host, "host", "", "With a run ID: show the full output of this host. Without: list runs that include it")
	flags.StringVar(&o.Stream, "stream", "", "With --host: only stdout or only stderr (default both)")
	flags.BoolVar(&o.Raw, "raw", false, "With --host: write the output as it is, unfiltered (not to a terminal)")
	flags.StringVar(&o.State, "state", "", "When listing: only runs in this state, for example Running")
	flags.IntVar(&o.Limit, "limit", 20, "When listing: how many runs, newest first")

	registerRunCompletions(command, f)
	shared.RegisterGroupFlagCompletion(command, f, "group")

	return command
}

// dispatchRun decides what the person asked for and does it.
func dispatchRun(command *cobra.Command, f *cli.Factory, o *shared.RunOptions, args []string) error {
	dash := command.ArgsLenAtDash()
	pos, program := args, []string(nil)
	if dash >= 0 {
		pos, program = args[:dash], args[dash:]
	}

	mode, err := o.Mode(command, pos, program, dash)
	if err != nil {
		return err
	}
	if err := o.CheckFlags(command, mode); err != nil {
		return err
	}
	if err := o.Parse(command, mode); err != nil {
		return err
	}

	if mode == shared.ModeExecute && command.Flags().Changed("template") {
		return executeTemplate(command, f, o, pos, program)
	}
	if mode == shared.ModeExecute {
		if command.Flags().Changed("param") || command.Flags().Changed("revision") {
			return clierr.Usagef("--param and --revision need --template")
		}

		return executeRun(command, f, o, pos, program)
	}
	if mode == shared.ModeList {
		return listRuns(command, f, *o)
	}

	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return err
	}
	id, err := shared.ResolveRunID(command.Context(), client, pos[0])
	if err != nil {
		return err
	}

	switch mode {
	case shared.ModeRetry:
		return retryFailed(command, f, client, id, *o)
	case shared.ModeCancel:
		return cancelRun(command, f, client, id, *o)
	case shared.ModeExport:
		return exportRun(command, f, client, id, *o)
	case shared.ModeDecide:
		return decideRun(command, f, client, id, *o)
	case shared.ModeHost:
		return showHostOutput(command, f, client, id, *o)
	case shared.ModeFollow:
		return shared.Finish(command, f, client, id, o.FollowUp(f, nil))
	default:
		return showRun(command, f, client, id, *o)
	}
}

// executeRun is `run --on TARGET -- PROGRAM`: resolve the hosts, show them,
// confirm, submit, then wait.
//
//nolint:gocognit // predates the limit; split when next reworked
func executeRun(command *cobra.Command, f *cli.Factory, o *shared.RunOptions, pos, program []string) error {
	ctx := command.Context()
	flags := command.Flags()

	var capability *api.TaskSpec
	if o.Do != "" || flags.Changed("do") {
		if len(program) > 0 {
			return clierr.Newf(clierr.ExitUsage, "give inputs as KEY=VALUE after the capability name, for example: --do service.status service=nginx.service",
				"--do takes no program after --")
		}
		name := strings.TrimSpace(o.Do)
		if name == "" || strings.ContainsAny(name, " \t") || sanitize.Line(name) != name {
			return clierr.Newf(clierr.ExitUsage, "known capabilities: "+strings.Join(shared.KnownCapabilities, ", "), "--do needs a capability name")
		}
		if flags.Changed("concurrency") {
			return clierr.Usagef("--concurrency applies to programs, not capabilities")
		}
		input, err := o.CapabilityInput(pos)
		if err != nil {
			return err
		}
		capability = &api.TaskSpec{Name: name, Input: input}
	} else {
		if flags.Changed("input-json") {
			return clierr.Usagef("--input-json needs --do")
		}
		if len(pos) > 0 || len(program) == 0 {
			return clierr.Newf(clierr.ExitUsage, "for example: machinarchy run --on tier=web -- uptime", "put the program after --")
		}
	}
	if flags.Changed("wait-timeout") && flags.Changed("detach") {
		return clierr.Usagef("--wait-timeout needs a run that is watched; --detach returns at once")
	}

	seconds := shared.DefaultRunTimeout
	if o.TimeoutSet {
		seconds = o.TimeoutSeconds
	}
	if seconds > shared.MaxAttachedTimeout && flags.Changed("wait-timeout") {
		return clierr.Usagef("a run over %s runs detached and is not watched, so --wait-timeout does not apply", shared.HumanSeconds(shared.MaxAttachedTimeout))
	}

	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return err
	}
	renv, err := shared.NewRunEnv(ctx, f, client)
	if err != nil {
		return err
	}
	// An empty --on next to --group (an unset variable) would silently widen
	// the run to the whole groups.
	if flags.Changed("on") && strings.TrimSpace(o.On) == "" {
		return clierr.Usagef("--on needs a target")
	}
	plan, err := target.Parse(o.On, o.Except, renv.Scope.Env, o.HostGroups...)
	if err != nil {
		return err
	}

	var names []string
	envTotal := 0
	if plan.NeedsHosts() || renv.Scope.Env != "" {
		hosts, err := shared.ListAllHosts(ctx, client, api.HostQuery{EnvironmentID: renv.EnvID})
		if err != nil {
			return fmt.Errorf("list hosts: %w", err)
		}
		envTotal = len(hosts)
		for _, host := range hosts {
			names = append(names, host.Metadata.Name)
		}
	}
	rule, err := plan.Rule(names)
	if err != nil {
		return err
	}
	set, err := shared.PreviewRule(ctx, client, rule)
	if err != nil {
		return err
	}

	request := &shared.RunRequest{Rule: rule, Title: "Run on", EnvName: renv.Scope.Env, EnvTotal: envTotal, IdempotencyKey: o.IdempotencyKey, Reason: o.Reason}
	if capability != nil {
		capability.TimeoutSeconds = seconds
		request.Do = capability
	} else {
		detached := o.Detach || seconds > shared.MaxAttachedTimeout
		request.Run = &api.RunSpec{Argv: program, TimeoutSeconds: seconds, Detach: detached,
			Concurrency: o.ConcurrencyFor(detached, len(set.Hosts), 0)}
		if o.Retry > 0 {
			request.Run.Retry = &api.RetrySpec{MaxAttempts: o.Retry, BackoffSeconds: o.RetryBackoffSeconds}
		}
	}

	return shared.RunPrepared(command, f, client, renv, request, set, *o)
}
