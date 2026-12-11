package commands

import (
	"context"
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

// The `schedules` commands manage scheduled runs (ADR-073). What runs and
// where are given with the flags of `run`.

// Bounds of --starting-deadline, in seconds.
const (
	minStartingDeadline = 60
	maxStartingDeadline = 24 * 60 * 60
)

// scheduleFlags are the definition flags of create and update.
type scheduleFlags struct {
	run                      runOptions
	cron, timeZone, deadline string
	description              string
	maxTargets               int
	pin, noRetry             bool
}

func (o *scheduleFlags) register(command *cobra.Command, f *cli.Factory) {
	flags := command.Flags()
	flags.StringVar(&o.cron, "cron", "", "When: minute hour day month weekday, for example '0 3 * * *' (at most every 5 minutes)")
	flags.StringVar(&o.timeZone, "time-zone", "", "IANA time zone of --cron, like Europe/Berlin (default UTC)")
	flags.StringVar(&o.deadline, "starting-deadline", "", "How late a run may still start, 1m to 24h (default 5m)")
	flags.StringVar(&o.description, "description", "", "What the schedule is for")
	flags.StringVar(&o.run.on, "on", "", "Where to run: host names, a pattern like web-*, tags like tier=web, or all")
	flags.StringVar(&o.run.except, "except", "", "Leave these hosts out (names or patterns)")
	flags.StringArrayVar(&o.run.hostGroups, "group", nil, "Where to run: the hosts of this group (repeatable)")
	flags.IntVar(&o.maxTargets, "max-targets", 0, "With tags, groups or all: refuse a run that would reach more hosts than this, 1 to 200")
	flags.BoolVar(&o.pin, "pin", false, "Keep the hosts shown now instead of working them out every time (host names are always kept)")
	flags.StringVar(&o.run.do, "do", "", "Run this agent capability instead of a program; inputs follow as KEY=VALUE")
	flags.StringVar(&o.run.inputJSON, "input-json", "", "With --do: the input as a JSON object, for values that are not text")
	flags.StringVar(&o.run.timeout, "timeout", "", "Time limit per host, like 90s, 15m or 2h (default 60s, at most 24h)")
	flags.StringVar(&o.run.concurrency, "concurrency", "", fmt.Sprintf("Hosts to work on at once, 1 to %d (default %d, or %d when detached)", maxConcurrency, defaultAttachedConcurrency, maxConcurrency))
	flags.BoolVar(&o.run.detach, "detach", false, "Let the program run on the hosts without a held connection")
	flags.IntVar(&o.run.retry, "retry", 0, "The program is safe to run again: try each host up to N times in all, 2 to 5")
	flags.StringVar(&o.run.retryBackoff, "retry-backoff", "", "With --retry: wait before the second try, doubling after, like 30s (default 5s, at most 5m)")
	registerGroupFlagCompletion(command, f, "group")
}

func probeSchedules(ctx context.Context, client api.ScheduleClient) error {
	_, err := client.ListSchedules(ctx, "")

	return scheduleError("reach schedules", err)
}

// scheduleError names the two refusals a person can act on; anything else is
// passed on.
func scheduleError(action string, err error) error {
	var apiErr *api.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &apiErr) && apiErr.Status == 404 && action == "reach schedules":
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no scheduled runs (it may predate them)")
	case errors.As(err, &apiErr) && apiErr.Status == 409 && apiErr.Field("code") == "targets_changed":
		return clierr.Newf(clierr.ExitConflict, "run the command again to see the new set of hosts",
			"the set of hosts changed while you were deciding. Nothing was saved")
	}

	return fmt.Errorf("%s: %w", action, err)
}

func scheduleClient(command *cobra.Command, f *cli.Factory) (api.Client, api.ScheduleClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, nil, err
	}
	schedules, ok := client.(api.ScheduleClient)
	if !ok {
		return nil, nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with schedules")
	}

	return client, schedules, nil
}

