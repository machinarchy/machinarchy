package shared

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// runRequest is one run about to be sent: what to run, where, and how the
// preview describes it. Retrying a run builds the same thing from the old run.
type RunRequest struct {
	Rule api.TargetRule
	Run  *api.RunSpec
	Do   *api.TaskSpec
	// Template is submitted in place of Run, which then only describes it.
	Template *api.TemplateRun

	// title starts the preview line: "Run on" or "Run again on".
	Title string
	// note follows the command in the preview, for example "(same as r-xxxx)".
	Note string
	// skipped are lines of "Skipped" notes of a retry.
	Skipped []string

	// envName is the env the run is scoped to, "" for none; envTotal is how
	// many hosts it has, 0 when not known.
	EnvName  string
	EnvTotal int

	// RetryOf is the run being run again, "" for a new run.
	RetryOf string

	// idempotencyKey is --idempotency-key, "" for none.
	IdempotencyKey string
	// Reason is --reason, "" for none.
	Reason string
}

// scope is the server and env of a command, as the context line says them.
type scope struct {
	target profile.Target
	Env    string
}

func (s scope) Line() string {
	server := s.target.ServerName
	if server == "" {
		server = s.target.Server
	}
	env := s.Env
	if env == "" {
		env = AllEnvironments
	}

	return "[" + sanitize.Line(server) + " · " + sanitize.Line(env) + "]"
}

// ContextLine is the server and env that start the first line of a command
// that changes something.
func ContextLine(f *cli.Factory, env string) string {
	server, err := f.ResolveTarget()
	if err != nil {
		return "[" + sanitize.Line(env) + "]"
	}

	return scope{target: server, Env: env}.Line()
}

// envIndex is what the CLI knows about the server's envs.
type EnvIndex struct {
	ByID map[int]string
	// serverProtected holds the names the server reports as protected.
	serverProtected map[string]bool
}

func loadEnvIndex(ctx context.Context, client api.Client) (EnvIndex, error) {
	environments, err := client.ListEnvironments(ctx)
	if err != nil {
		return EnvIndex{}, fmt.Errorf("list envs: %w", err)
	}
	index := EnvIndex{ByID: make(map[int]string, len(environments)), serverProtected: map[string]bool{}}
	for _, environment := range environments {
		index.ByID[environment.ID] = environment.Name
		if environment.ServerProtected() {
			index.serverProtected[environment.Name] = true
		}
	}

	return index, nil
}

// guarded reports whether the env needs its name confirmed: the server holds
// it as protected or this computer guards it.
func (e EnvIndex) Guarded(f *cli.Factory, name string) bool {
	return e.serverProtected[name] || f.Config().LocalProtected(name)
}

// nameOf is the env name of an env ID, "" for none.
func (e EnvIndex) nameOf(id int) string { return e.ByID[id] }

// DefaultEnvName is the env every workspace has and runs use when none is chosen.
const DefaultEnvName = "default"

// activeEnv resolves --env (or the saved default) to the env's name; with
// nothing chosen it is "default", which stored rules keep and a run looks at
// again in ResolveRunTargets; "any" or a server without one gives "" (no
// scope).
func activeEnv(ctx context.Context, f *cli.Factory, client api.Client, index EnvIndex) (name string, id int, err error) {
	text := strings.TrimSpace(f.Config().Environment())
	if strings.EqualFold(text, target.AnyEnv) {
		return "", 0, nil
	}
	if text == "" {
		// Nothing chosen: work in the server's "default" env (like the
		// Kubernetes default namespace) rather than silently in no env (F9).
		// A server without one (older) keeps the unscoped behavior.
		for id, envName := range index.ByID {
			if strings.EqualFold(envName, DefaultEnvName) {
				return envName, id, nil
			}
		}

		return "", 0, nil
	}
	id, err = ResolveEnvironment(ctx, client, text)
	if err != nil {
		return "", 0, err
	}

	return index.nameOf(id), id, nil
}

// protectedEnvsOf lists, in order, the envs of the hosts that this computer
// guards (held by the server, or locally on an older server).
func ProtectedEnvsOf(f *cli.Factory, index EnvIndex, hosts []api.Host) []string {
	var protected []string
	for _, host := range hosts {
		name := index.nameOf(host.Metadata.EnvironmentID)
		if name != "" && index.Guarded(f, name) && !slices.Contains(protected, name) {
			protected = append(protected, name)
		}
	}
	slices.Sort(protected)

	return protected
}

