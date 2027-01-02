package runs

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// listDetailWorkers is how many runs' commands are looked up at once.
const listDetailWorkers = 8

// listRuns prints `machinarchy run`: the recent runs, newest first.
func listRuns(command *cobra.Command, f *cli.Factory, o shared.RunOptions) error {
	if o.Limit < 1 || o.Limit > 500 {
		return clierr.Usagef("--limit must be 1 to 500")
	}
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return err
	}

	query := api.OperationQuery{State: o.State, Limit: o.Limit}
	if o.Host != "" {
		if query.HostID, err = hostIDByName(command.Context(), client, o.Host); err != nil {
			return err
		}
	}
	page, err := client.ListOperations(command.Context(), query)
	if err != nil {
		return fmt.Errorf("list runs: %w", err)
	}

	switch {
	case printer.Format() != output.FormatTable:
		return printer.Document(page.Items)
	case f.Config().Quiet():
		ids := make([]string, len(page.Items))
		for i, item := range page.Items {
			ids[i] = item.ID
		}

		return printer.IDs(ids)
	case len(page.Items) == 0:
		shared.WriteLine(command.OutOrStdout(), "No runs yet.")
		shared.WriteLine(f.Streams.ErrOut, "Next:  machinarchy run --on tier=web -- uptime")

		return nil
	}

	what := runCommands(command.Context(), client, page.Items)
	now, style := f.Now(), f.StyleFor(command.OutOrStdout())
	rows := make([][]string, len(page.Items))
	for i, item := range page.Items {
		rows[i] = []string{shared.ShortRunID(item.ID), what[i], shared.RunAsker(item),
			shared.Ago(now, item.CreatedAt), shared.RunTook(now, item), shared.RunResultText(item, style)}
	}

	return printer.Table([]string{"RUN", "WHAT", "WHO", "WHEN", "TOOK", "RESULT"}, rows)
}

// hostIDByName finds a host's ID by its name (case-insensitive) or ID.
func hostIDByName(ctx context.Context, client api.Client, name string) (string, error) {
	hosts, err := shared.ListAllHosts(ctx, client, api.HostQuery{})
	if err != nil {
		return "", fmt.Errorf("list hosts: %w", err)
	}
	for _, host := range hosts {
		if host.Metadata.ID == name || strings.EqualFold(host.Metadata.Name, name) {
			return host.Metadata.ID, nil
		}
	}

	return "", clierr.Newf(clierr.ExitNotFound, "machinarchy hosts", "no host called %q", sanitize.Line(name))
}

// runCommands says what each listed run ran. The list says it; a run without
// an answer (a server from before the title) is read on its own, a few at a
// time, and one that cannot be read shows "(hidden)".
func runCommands(ctx context.Context, client api.Client, items []api.OperationSummary) []string {
	what := make([]string, len(items))
	var wg sync.WaitGroup
	slots := make(chan struct{}, listDetailWorkers)
	for i, item := range items {
		if what[i] = shared.RunTitle(item); what[i] != "" {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			what[i] = shared.HiddenCommand
			if op, err := client.GetOperation(ctx, item.ID); err == nil && op != nil {
				if text := specText(op.Spec); text != "" {
					what[i] = text
				}
			}
		}()
	}
	wg.Wait()

	return what
}

// showRun prints one run: the grouped result of its hosts.
func showRun(command *cobra.Command, f *cli.Factory, client api.Client, id string, o shared.RunOptions) error {
	op, err := client.GetOperation(command.Context(), id)
	if err != nil {
		return fmt.Errorf("get run: %w", err)
	}
	if err := shared.CheckOperation(op, "GET /api/v1/managed/operations/"+id); err != nil {
		return err
	}
	people := shared.NewPeople(command.Context(), f, client)
	result := o.Result()
	// --quiet drops the lines beside the result, not fields of the document.
	result.Describe = func(doc *group.Document) { describeDecision(doc, people, op) }
	if !f.Config().Quiet() {
		writeReason(f, op)
		writeDecision(f, people, op)
	}
	// Printed after the result, also when the run did not succeed.
	defer shared.WriteRunAddress(command.Context(), f, client, op.ID)
	if op.Requested && shared.TerminalOperationStates[op.Status.State] && printedNothing(op) && !f.Config().Quiet() {
		defer shared.WriteLine(f.Streams.ErrOut, "\nWhoever asked for this run sees whether it worked, not what it printed.")
	}
	if err := shared.PrintAndExit(command, f, client, op, result); err != nil {
		return err
	}
	if op.Status.State == "PendingApproval" && !f.Config().Quiet() {
		shared.WriteLine(f.Streams.ErrOut, "\n"+shared.PendingApprovalText(op))
		if why := shared.WhyItWaits(op.Spec.ApprovalReasons); why != "" {
			shared.WriteLine(f.Streams.ErrOut, why)
		}
		if note := shared.SoleOwnerNote(command.Context(), client); note != "" {
			shared.WriteLine(f.Streams.ErrOut, note)
		}
	} else if !shared.TerminalOperationStates[op.Status.State] && !f.Config().Quiet() {
		shared.WriteLine(f.Streams.ErrOut, "\nThis run is still going. Watch it:  machinarchy run "+shared.ShortRunID(op.ID)+" --follow")
	}

	return nil
}