// findSchedule reads one schedule by name or ID.
func findSchedule(ctx context.Context, client api.ScheduleClient, ref string) (*api.Schedule, error) {
	// Schedule names have the syntax of group names (ADR-073 section 1).
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a schedule name or ID", sanitize.Line(ref))
	}
	schedule, err := client.GetSchedule(ctx, ref)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy schedules",
			"no schedule %q (a server older than scheduled runs answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read schedule: %w", err)
	}

	return schedule, nil
}

func allSchedules(ctx context.Context, client api.ScheduleClient) ([]api.Schedule, error) {
	schedules, err := collect(func(cursor string) (api.Page[api.Schedule], error) {
		return client.ListSchedules(ctx, cursor)
	})
	if err != nil {
		return nil, scheduleError("reach schedules", err)
	}
	slices.SortFunc(schedules, func(a, b api.Schedule) int { return strings.Compare(a.Name, b.Name) })

	return schedules, nil
}

// NewSchedulesCommand manages runs that start on a timetable.
func NewSchedulesCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "schedules",
		Short: "List and manage runs that start on a timetable",
		Long: "A schedule starts a run on a timetable, with nobody watching. Each time, the server checks again that its\n" +
			"owner may still run it, what the execution rules allow and whether it needs approval. The owner is whoever\n" +
			"last created, changed or enabled it; with an API token, the schedule stops when the token does.",
		Example: "  machinarchy schedules\n  machinarchy schedules create backup --cron '0 3 * * *' --on tier=db --max-targets 3 -- /opt/backup/run.sh\n" +
			"  machinarchy schedules show backup",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return listSchedules(command, f)
		},
	}
	command.AddCommand(newScheduleShowCommand(f), newScheduleCreateCommand(f), newScheduleUpdateCommand(f),
		newScheduleEnableCommand(f), newScheduleDisableCommand(f), newScheduleDeleteCommand(f))
	completeChildren(command, completeScheduleNames(f), "show", "update", "enable", "disable", "delete")

	return command
}

