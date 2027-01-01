package imports

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/beside"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// firstLines is how many changed lines of one thing are shown without --diff.
const firstLines = 10

// writeList shows the list as ADR-128 §4 prints it.
func writeList(out io.Writer, list *api.ImportResult, all bool) {
	line := func(format string, args ...any) { shared.WriteLine(out, fmt.Sprintf(format, args...)) }
	name := sanitize.Line(list.Name)
	if !list.Changes {
		line("Import %s, number %d: nothing to save, everything is as the file says.", name, list.Number)
	} else {
		line("Import %s, number %d\n", name, list.Number)
		writeLines(out, list.Lines, all)
	}
	for _, note := range list.Notes {
		line("Note: %s", sanitize.Line(note))
	}
	if list.Changes {
		line("")
		for _, effect := range list.Afterwards {
			line("Afterwards, by itself: %s", effectText(effect))
		}
		line("No server is changed now.")
	}
}

// writeLines shows the things of the list; those that stay as they are only as
// a number.
func writeLines(out io.Writer, lines []api.ImportLine, all bool) {
	line := func(format string, args ...any) { shared.WriteLine(out, fmt.Sprintf(format, args...)) }
	names := lineNames(lines)
	width := 0
	for i, one := range lines {
		if one.Action != "same" {
			width = max(width, len(names[i]))
		}
	}
	same, hidden := 0, false
	for i, one := range lines {
		if one.Action == "same" {
			same++
			continue
		}
		line("%s", strings.TrimRight(fmt.Sprintf("  %-7s  %-10s  %-*s  %s", sanitize.Line(one.Action), sanitize.Line(one.Kind), width, names[i], what(one)), " "))
		shown := one.Changes
		if !all && len(shown) > firstLines {
			shown = shown[:firstLines]
		}
		for _, change := range shown {
			line("             %s", sanitize.Line(change))
		}
		if more := len(one.Changes) - len(shown); more > 0 {
			line("             … %s", shared.Plural(more, "more line"))
			hidden = true
		} else if one.ChangesCut {
			line("             … and more than can be shown here")
		}
	}
	if same > 0 {
		line("  same     %s", shared.Plural(same, "other"))
	}
	if hidden {
		line("\nAll changed lines: --diff")
	}
}

// lineNames are the names of the lines, with the environment where the hosts of
// the file are in more than one.
func lineNames(lines []api.ImportLine) []string {
	envs := map[string]bool{}
	for _, one := range lines {
		if one.Env != "" {
			envs[one.Env] = true
		}
	}
	names := make([]string, len(lines))
	for i, one := range lines {
		names[i] = sanitize.Line(one.Name)
		if one.Env != "" && len(envs) > 1 {
			names[i] = sanitize.Line(one.Env) + "/" + names[i]
		}
	}

	return names
}

func what(one api.ImportLine) string {
	if one.Action != "left" {
		return sanitize.Line(strings.Join(one.What, ", "))
	}
	if command := removeCommand(one.Kind, one.Name, one.Env); command != "" {
		return "not in the file any more, stays: " + command
	}

	return "not in the file any more, stays"
}

// removeCommand is the command that removes one thing; empty for a kind that
// this version does not know.
func removeCommand(kind, name, env string) string {
	remove := map[string]string{"env": "envs remove ", "host": "hosts remove ", "template": "templates delete ",
		"config": "configs delete ", "assignment": "assignments delete "}[kind]
	if remove == "" {
		return ""
	}
	command := "machinarchy " + remove + shared.ShellQuote(sanitize.Line(name))
	if kind == "host" && env != "" {
		command += " --env " + shared.ShellQuote(sanitize.Line(env))
	}

	return command
}

func effectText(effect api.ImportEffect) string {
	name := sanitize.Line(effect.Name)
	switch hosts := shared.Summarize(effect.Hosts, 5); {
	case name == "" && effect.Kind == "schedule":
		return "a schedule that this token may not see also runs on " + hosts
	case name == "":
		return "an assignment that this token may not see also changes " + hosts + " (mode enforce)"
	case effect.Kind == "schedule":
		return "the schedule " + name + " also runs on " + hosts
	case hosts != "":
		return "the assignment " + name + " also changes " + hosts + " (mode enforce)"
	default:
		return "the assignment " + name + " brings its change to its servers (mode enforce)"
	}
}

func todo(list *api.ImportResult, kind string) []string {
	for _, one := range list.LeftToDo {
		if one.Kind == kind {
			return one.Names
		}
	}

	return nil
}

