package shared

import (
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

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
	if r.AskApproval {
		_, _ = fmt.Fprintln(out, "  Approval  you ask for it: the run waits until another owner says yes")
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