func completeScheduleNames(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if schedules, ok := client.(api.ScheduleClient); ok {
			if all, err := allSchedules(ctx, schedules); err == nil {
				for _, schedule := range all {
					names = append(names, schedule.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func scheduleTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

func scheduleState(s api.Schedule) string {
	switch {
	case s.Enabled:
		return "enabled"
	case s.Status.SuspendedReason != "":
		return "suspended: " + sanitize.Line(s.Status.SuspendedReason)
	}

	return "disabled"
}

func nextFiring(s api.Schedule) string {
	if s.Status.NextFireAt == nil {
		return "-"
	}

	return scheduleTime(*s.Status.NextFireAt)
}

// firingText is what came of the last scheduled time.
func firingText(s api.Schedule) string {
	last := s.Status.LastFiring
	if last == nil {
		return "-"
	}
	text := sanitize.Line(last.Outcome)
	if last.Reason != "" {
		text += ": " + sanitize.Line(last.Reason)
	}
	if last.OperationID != "" {
		text += " " + shortRunID(last.OperationID)
	}

	return text
}

// scheduleCommandText is what a schedule runs. The server hides arguments from
// people who may not run commands.
func scheduleCommandText(spec api.ScheduleSpec) string {
	if run := spec.Program(); run != nil && len(run.Argv) > 0 {
		return commandText(run.Argv)
	}
	if capability := spec.Capability(); capability != nil {
		text := "--do " + sanitize.Line(capability.Name)
		if len(capability.Input) > 0 {
			text += " " + sanitize.Line(string(capability.Input))
		}

		return text
	}

	return "(hidden: your role cannot run commands)"
}

// ruleText says where a rule reaches.
func ruleText(rule api.TargetRule) string {
	var parts []string
	if rule.All {
		parts = append(parts, "all hosts")
	}
	if len(rule.Groups) > 0 {
		parts = append(parts, "groups "+sanitize.Line(strings.Join(rule.Groups, ", ")))
	}
	if rule.Selector != "" {
		parts = append(parts, "tags "+sanitize.Line(rule.Selector))
	}
	if len(rule.Include) > 0 {
		parts = append(parts, "hosts "+summarize(rule.Include, 10))
	}
	if len(rule.Exclude) > 0 {
		parts = append(parts, "except "+summarize(rule.Exclude, 10))
	}

	return strings.Join(parts, "; ")
}

func listSchedules(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	_, client, err := scheduleClient(command, f)
	if err != nil {
		return err
	}
	schedules, err := allSchedules(command.Context(), client)
	if err != nil {
		return err
	}
	if printer.Format() == output.FormatTable && f.Config().Quiet() {
		names := make([]string, len(schedules))
		for i, schedule := range schedules {
			names[i] = sanitize.Line(schedule.Name)
		}

		return printer.IDs(names)
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(schedules)
	}
	if len(schedules) == 0 {
		writeLine(command.OutOrStdout(), "No schedules yet. Create one with: machinarchy schedules create NAME --cron '0 3 * * *' --on HOST -- PROGRAM")

		return nil
	}
	rows := make([][]string, len(schedules))
	for i, s := range schedules {
		rows[i] = []string{sanitize.Line(s.Name), sanitize.Line(s.Spec.Timetable.Cron), valueOrDash(sanitize.Line(s.Spec.Timetable.TimeZone)),
			scheduleState(s), nextFiring(s), firingText(s)}
	}

	return printer.Table([]string{"NAME", "CRON", "ZONE", "STATE", "NEXT", "LAST"}, rows)
}

func newScheduleShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a schedule, its next run and what came of the last one",
		Example: "  machinarchy schedules show backup\n  machinarchy schedules show backup -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, schedules, err := scheduleClient(command, f)
			if err != nil {
				return err
			}
			s, err := findSchedule(command.Context(), schedules, args[0])
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(s)
			}

			return showSchedule(command, client, *s)
		},
	}
}

func showSchedule(command *cobra.Command, client api.Client, s api.Schedule) error {
	spec := s.Spec
	where := ""
	if spec.Targets != nil {
		where = fmt.Sprintf("%s (worked out every time, at most %d)", ruleText(*spec.Targets), spec.MaxTargets)
	} else {
		hosts, err := listAllHosts(command.Context(), client, api.HostQuery{})
		if err != nil {
			return fmt.Errorf("list hosts: %w", err)
		}
		names := make([]string, len(spec.HostIDs))
		for i, id := range spec.HostIDs {
			names[i] = id
			if at := slices.IndexFunc(hosts, func(h api.Host) bool { return h.Metadata.ID == id }); at >= 0 {
				names[i] = hosts[at].Metadata.Name
			}
		}
		where = fmt.Sprintf("these %s: %s", plural(len(names), "host"), summarize(names, 10))
	}

	runsAs := fmt.Sprintf("user %d", s.RunsAs.UserID)
	if s.RunsAs.APITokenID != 0 {
		runsAs += fmt.Sprintf(" with API token %d (stops when it does)", s.RunsAs.APITokenID)
	}
	deadline := ""
	if spec.Timetable.StartingDeadlineSeconds > 0 {
		deadline = ", may start up to " + humanSeconds(spec.Timetable.StartingDeadlineSeconds) + " late"
	}

	out := command.OutOrStdout()
	row := func(label, value string) { writeLine(out, fmt.Sprintf("%-13s%s", label, value)) }
	row("Name", sanitize.Line(s.Name))
	row("ID", sanitize.Line(s.ID))
	row("Description", valueOrDash(sanitize.Line(spec.Description)))
	row("State", scheduleState(s))
	row("Timetable", fmt.Sprintf("%s (%s)%s", sanitize.Line(spec.Timetable.Cron), sanitize.Line(spec.Timetable.TimeZone), deadline))
	row("Next run", nextFiring(s))
	last := firingText(s)
	if s.Status.LastFiring != nil {
		last = scheduleTime(s.Status.LastFiring.ScheduledFor) + "  " + last
	}
	row("Last", last)
	row("Command", scheduleCommandText(spec))
	if run := spec.Program(); run != nil {
		limits := fmt.Sprintf("%s per host, %d at a time", humanSeconds(run.TimeoutSeconds), run.Concurrency)
		if run.Detach {
			limits += ", detached"
		}
		if run.Retry != nil {
			limits += fmt.Sprintf(", up to %d tries", run.Retry.MaxAttempts)
		}
		row("Limits", limits)
	} else if capability := spec.Capability(); capability != nil {
		row("Limits", humanSeconds(capability.TimeoutSeconds)+" per host")
	}
	row("Hosts", where)
	row("Confirmed", valueOrDash(sanitize.Line(strings.Join(spec.ConfirmEnvironment, ", "))))
	row("Runs as", runsAs)
	row("Revision", fmt.Sprint(s.Revision))

	return nil
}

// printSchedule prints one schedule: the document with -o, else message.
func printSchedule(command *cobra.Command, f *cli.Factory, s *api.Schedule, message string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(s)
	}
	writeLine(command.OutOrStdout(), message)

	return nil
}