// writeTodo says what is left to do by hand, with commands that work as they
// stand.
func writeTodo(out io.Writer, list *api.ImportResult) {
	var steps []string
	add := func(text string, commands ...string) {
		steps = append(steps, "  "+text)
		for _, command := range commands {
			steps = append(steps, "      machinarchy "+command)
		}
	}
	if hosts := todo(list, "access"); len(hosts) > 0 {
		add("Say how to reach "+shared.Summarize(hosts, 5)+": put  access: NAME  into the file and import it again. The names:", "access")
	}
	if hosts := todo(list, "trust"); len(hosts) > 0 {
		add("Approve the SSH key of "+shared.Summarize(hosts, 5)+":", "hosts trust --all-pending")
	}
	if i := slices.IndexFunc(list.LeftToDo, func(one api.ImportTodo) bool { return one.Kind == "prepare" }); i >= 0 {
		writePrepare(add, list, list.LeftToDo[i])
	}
	if names := todo(list, "plan"); len(names) > 0 {
		commands := make([]string, len(names))
		for i, name := range names {
			commands[i] = "assignments plan " + shared.ShellQuote(sanitize.Line(name))
		}
		add("Look at what would change on the servers, then apply it:", commands...)
	}
	if len(steps) > 0 {
		shared.WriteLine(out, "\nLeft to do:\n"+strings.Join(steps, "\n"))
	}
}

// refusal shows everything that is wrong with a file at once, as ADR-128 §9
// prints it: what the server found, and the named files that cannot be sent.
func refusal(f *cli.Factory, problems []beside.Problem, err error) error {
	var found *api.ImportMistakes
	var refused *api.Error
	switch {
	case errors.As(err, &found) || err == nil || len(problems) > 0:
	case errors.As(err, &refused) && (refused.Status == 404 || refused.Status == 405):
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server cannot import files (it may predate them); nothing was saved")
	case errors.As(err, &refused) && refused.Status == 413:
		return tooLarge()
	default:
		return fmt.Errorf("import: %w", err)
	}

	var mistakes []api.ImportMistake
	here := map[string]bool{}
	for _, one := range problems {
		mistakes = append(mistakes, api.ImportMistake(one))
		here[fmt.Sprint(one.File, ":", one.Line)] = true
	}
	if found != nil {
		for _, one := range found.Mistakes {
			// The server misses a file that could not be sent; the reason is known here.
			if !here[fmt.Sprint(one.File, ":", one.Line)] {
				mistakes = append(mistakes, one)
			}
		}
	}

	return shared.FileMistakes(f, mistakes)
}

// writePrepare says how the hosts of one get the lines their assignments need.
func writePrepare(add func(text string, commands ...string), list *api.ImportResult, one api.ImportTodo) {
	command := func(format, name string) string { return fmt.Sprintf(format, shared.ShellQuote(sanitize.Line(name))) }
	var commands []string
	// A server from before it kept the last lists names the hosts only.
	if len(one.Assignments) == 0 && len(one.AgentAssignments) == 0 {
		for _, line := range list.Lines {
			if line.Kind == "assignment" && line.Action != "left" && len(commands) < 3 {
				commands = append(commands, command("assignments allow-list %s", line.Name))
			}
		}
		add("Prepare "+shared.Summarize(one.Names, 5)+" for configurations. What to allow there:", commands...)

		return
	}
	hosts := slices.DeleteFunc(slices.Clone(one.Names), func(name string) bool { return slices.Contains(one.Agent, name) })
	if len(hosts) > 0 {
		for _, name := range one.Assignments {
			commands = append(commands, command("hosts prepare --for %s --access ENTRY", name))
		}
		text := "Prepare " + shared.Summarize(hosts, 5) + " for configurations. ENTRY is an access entry whose login can use sudo:"
		for i, seen := range one.Seen {
			if i < 5 && slices.Contains(hosts, seen.Host) {
				text += "\n    " + sanitize.Line(seen.Host) + " lacked lines in its list of " + shared.LocalTime(seen.At)
			}
		}
		add(text, commands...)
	}
	if len(one.Agent) > 0 {
		commands = nil
		for _, name := range one.AgentAssignments {
			format := "hosts prepare --for %s"
			if slices.Contains(one.Assignments, name) {
				format += " --access ENTRY" // it is for the hosts over SSH too
			}
			commands = append(commands, command(format, name))
		}
		verb := " have"
		if len(one.Agent) == 1 {
			verb = " has"
		}
		add(shared.Summarize(one.Agent, 5)+verb+" the agent. An owner gets a command to paste there with:", commands...)
	}
}