// previewRule asks the controller which hosts a rule selects and refuses what
// cannot run: unknown names, no hosts, and more than the controller allows.
func PreviewRule(ctx context.Context, client api.Client, rule api.TargetRule) (*api.TargetSet, error) {
	set, err := PreviewKnown(ctx, client, rule)
	if err != nil {
		return nil, err
	}
	if len(set.Hosts) == 0 {
		return nil, noHostsMatch(ctx, client, rule)
	}

	return set, CheckTargetCount(len(set.Hosts))
}

// PreviewKnown is PreviewRule for any number of hosts, also none.
func PreviewKnown(ctx context.Context, client api.Client, rule api.TargetRule) (*api.TargetSet, error) {
	set, err := client.PreviewTargets(ctx, rule)
	if err != nil {
		return nil, fmt.Errorf("preview the hosts: %w", err)
	}
	// A server without group support drops rule.Groups and would select more
	// than asked (ADR-071 section 3): require the echo, and a hash so that the
	// submit is bound even if another, older replica handles it.
	if len(rule.Groups) > 0 && (!slices.Equal(set.Groups, rule.Groups) || set.TargetsHash == "") {
		return nil, clierr.Newf(clierr.ExitFailure, "upgrade every server replica before using groups",
			"the server did not apply --group (it may predate host groups). Nothing ran")
	}
	if unknown := append(append([]string(nil), set.UnknownIncludes...), set.UnknownExcludes...); len(unknown) > 0 {
		for i, name := range unknown {
			unknown[i] = sanitize.Line(name)
		}

		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy hosts", "no such host: %s", Summarize(unknown, 10))
	}

	return set, nil
}

// checkTargetCount refuses a run on no hosts or on more than the controller
// accepts, before anything is shown or asked.
func CheckTargetCount(count int) error {
	switch {
	case count == 0:
		return clierr.Newf(clierr.ExitNotFound, "check the tags and names with: machinarchy hosts", "no hosts match")
	case count > MaxRunTargets:
		return clierr.Newf(clierr.ExitUsage, "narrow it, for example: machinarchy run --on tier=web -- uptime",
			"this would run on %d hosts; one run can target at most %d", count, MaxRunTargets)
	}

	return nil
}

// naturalNames lists host names sanitised, in natural order.
func naturalNames(hosts []api.Host) []string {
	names := make([]string, len(hosts))
	for i, host := range hosts {
		names[i] = sanitize.Line(host.Metadata.Name)
	}

	return group.SortNatural(names)
}

// showPreview prints the blast-radius preview on stderr (spec section 5).
func ShowPreview(f *cli.Factory, s scope, r *RunRequest, set *api.TargetSet, index EnvIndex, protected []string) {
	out := f.Streams.ErrOut
	names := naturalNames(set.Hosts)
	width := f.Width(out)

	head := fmt.Sprintf("%s  %s %s: ", s.Line(), r.Title, Plural(len(names), "host"))
	_, _ = fmt.Fprintf(out, "%s%s\n", head, group.CompressHosts(names, max(width-len([]rune(head)), 24)))

	if len(r.Rule.Groups) > 0 {
		_, _ = fmt.Fprintf(out, "  Groups    %s\n", sanitize.Line(strings.Join(r.Rule.Groups, ", ")))
	}

	switch {
	case r.Run != nil:
		line := CommandText(r.Run.Argv)
		if r.Note != "" {
			line += "    " + r.Note
		}
		_, _ = fmt.Fprintf(out, "  Command   %s\n", line)
	case r.Do != nil:
		line := "--do " + sanitize.Line(r.Do.Name)
		if len(r.Do.Input) > 0 {
			line += " " + sanitize.Line(string(r.Do.Input))
		}
		if r.Note != "" {
			line += "    " + r.Note
		}
		_, _ = fmt.Fprintf(out, "  Command   %s\n", line)
	}
	if r.Reason != "" {
		_, _ = fmt.Fprintf(out, "  Reason    %s\n", sanitize.Line(r.Reason))
	}
	for i, line := range r.Skipped {
		label := "          "
		if i == 0 {
			label = "  Skipped   "
		}
		_, _ = fmt.Fprintf(out, "%s%s\n", label, line)
	}
	for _, line := range strings.SplitAfter(LeftOutText(set.LeftOut), "\n") {
		if line != "" {
			_, _ = fmt.Fprint(out, "  "+line)
		}
	}
	hosts := hostsLine(r, set, index, protected)
	_, _ = fmt.Fprintf(out, "  Hosts     %s\n", hosts)
	if strings.Contains(hosts, "no env ") {
		_, _ = fmt.Fprintln(out, "            no env: hosts that are not in any environment")
	}
	if limits := limitsLine(r); limits != "" {
		_, _ = fmt.Fprintf(out, "  Limits    %s\n", limits)
	}
	if caution := CautionForRun(r.Run, r.Do); caution != nil {
		_, _ = fmt.Fprintf(out, "  Careful   %s\n            %s\n", caution.On(names), caution.Then)
	}
}