// printSaved reports a schedule that will fire.
func printSaved(command *cobra.Command, f *cli.Factory, s *api.Schedule, verb string) error {
	next := "It is " + scheduleState(*s) + "."
	if s.Status.NextFireAt != nil {
		next = "Next run: " + scheduleTime(*s.Status.NextFireAt) + "."
	}
	if s.Enabled && s.RunsAs.APITokenID != 0 {
		writeLine(f.Streams.ErrOut, "Note: it runs with your API token and is suspended when that token expires or is revoked.")
	}

	return printSchedule(command, f, s, fmt.Sprintf("%s schedule %s. %s", verb, sanitize.Line(s.Name), next))
}

// splitScheduleArgs separates NAME, KEY=VALUE words and the program after --.
func splitScheduleArgs(command *cobra.Command, args []string) (name string, pairs, program []string, err error) {
	pos := args
	if dash := command.ArgsLenAtDash(); dash >= 0 {
		pos, program = args[:dash], args[dash:]
	}
	if len(pos) == 0 {
		return "", nil, nil, clierr.Usagef("name the schedule before --")
	}

	return pos[0], pos[1:], program, nil
}

// apply writes the flags the person set over spec, which is empty for a new
// schedule. Targets are applied by the caller, which has to preview them.
func (o *scheduleFlags) apply(command *cobra.Command, spec *api.ScheduleSpec, pairs, program []string) error {
	flags := command.Flags()
	if err := o.run.parse(command, modeExecute); err != nil {
		return err
	}
	switch {
	case flags.Changed("cron") && strings.TrimSpace(o.cron) == "":
		return clierr.Usagef("--cron needs a value")
	case flags.Changed("time-zone") && strings.TrimSpace(o.timeZone) == "":
		return clierr.Usagef("--time-zone needs a value")
	}
	if flags.Changed("cron") {
		spec.Timetable.Cron = o.cron
	}
	if flags.Changed("time-zone") {
		spec.Timetable.TimeZone = o.timeZone
	}
	if flags.Changed("starting-deadline") {
		seconds, err := parseSeconds("--starting-deadline", o.deadline, minStartingDeadline, maxStartingDeadline)
		if err != nil {
			return err
		}
		spec.Timetable.StartingDeadlineSeconds = seconds
	}
	if flags.Changed("description") {
		spec.Description = o.description
	}
	if flags.Changed("max-targets") && (o.maxTargets < 1 || o.maxTargets > maxRunTargets) {
		return clierr.Usagef("--max-targets must be 1 to %d", maxRunTargets)
	}

	return o.applyWork(command, spec, pairs, program)
}

