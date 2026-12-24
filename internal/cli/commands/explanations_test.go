package commands_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands"
)

// The server names CLI commands in its explanations. Each must exist here, with
// flags and arguments this CLI takes.
func TestExplanationsNameRealCommands(t *testing.T) {
	source, err := os.ReadFile("../../domain/resource/explanation_catalogue.go")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`"(machinarchy [^"]+)"`).FindAllStringSubmatch(string(source), -1)
	if len(found) < 8 {
		t.Fatalf("only %d commands found; the search is broken", len(found))
	}
	names := regexp.MustCompile(`\{(host|run)\}`)
	for _, m := range found {
		root := cli.NewRootCommand(cli.Options{Groups: commands.DefaultGroups()})
		line := names.ReplaceAllStringFunc(m[1], func(name string) string {
			return map[string]string{"{host}": "web-01", "{run}": "r-1a2b3c4d"}[name]
		})
		target, rest, err := root.Find(splitExample(line)[1:])
		if err != nil || target == root {
			t.Errorf("%q is not a command: %v", line, err)
			continue
		}
		if err := target.ParseFlags(rest); err != nil {
			t.Errorf("%q: %v", line, err)
			continue
		}
		if target.Args != nil {
			if err := target.Args(target, target.Flags().Args()); err != nil {
				t.Errorf("%q: %v", line, err)
			}
		}
		if target.HasSubCommands() && target.Flags().NArg() > 0 {
			t.Errorf("%q: %q is not a subcommand", line, target.Flags().Arg(0))
		}
	}
}