// printedNothing says that no output of any host came with the run: there was
// none, or the caller may not see it.
func printedNothing(op *api.Operation) bool {
	for _, target := range op.Status.Targets {
		if target.Result != nil && target.Result.Stdout+target.Result.Stderr != "" {
			return false
		}
	}

	return true
}

// writeDecision prints what ran, who asked and who decided, as far as the
// server showed it to this caller.
func writeDecision(f *cli.Factory, people *shared.People, op *api.Operation) {
	line := func(text string) { shared.WriteLine(f.Streams.ErrOut, text) }
	if run := op.Spec.Program(); run != nil && len(run.Argv) > 0 {
		words := make([]string, len(run.Argv))
		for i, arg := range run.Argv {
			words[i] = shared.ShellQuote(sanitize.Line(arg))
		}
		line("Command: " + strings.Join(words, " "))
	}
	if op.CreatedBy != nil {
		line("Asked by: " + people.Actor(api.PlanActor{UserID: op.CreatedBy.UserID, APITokenID: op.CreatedBy.APITokenID}))
	}
	approval := op.Status.Approval
	if approval == nil || approval.Decision == "" {
		return
	}
	text := "Approval: " + sanitize.Line(approval.Decision)
	if approval.DecidedByUserID != 0 {
		decision := sanitize.Line(approval.Decision)
		text = strings.ToUpper(decision[:1]) + decision[1:] + " by: " + people.Name(approval.DecidedByUserID)
	}
	if approval.DecidedAt != nil {
		text += ", " + shared.LocalTime(*approval.DecidedAt)
	}
	line(text)
	if approval.Note != "" {
		line("Note: " + sanitize.Line(approval.Note))
	}
}

// describeDecision puts the same into the document of -o json and yaml.
func describeDecision(doc *group.Document, people *shared.People, op *api.Operation) {
	if run := op.Spec.Program(); run != nil {
		doc.Command = run.Argv
	}
	if by := op.CreatedBy; by != nil {
		doc.CreatedBy = &group.DocumentActor{UserID: by.UserID, APITokenID: by.APITokenID}
		doc.CreatedByName = people.Known(by.UserID)
	}
	if a := op.Status.Approval; a != nil {
		doc.Approval = &group.DocumentApproval{Decision: a.Decision, DecidedByUserID: a.DecidedByUserID,
			DecidedByName: people.Known(a.DecidedByUserID), DecidedAt: a.DecidedAt, ExpiresAt: a.ExpiresAt, Note: a.Note}
	}
}

// selectTarget finds the host of a run by its name or ID.
func selectTarget(op *api.Operation, host string) (api.OperationTarget, error) {
	labels := shared.HostLabels(op.Status.Targets)
	for i, target := range op.Status.Targets {
		clean := sanitize.Line(target.Spec.DisplayName) // a name is typed without its control bytes
		if target.Spec.HostID == host || strings.EqualFold(target.Spec.DisplayName, host) || strings.EqualFold(clean, host) || strings.EqualFold(labels[i], host) {
			return target, nil
		}
	}

	return api.OperationTarget{}, clierr.Newf(clierr.ExitNotFound, "machinarchy run "+shared.ShortRunID(op.ID),
		"%q is not a host of run %s", sanitize.Line(host), shared.ShortRunID(op.ID))
}

// hostStream is one stream of one host being printed.
type hostStream struct {
	name  string
	out   io.Writer
	from  int64
	clean sanitize.Stream
	done  bool
	wrote bool
	tail  byte
}