// applyWork sets what runs. A new program or capability replaces the old one,
// and with it the statement that it is safe to run again.
//
//nolint:gocognit // predates the limit; split when next reworked
func (o *scheduleFlags) applyWork(command *cobra.Command, spec *api.ScheduleSpec, pairs, program []string) error {
	flags := command.Flags()
	switch {
	case flags.Changed("do"):
		if len(program) > 0 {
			return clierr.Usagef("--do takes no program after --")
		}
		name := strings.TrimSpace(o.run.do)
		if name == "" || strings.ContainsAny(name, " \t") || sanitize.Line(name) != name {
			return clierr.Newf(clierr.ExitUsage, "known capabilities: "+strings.Join(knownCapabilities, ", "), "--do needs a capability name")
		}
		input, err := o.run.capabilityInput(pairs)
		if err != nil {
			return err
		}
		timeout := defaultRunTimeout
		if capability := spec.Capability(); capability != nil {
			timeout = capability.TimeoutSeconds
		}
		spec.Work = api.Work{Task: api.TaskSpec{Name: name, Input: input, TimeoutSeconds: timeout}}
	case len(pairs) > 0 || flags.Changed("input-json"):
		return clierr.Newf(clierr.ExitUsage, "put the program after --, and give capability inputs with --do", "capability inputs need --do")
	case len(program) > 0:
		run := api.RunSpec{TimeoutSeconds: defaultRunTimeout}
		if previous := spec.Program(); previous != nil {
			run = *previous
		}
		run.Argv, run.Retry = program, nil
		spec.Work = api.ProgramWork(run)
	}

	if spec.Capability() != nil {
		for _, flag := range []string{"concurrency", "detach", "retry", "retry-backoff", "no-retry"} {
			if flags.Changed(flag) {
				return clierr.Usagef("--%s applies to programs, not capabilities", flag)
			}
		}
		if o.run.timeoutSet {
			spec.Task.TimeoutSeconds = o.run.timeoutSeconds
		}

		return nil
	}
	previous := spec.Program()
	if previous == nil {
		return clierr.Newf(clierr.ExitUsage, "for example: machinarchy schedules create NAME --cron '0 3 * * *' --on web-01 -- uptime", "put the program after --")
	}

	run := *previous
	if o.run.timeoutSet {
		run.TimeoutSeconds = o.run.timeoutSeconds
	}
	if flags.Changed("detach") {
		run.Detach = o.run.detach
	}
	run.Detach = run.Detach || run.TimeoutSeconds > maxAttachedTimeout
	if flags.Changed("concurrency") || run.Concurrency == 0 {
		// Not capped by the hosts of today: a rule may reach more later.
		run.Concurrency = o.run.concurrencyFor(run.Detach, maxConcurrency, 0)
	}
	switch {
	case flags.Changed("retry") && o.noRetry:
		return clierr.Usagef("--retry and --no-retry cannot be used together")
	case o.noRetry:
		run.Retry = nil
	case flags.Changed("retry"):
		run.Retry = &api.RetrySpec{MaxAttempts: o.run.retry, BackoffSeconds: o.run.retryBackoffSeconds}
	}
	if run.Retry != nil && run.Detach {
		return clierr.Usagef("retry does not apply to detached runs; use --no-retry")
	}
	spec.Work = api.ProgramWork(run)

	return nil
}

// retarget reads --on, --group and --except in the active env into spec: tags,
// groups and all stay a rule with a bound; host names, and anything with
// --pin, become the hosts shown now. It returns the rule to preview.
func (o *scheduleFlags) retarget(ctx context.Context, command *cobra.Command, client api.Client, renv runEnv, spec *api.ScheduleSpec) (api.TargetRule, int, error) {
	flags := command.Flags()
	var none api.TargetRule
	// An empty --on next to --group (an unset variable) would silently widen
	// the schedule to the whole groups.
	if flags.Changed("on") && strings.TrimSpace(o.run.on) == "" {
		return none, 0, clierr.Usagef("--on needs a target")
	}
	rule, envTotal, err := targetRule(ctx, client, renv, o.run.on, o.run.except, o.run.hostGroups)
	if err != nil {
		return none, 0, err
	}
	if o.pin || (len(rule.Groups) == 0 && rule.Selector == "" && !rule.All) {
		spec.Targets, spec.MaxTargets, spec.HostIDs = nil, 0, nil // filled from the preview
	} else {
		spec.Targets, spec.HostIDs = &rule, nil
	}

	return rule, envTotal, nil
}

// targetRule reads --on, --group and --except in the active env into a rule. It
// also returns how many hosts the env has.
func targetRule(ctx context.Context, client api.Client, renv runEnv, on, except string, groups []string) (api.TargetRule, int, error) {
	var none api.TargetRule
	plan, err := target.Parse(on, except, renv.scope.env, groups...)
	if err != nil {
		return none, 0, err
	}
	var names []string
	envTotal := 0
	if plan.NeedsHosts() || renv.scope.env != "" {
		hosts, err := listAllHosts(ctx, client, api.HostQuery{EnvironmentID: renv.envID})
		if err != nil {
			return none, 0, fmt.Errorf("list hosts: %w", err)
		}
		envTotal = len(hosts)
		for _, host := range hosts {
			names = append(names, host.Metadata.Name)
		}
	}
	rule, err := plan.Rule(names)
	if err != nil {
		return none, 0, err
	}

	return rule, envTotal, nil
}

