package shared

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// programTask is the task name of a program.
const programTask = "exec.run"

// runPreviewer previews the hosts for a task.
type runPreviewer interface {
	PreviewRun(ctx context.Context, rule api.TargetRule, task string) (*api.TargetSet, error)
}

// previewProgram asks which of the previewed hosts cannot run a program. A
// server that predates the question keeps the preview as it is, and then
// refuses a run on such a host as a whole.
func previewProgram(ctx context.Context, client api.Client, rule api.TargetRule, set *api.TargetSet) (*api.TargetSet, error) {
	previewer, ok := client.(runPreviewer)
	if !ok {
		return set, nil
	}
	split, err := previewer.PreviewRun(ctx, rule, programTask)
	if unreadableRequest(err) {
		return set, nil
	}
	if err != nil {
		return nil, fmt.Errorf("preview the hosts: %w", err)
	}

	return split, nil
}

// leftOutLines names the left-out hosts, one line for each reason.
func leftOutLines(left []api.LeftOutHost) []string {
	var reasons []string
	names := map[string][]string{}
	for _, host := range left {
		reason := sanitize.Line(host.Reason)
		if !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
		names[reason] = append(names[reason], sanitize.Line(host.DisplayName))
	}
	lines := make([]string, len(reasons))
	for i, reason := range reasons {
		lines[i] = strings.Join(names[reason], ", ") + ": " + reason
	}

	return lines
}

// LeftOutText is the block that names the left-out hosts, "" for none.
func LeftOutText(left []api.LeftOutHost) string {
	var b strings.Builder
	for i, line := range leftOutLines(left) {
		label := "          "
		if i == 0 {
			label = "Left out  "
		}
		b.WriteString(label + line + "\n")
	}

	return b.String()
}

// refuseLeftOut stops a run that would leave hosts out where nobody can be
// asked: without a terminal, or with --yes, only --skip-unsupported says so.
// It also stops a run that no host would be left for. hasFlag says whether the
// command that was typed has that flag.
func refuseLeftOut(f *cli.Factory, set *api.TargetSet, skip, hasFlag bool) error {
	if len(set.LeftOut) == 0 {
		return nil
	}
	why := strings.Join(leftOutLines(set.LeftOut), "; ")
	if len(set.Hosts) == 0 {
		return clierr.Newf(clierr.ExitUsage, "run a capability on them instead: machinarchy run --on ... --do runtime.info",
			"none of these hosts can run programs (%s). Nothing ran", why)
	}
	if !skip && !f.DryRun() && (f.Yes() || !f.Prompter().Interactive) {
		hint := fmt.Sprintf("add --skip-unsupported to run on the other %s", Plural(len(set.Hosts), "host"))
		if !hasFlag {
			hint = "run it with machinarchy run and --skip-unsupported to leave them out"
		}

		return clierr.Newf(clierr.ExitUsage, hint,
			"%s cannot run programs (%s). Nothing ran", Plural(len(set.LeftOut), "host"), why)
	}

	return nil
}