// hostsLine says how many hosts of what the run reaches.
func hostsLine(r *RunRequest, set *api.TargetSet, index EnvIndex, protected []string) string {
	if r.Rule.All && r.EnvName == "" && len(set.LeftOut) == 0 {
		return fmt.Sprintf("All %d hosts on this server", len(set.Hosts))
	}

	counts := map[string]int{}
	for _, host := range set.Hosts {
		counts[index.nameOf(host.Metadata.EnvironmentID)]++
	}
	envs := make([]string, 0, len(counts))
	for name := range counts {
		envs = append(envs, name)
	}
	slices.Sort(envs)

	tag := func(name string) string {
		if slices.Contains(protected, name) {
			return " (protected)"
		}

		return ""
	}
	if len(envs) == 1 && envs[0] != "" {
		name := sanitize.Line(envs[0])
		if r.EnvName != "" && r.EnvTotal >= counts[envs[0]] {
			return fmt.Sprintf("%d of %d in %q%s", counts[envs[0]], r.EnvTotal, name, tag(envs[0]))
		}

		return fmt.Sprintf("%d in %q%s", counts[envs[0]], name, tag(envs[0]))
	}

	parts := make([]string, 0, len(envs))
	for _, name := range envs {
		label := sanitize.Line(name)
		if name == "" {
			label = "no env"
		}
		parts = append(parts, fmt.Sprintf("%s %d%s", label, counts[name], tag(name)))
	}

	return strings.Join(parts, ", ")
}

// limitsLine says how long and how wide the run goes.
func limitsLine(r *RunRequest) string {
	switch {
	case r.Run != nil && r.Run.Detach:
		return fmt.Sprintf("%s per host, %d at a time, runs on the hosts without this terminal", HumanSeconds(r.Run.TimeoutSeconds), r.Run.Concurrency)
	case r.Run != nil:
		return fmt.Sprintf("%s per host, %d at a time", HumanSeconds(r.Run.TimeoutSeconds), r.Run.Concurrency)
	case r.Do != nil:
		return HumanSeconds(r.Do.TimeoutSeconds) + " per host"
	}

	return ""
}

// confirmRun asks for the go-ahead: T1 (y/N, --yes) normally, the env's name
// typed (or --confirm-env) in a protected env, and the number of hosts typed
// for --on all outside any env. --yes alone never answers a typed question on
// a terminal and never stands in for --confirm-env without one.
func ConfirmRun(f *cli.Factory, r *RunRequest, set *api.TargetSet, protected []string, prompt string) error {
	return confirmRun(f, r, set, protected, prompt, false)
}

// confirmRun is ConfirmRun. With mustAsk the prompt asks about something that a
// typed name or number does not answer, so it follows them.
func confirmRun(f *cli.Factory, r *RunRequest, set *api.TargetSet, protected []string, prompt string, mustAsk bool) error {
	typed := false
	for _, env := range protected {
		byFlag := slices.Contains(f.ConfirmEnvs(), env)
		if err := ConfirmProtectedEnv(f, env, true); err != nil {
			return err
		}
		typed = typed || !byFlag
	}
	if len(protected) > 0 && typed && f.Prompter().Interactive {
		if mustAsk {
			return f.RequireConfirmation(prompt)
		}

		return nil
	}

	if r.Rule.All && r.EnvName == "" && !f.Yes() && f.Prompter().Interactive {
		count := strconv.Itoa(len(set.Hosts))
		reach := "every host on this server"
		if len(set.LeftOut) > 0 {
			reach = Plural(len(set.Hosts), "host") + " on this server"
		}
		answer, err := f.Prompter().Line(fmt.Sprintf("This runs on %s. Type %q to run it", reach, count), "")
		if err != nil || strings.TrimSpace(answer) != count {
			return clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
		}
		if !mustAsk {
			return nil
		}
	}

	return f.RequireConfirmation(prompt)
}