// hostsByID returns the named hosts of a schedule that keeps its hosts.
func hostsByID(ctx context.Context, client api.Client, ids []string) (*api.TargetSet, error) {
	hosts, err := listAllHosts(ctx, client, api.HostQuery{})
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	set := &api.TargetSet{}
	for _, id := range ids {
		at := slices.IndexFunc(hosts, func(h api.Host) bool { return h.Metadata.ID == id })
		if at < 0 {
			return nil, clierr.Newf(clierr.ExitNotFound, "give it new hosts: machinarchy schedules update NAME --on ...",
				"a host of this schedule no longer exists")
		}
		set.Hosts = append(set.Hosts, hosts[at])
	}

	return set, nil
}

// previewSchedule shows what a schedule would run and where, as `run` does,
// and returns what must be typed to confirm.
func previewSchedule(f *cli.Factory, renv runEnv, spec api.ScheduleSpec, rule api.TargetRule, envTotal int, set *api.TargetSet) (*runRequest, []string) {
	r := &runRequest{rule: rule, title: "Schedule on", run: spec.Program(), do: spec.Capability(), envName: renv.scope.env, envTotal: envTotal}
	protected := protectedEnvsOf(f, renv.index, set.Hosts)
	showPreview(f, renv.scope, r, set, renv.index, protected)
	zone := spec.Timetable.TimeZone
	if zone == "" {
		zone = "UTC"
	}
	writeLine(f.Streams.ErrOut, fmt.Sprintf("  When      %s (%s)", sanitize.Line(spec.Timetable.Cron), sanitize.Line(zone)))
	if spec.Targets != nil {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("  Targets   %s: worked out every time, at most %d hosts", ruleText(*spec.Targets), spec.MaxTargets))
	} else {
		writeLine(f.Streams.ErrOut, "  Targets   these hosts, every time")
	}
	if spec.Retry != nil {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("  Retry     up to %d tries per host: the program must be safe to run again", spec.Retry.MaxAttempts))
	}
	for _, env := range protected {
		writeLine(f.Streams.ErrOut, fmt.Sprintf("Your confirmation of env %q is stored and used every time it runs.", sanitize.Line(env)))
	}

	return r, protected
}

// saveSchedule previews the targets, asks for the go-ahead and calls save with
// the definition to send and the hash that binds a rule to the preview.
func (o *scheduleFlags) saveSchedule(command *cobra.Command, f *cli.Factory, client api.Client, spec api.ScheduleSpec, retargeted bool,
	prompt string, save func(api.ScheduleSpec, string) error) error {
	ctx := command.Context()
	renv, err := newRunEnv(ctx, f, client)
	if err != nil {
		return err
	}
	var rule api.TargetRule
	envTotal := 0
	if retargeted {
		if rule, envTotal, err = o.retarget(ctx, command, client, renv, &spec); err != nil {
			return err
		}
	} else {
		// A stored definition is not narrowed by the env of this command.
		renv.scope.env, renv.envID = "", 0
		if spec.Targets != nil {
			rule = *spec.Targets
			if o.pin {
				spec.Targets, spec.MaxTargets = nil, 0
			}
		}
	}

	pinned := spec.Targets == nil
	switch {
	case pinned && command.Flags().Changed("max-targets"):
		return clierr.Usagef("--max-targets applies to tags, groups and all, not to hosts that are kept as they are")
	case !pinned && command.Flags().Changed("max-targets"):
		spec.MaxTargets = o.maxTargets
	}
	if !pinned && spec.MaxTargets == 0 {
		return clierr.Usagef("tags, groups and all need --max-targets: the most hosts one run may reach")
	}

	var set *api.TargetSet
	if !retargeted && len(spec.HostIDs) > 0 {
		set, err = hostsByID(ctx, client, spec.HostIDs)
	} else {
		set, err = previewRule(ctx, client, rule)
	}
	if err != nil {
		return err
	}
	hash := ""
	if pinned {
		spec.HostIDs = make([]string, len(set.Hosts))
		for i, host := range set.Hosts {
			spec.HostIDs[i] = host.Metadata.ID
		}
		slices.Sort(spec.HostIDs)
	} else {
		if len(set.Hosts) > spec.MaxTargets {
			return clierr.Usagef("this reaches %d hosts now, more than --max-targets %d", len(set.Hosts), spec.MaxTargets)
		}
		hash = set.TargetsHash
	}

	request, protected := previewSchedule(f, renv, spec, rule, envTotal, set)
	if f.DryRun() {
		writeLine(f.Streams.ErrOut, "Dry run: nothing was saved.")

		return nil
	}
	if err := confirmRun(f, request, set, protected, prompt); err != nil {
		return err
	}

	return save(spec, hash)
}