// showHostOutput prints the whole output of one host, ungrouped: stdout on
// stdout and stderr on stderr, or one stream with --stream. With follow it
// keeps asking for more while the command runs. Output is sanitised unless
// --raw is given and stdout is not a terminal.
//
//nolint:gocognit // predates the limit; split when next reworked
func showHostOutput(command *cobra.Command, f *cli.Factory, client api.Client, id string, o shared.RunOptions) error {
	out := command.OutOrStdout()
	if o.Stream != "" && o.Stream != "stdout" && o.Stream != "stderr" {
		return clierr.Usagef("--stream must be stdout or stderr")
	}
	if o.Raw && ui.IsTerminal(out) {
		return clierr.Newf(clierr.ExitUsage, "pipe it to a file or a program, or leave --raw out",
			"--raw writes the host's bytes as they are, which a terminal would act on; stdout is a terminal")
	}

	op, err := client.GetOperation(command.Context(), id)
	if err != nil {
		return fmt.Errorf("get run: %w", err)
	}
	if err := shared.CheckOperation(op, "GET /api/v1/managed/operations/"+id); err != nil {
		return err
	}
	target, err := selectTarget(op, o.Host)
	if err != nil {
		return err
	}

	streams := []*hostStream{{name: "stdout", out: out}, {name: "stderr", out: command.ErrOrStderr()}}
	if o.Stream != "" {
		streams = []*hostStream{{name: o.Stream, out: out}}
	}

	failures := 0
	for {
		live := false
		for _, s := range streams {
			if s.done {
				continue
			}
			chunk, err := client.TargetOutput(command.Context(), op.ID, target.Spec.HostID, s.name, s.from)
			if err != nil {
				if command.Context().Err() != nil {
					return shared.ReportWatchEnd(f, op.ID, 0, &shared.WatchEnd{Kind: shared.ErrStoppedWatching})
				}
				if !shared.TransientPollError(err) || !o.Follow || failures >= shared.MaxPollFailures {
					return fmt.Errorf("read output: %w", err)
				}
				failures++
				live = true

				continue
			}
			failures = 0
			if err := s.write(chunk.Text, o.Raw); err != nil {
				return err
			}
			more := chunk.Next > s.from && chunk.Next < chunk.Bytes
			s.from = chunk.Next
			if !more && (!o.Follow || !chunk.Live) {
				s.done = true
				if err := s.flush(o.Raw); err != nil {
					return err
				}

				continue
			}
			live = live || more || chunk.Live
		}
		if !live {
			break
		}
		select {
		case <-command.Context().Done():
			return shared.ReportWatchEnd(f, op.ID, 0, &shared.WatchEnd{Kind: shared.ErrStoppedWatching})
		case <-time.After(shared.PollInterval << min(failures, 3)):
		}
	}

	shared.WriteLine(f.Streams.ErrOut, hostStatusLine(target))
	if target.Result != nil {
		explanation := (*group.Explanation)(target.Result.Explanation)
		for _, line := range explanation.Text() {
			shared.WriteLine(f.Streams.ErrOut, "  "+line)
		}
		// Not the command that was just run.
		if command := explanation.CommandLine(); command != "" && !strings.Contains(command, " --host ") {
			shared.WriteLine(f.Streams.ErrOut, "    "+command)
		}
	}

	return nil
}

func (s *hostStream) write(text string, raw bool) error {
	if text == "" {
		return nil
	}
	if !raw {
		text = s.clean.Clean(text)
	}
	if text == "" {
		return nil
	}
	s.wrote, s.tail = true, text[len(text)-1]
	_, err := io.WriteString(s.out, text)

	return err
}

// flush ends a stream: what the sanitiser held back, and a final newline.
func (s *hostStream) flush(raw bool) error {
	if !raw {
		if rest := s.clean.Flush(); rest != "" {
			s.wrote, s.tail = true, rest[len(rest)-1]
			if _, err := io.WriteString(s.out, rest); err != nil {
				return err
			}
		}
	}
	if s.wrote && s.tail != '\n' {
		_, err := io.WriteString(s.out, "\n")

		return err
	}

	return nil
}

// hostStatusLine is the last line of a host's output: how it ended.
func hostStatusLine(target api.OperationTarget) string {
	text := sanitize.Line(target.State)
	if target.Result != nil && target.Result.ExitCode != nil {
		text += fmt.Sprintf(", exit %d", *target.Result.ExitCode)
	}
	if target.Result != nil && target.Result.ErrorClass != "" {
		text += " (" + sanitize.Line(target.Result.ErrorClass) + ")"
	}
	if target.Attempts > 1 {
		text += fmt.Sprintf(", %d attempts", target.Attempts)
	}

	return sanitize.Line(target.Spec.DisplayName) + ": " + text
}