// submitRun sends the run. A reply that says no is an error with a next step;
// a failure with no reply at all, or an interrupt while sending, is the one
// case where it is not known whether the run exists: it says so, never
// resubmits and shows how to check.
func submitRun(command *cobra.Command, f *cli.Factory, client api.Client, r *RunRequest, set *api.TargetSet) (*api.Operation, error) {
	input := api.OperationInput{Targets: r.Rule, ExpectTargetsHash: set.TargetsHash, Work: api.WorkOf(r.Run, r.Do), RetryOf: r.RetryOf, IdempotencyKey: r.IdempotencyKey, Reason: r.Reason,
		SkipUnsupported: len(set.LeftOut) > 0}
	if r.Template != nil {
		input.Template = r.Template
		input.Work = api.Work{Concurrency: r.Run.Concurrency, Retry: r.Run.Retry}
	}
	if input.IdempotencyKey == "" {
		input.IdempotencyKey = NewIdempotencyKey()
	}
	op, err := client.SubmitOperation(command.Context(), input)
	// A server that predates retryOf cannot read the request and has created
	// nothing, so sending it again without the link is safe.
	if input.RetryOf != "" && unreadableRequest(err) {
		input.RetryOf = ""
		op, err = client.SubmitOperation(command.Context(), input)
		if err == nil {
			WriteLine(f.Streams.ErrOut, "Warning: the server does not record retries. The run was created without a link to the old run.")
		}
	}
	if err == nil {
		if err := CheckOperation(op, "POST /api/v1/managed/operations"); err != nil {
			return op, err
		}
		if r.IdempotencyKey != "" && op.IdempotencyKey != r.IdempotencyKey {
			WriteLine(f.Streams.ErrOut, "Warning: the server ignored --idempotency-key. The run was created; sending it again would run it again.")
		}

		if r.Reason != "" && op.Spec.Reason == "" {
			WriteLine(f.Streams.ErrOut, "Warning: the server ignored --reason. The run was created without it.")
		}

		if r.Run != nil && r.Run.Retry != nil && op.Spec.Retry == nil {
			WriteLine(f.Streams.ErrOut, "Warning: the server ignored --retry. The run was created and runs once.")
		}

		return op, nil
	}

	if unanswered := ReportUnanswered(f, err, "run.submit", msg.Vars{"key": input.IdempotencyKey}); unanswered != nil {
		return nil, unanswered
	}

	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Status == 409 && apiErr.Field("code") == "targets_changed":
			return nil, clierr.Newf(clierr.ExitConflict, "run the command again to see the new set of hosts",
				"the set of hosts changed while you were deciding. Nothing ran")
		case KeyReused(err):
			return nil, clierr.Newf(clierr.ExitConflict, "use a new --idempotency-key for a different run",
				"this --idempotency-key was already used for a different run. Nothing ran")
		case r.Run != nil && apiErr.Status >= 400 && apiErr.Status < 500 && mentionsAgent(apiErr.Message):
			return nil, &clierr.Error{Code: apiErr.ExitCode(), Err: fmt.Errorf("the server refused the program: %s", apiErr.Message),
				Why:  "these hosts are reached through an agent, which runs capabilities, not programs",
				Hint: "machinarchy run --on ... --do runtime.info"}
		}
	}

	return nil, fmt.Errorf("send the run: %w", err)
}

// unreadableRequest reports the server's answer to a body it could not decode,
// which carries no reason; refusals of a decoded request say why.
func unreadableRequest(err error) bool {
	var apiErr *api.Error

	return errors.As(err, &apiErr) && apiErr.Status == 400 && apiErr.Message == "invalid request"
}

// serverFailedMidway reports a 5xx that may have come after the run was
// stored: the server broke after it began, so the run might exist.
func serverFailedMidway(err error) bool {
	var apiErr *api.Error

	return errors.As(err, &apiErr) && (apiErr.Status == 500 || apiErr.Status == 502 || apiErr.Status == 504)
}

func mentionsAgent(message string) bool {
	message = strings.ToLower(message)

	return strings.Contains(message, "agent") || strings.Contains(message, "capabilit")
}

// FollowUp is what happens after a run is accepted.
type FollowUp struct {
	watch    WatchOptions
	waitText time.Duration
	result   ResultOptions
	// returnAfter ends the command once the run is accepted (--detach, or a
	// run too long to watch); long says it was the latter.
	returnAfter, long bool
}