func newScheduleCreateCommand(f *cli.Factory) *cobra.Command {
	var o scheduleFlags
	command := &cobra.Command{
		Use:   "create NAME --cron EXPR (--on TARGET | --group NAME) [--max-targets N] (-- PROGRAM [ARG...] | --do CAPABILITY)",
		Short: "Create a schedule",
		Long: "Takes the program and hosts as run does, shows them and asks before saving. Tags, groups and all are worked\n" +
			"out every time the schedule runs, so --max-targets bounds them; the active env stays part of them. Host names\n" +
			"and name patterns are matched once, now. Anyone who can change tags or groups changes what a rule reaches.\n" +
			"--cron takes numbers, '*', lists, ranges and /step; weekday 0 is Sunday.",
		Example: "  machinarchy schedules create backup --cron '0 3 * * *' --on db-01 -- /opt/backup/run.sh\n" +
			"  machinarchy schedules create check --cron '*/15 * * * *' --on tier=web --max-targets 10 -- systemctl is-active nginx\n" +
			"  machinarchy schedules create facts --cron '0 6 * * 1' --time-zone Europe/Berlin --group web --max-targets 20 --do system.facts",
		Args:        cobra.ArbitraryArgs,
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			name, pairs, program, err := splitScheduleArgs(command, args)
			if err != nil {
				return err
			}
			flags := command.Flags()
			switch {
			case !flags.Changed("cron"):
				return clierr.Usagef("say when with --cron, for example --cron '0 3 * * *'")
			case !flags.Changed("on") && !flags.Changed("group"):
				return clierr.Usagef("say where to run it with --on or --group")
			case !target.GroupRef(name):
				return clierr.Usagef("%q cannot be a schedule name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(name))
			}
			var spec api.ScheduleSpec
			if err := o.apply(command, &spec, pairs, program); err != nil {
				return err
			}
			client, schedules, err := scheduleClient(command, f)
			if err != nil {
				return err
			}
			if err := probeSchedules(command.Context(), schedules); err != nil {
				return err
			}

			return o.saveSchedule(command, f, client, spec, true, "Create it? It runs unattended.", func(spec api.ScheduleSpec, hash string) error {
				s, err := schedules.CreateSchedule(command.Context(), name, spec, hash)
				if err != nil {
					return scheduleError("create schedule", err)
				}

				return printSaved(command, f, s, "Created")
			})
		},
	}
	o.register(command, f)

	return command
}

// scheduleChangeFlags are the flags that change a definition.
var scheduleChangeFlags = []string{"cron", "time-zone", "starting-deadline", "description", "on", "group", "except", "max-targets",
	"pin", "do", "input-json", "timeout", "concurrency", "detach", "retry", "retry-backoff", "no-retry"}

func newScheduleUpdateCommand(f *cli.Factory) *cobra.Command {
	var o scheduleFlags
	command := &cobra.Command{
		Use:   "update NAME [flags] [-- PROGRAM [ARG...]]",
		Short: "Change a schedule; what you do not name stays as it is",
		Long: "Changes a schedule and makes you the one it runs as. --on and --group replace all of its hosts, in the\n" +
			"active env. A new program or capability drops --retry unless you give it again. The name cannot change, and a\n" +
			"disabled schedule stays disabled.",
		Example: "  machinarchy schedules update backup --cron '30 2 * * *'\n" +
			"  machinarchy schedules update check --max-targets 20\n" +
			"  machinarchy schedules update backup -- /opt/backup/run.sh --full",
		Args:        cobra.ArbitraryArgs,
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			name, pairs, program, err := splitScheduleArgs(command, args)
			if err != nil {
				return err
			}
			flags := command.Flags()
			retargeted := flags.Changed("on") || flags.Changed("group")
			switch {
			case flags.Changed("except") && !retargeted:
				return clierr.Usagef("--except needs --on or --group")
			case len(program) == 0 && !slices.ContainsFunc(scheduleChangeFlags, flags.Changed):
				return clierr.Usagef("say what to change, for example --cron or --on, or give a new program after --")
			}
			client, schedules, err := scheduleClient(command, f)
			if err != nil {
				return err
			}
			current, err := findSchedule(command.Context(), schedules, name)
			if err != nil {
				return err
			}
			spec := current.Spec
			if err := o.apply(command, &spec, pairs, program); err != nil {
				return err
			}

			return o.saveSchedule(command, f, client, spec, retargeted, "Save it? It then runs as you.", func(spec api.ScheduleSpec, hash string) error {
				s, err := schedules.UpdateSchedule(command.Context(), current.ID, current.Revision, spec, hash)
				if err != nil {
					return scheduleError("update schedule", err)
				}

				return printSaved(command, f, s, "Updated")
			})
		},
	}
	o.register(command, f)
	command.Flags().BoolVar(&o.noRetry, "no-retry", false, "Stop retrying failed hosts")

	return command
}

func newScheduleEnableCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "enable NAME",
		Short: "Enable a schedule; it then runs as you",
		Long: "Shows what the schedule would run today, asks, and enables it as you. It also lifts a suspension. Protected\n" +
			"envs are confirmed again. Runs missed while it was off are not made up for.",
		Example:     "  machinarchy schedules enable backup\n  machinarchy schedules enable backup --yes",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			client, schedules, err := scheduleClient(command, f)
			if err != nil {
				return err
			}
			current, err := findSchedule(command.Context(), schedules, args[0])
			if err != nil {
				return err
			}
			var o scheduleFlags

			return o.saveSchedule(command, f, client, current.Spec, false, "Enable it? It then runs as you.", func(api.ScheduleSpec, string) error {
				s, err := schedules.EnableSchedule(command.Context(), current.ID, current.Revision)
				if err != nil {
					return scheduleError("enable schedule", err)
				}

				return printSaved(command, f, s, "Enabled")
			})
		},
	}
}

func newScheduleDisableCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "disable NAME",
		Short:   "Stop a schedule from starting runs",
		Example: "  machinarchy schedules disable backup",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, schedules, err := scheduleClient(command, f)
			if err != nil {
				return err
			}
			current, err := findSchedule(command.Context(), schedules, args[0])
			if err != nil {
				return err
			}
			s, err := schedules.DisableSchedule(command.Context(), current.ID, current.Revision)
			if err != nil {
				return scheduleError("disable schedule", err)
			}

			return printSchedule(command, f, s, "Disabled schedule "+sanitize.Line(s.Name)+". A run already started keeps going.")
		},
	}
}

func newScheduleDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete a schedule (past runs stay)",
		Example: "  machinarchy schedules delete backup\n  machinarchy schedules delete backup --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, schedules, err := scheduleClient(command, f)
			if err != nil {
				return err
			}
			current, err := findSchedule(command.Context(), schedules, args[0])
			if err != nil {
				return err
			}
			if err := f.RequireConfirmation("Delete schedule " + sanitize.Line(current.Name) + "? Past runs stay."); err != nil {
				return err
			}
			if err := schedules.DeleteSchedule(command.Context(), current.ID, current.Revision); err != nil {
				return scheduleError("delete schedule", err)
			}

			return printSchedule(command, f, current, "Deleted schedule "+sanitize.Line(current.Name)+".")
		},
	}
}