// launch submits a run that was previewed and confirmed, then waits for it
// (the default) and prints the grouped result, or returns after the submit
// when the run is detached.
func launch(command *cobra.Command, f *cli.Factory, client api.Client, r *RunRequest, set *api.TargetSet, fu FollowUp) error {
	op, err := submitRun(command, f, client, r, set)
	if err != nil {
		return err
	}
	id := op.ID
	quiet := f.Config().Quiet()
	if op.Status.State == "PendingApproval" {
		return ReportPendingApproval(command, f, client, op, quiet)
	}

	if quiet {
		// Only the ID goes to stdout, so a script can keep it.
		WriteLine(command.OutOrStdout(), id)
	} else {
		_, _ = fmt.Fprint(f.Streams.ErrOut, ui.Render(msg.Get("run.started").With(msg.Vars{"id": ShortRunID(id)}), f.Style()))
		WriteRunAddress(command.Context(), f, client, id)
	}

	if fu.returnAfter {
		if quiet {
			return nil
		}
		hosts := Plural(len(op.Status.Targets), "host")
		if len(op.Status.Targets) == 0 {
			hosts = Plural(len(set.Hosts), "host")
		}
		message := "run.detached"
		if fu.long {
			message = "run.detached_long"
		}
		if printer, perr := f.Printer(command.OutOrStdout(), output.FormatTable); perr == nil && printer.Format() != output.FormatTable {
			return printer.Document(op)
		}

		return PrintMessage(command, f, msg.Get(message).With(msg.Vars{"id": ShortRunID(id), "hosts": hosts}))
	}

	return Finish(command, f, client, id, fu)
}

// finish watches a run to its end and prints its result.
func Finish(command *cobra.Command, f *cli.Factory, client api.Client, id string, fu FollowUp) error {
	final, err := WatchRun(command, f, client, id, fu.watch)
	if err != nil {
		return ReportWatchEnd(f, id, fu.waitText, err)
	}

	return PrintAndExit(command, f, client, final, fu.result)
}

// printAndExit prints the result of a finished run and turns its code into
// the command's exit.
func PrintAndExit(command *cobra.Command, f *cli.Factory, client api.Client, op *api.Operation, o ResultOptions) error {
	o.quiet = o.quiet || f.Config().Quiet()
	code, err := printResult(command, f, client, op, o)
	if err != nil {
		return err
	}
	if code != 0 {
		return clierr.Reported(code)
	}

	return nil
}

// runEnv is the server, the env and the envs' names a command works in.
type RunEnv struct {
	Scope scope
	Index EnvIndex
	EnvID int
}

// newRunEnv resolves the server and the active env of a run command.
func NewRunEnv(ctx context.Context, f *cli.Factory, client api.Client) (RunEnv, error) {
	server, err := f.ResolveTarget()
	if err != nil {
		return RunEnv{}, err
	}
	index, err := loadEnvIndex(ctx, client)
	if err != nil {
		return RunEnv{}, err
	}
	name, id, err := activeEnv(ctx, f, client, index)
	if err != nil {
		return RunEnv{}, err
	}

	return RunEnv{Scope: scope{target: server, Env: name}, Index: index, EnvID: id}, nil
}

// runPrepared shows the preview of a run, asks for the go-ahead and launches
// it. With --dry-run it stops after the preview.
func RunPrepared(command *cobra.Command, f *cli.Factory, client api.Client, renv RunEnv, r *RunRequest, set *api.TargetSet, o RunOptions) error {
	if r.Run != nil {
		var err error
		if set, err = previewProgram(command.Context(), client, r.Rule, set); err != nil {
			return err
		}
		if err = refuseLeftOut(f, set, o.SkipUnsupported, command.Flags().Lookup("skip-unsupported") != nil); err != nil {
			return err
		}
	}
	protected := ProtectedEnvsOf(f, renv.Index, set.Hosts)
	ShowPreview(f, renv.Scope, r, set, renv.Index, protected)
	if f.DryRun() {
		_, _ = fmt.Fprint(f.Streams.ErrOut, ui.Render(msg.Get("run.dry_run"), f.Style()))

		return nil
	}
	question, leaving := "Run it?", len(set.LeftOut) > 0 && !o.SkipUnsupported
	if leaving {
		question = fmt.Sprintf("Leave %s out and run on %s?", Plural(len(set.LeftOut), "host"), Plural(len(set.Hosts), "host"))
	}
	if err := confirmRun(f, r, set, protected, question, leaving); err != nil {
		return err
	}

	return launch(command, f, client, r, set, o.FollowUp(f, r))
}
