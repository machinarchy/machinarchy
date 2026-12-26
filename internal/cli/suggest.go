package cli

import (
	"errors"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/shell"
)

var unknownCommand = regexp.MustCompile(`^unknown command "([^"]*)" for "([^"]*)"`)

// suggestCommand turns Cobra's "unknown command" failure into an error that
// names the closest command and the whole corrected command line, at any
// depth (docs/reference/cli-spec/03-ux.md section 10). Under a command that lists,
// "list" means the command itself and any other word is a name to show. Any
// other error, and an unknown word that fits none of these, is returned
// unchanged.
func suggestCommand(root *cobra.Command, args []string, err error) error {
	if err == nil {
		return nil
	}
	match := unknownCommand.FindStringSubmatch(err.Error())
	if match == nil {
		return err
	}
	word, path := match[1], match[2]

	parent := root
	for _, name := range strings.Fields(path)[1:] {
		next, _, findErr := parent.Find([]string{name})
		if findErr != nil || next == nil || next == parent {
			return err
		}
		parent = next
	}

	// Cobra only defaults the distance on the command it searches itself.
	parent.SuggestionsMinimumDistance = 2
	candidates := parent.SuggestionsFor(word)
	var instead []string
	why := ""
	// A group that is not itself a command only prints its help.
	lists := parent != root && parent.Annotations[AnnotationSkipConfig] != "true"
	switch {
	case lists && (word == "list" || word == "ls"):
		why = `"` + path + `" is the list.`
	case len(candidates) > 0:
		instead, why = candidates[:1], `"`+candidates[0]+`" is the closest command.`
	case lists && hasCommand(parent, "show"):
		instead, why = []string{"show", word}, `"`+path+`" lists; "show" takes a name.`
	default:
		return err
	}

	corrected := []string{root.Name()}
	replaced := false
	for _, arg := range args {
		if replaced || arg != word {
			corrected = append(corrected, shellQuote(arg))

			continue
		}
		replaced = true
		for _, arg := range instead {
			corrected = append(corrected, shellQuote(arg))
		}
	}
	if !replaced {
		return err
	}

	return &clierr.Error{Code: clierr.ExitUsage, Err: errors.New(match[0]), Why: why, Hint: strings.Join(corrected, " ")}
}

func hasCommand(parent *cobra.Command, name string) bool {
	for _, child := range parent.Commands() {
		if child.Name() == name {
			return true
		}
	}

	return false
}

// shellQuote quotes an argument only when it holds characters a shell would
// treat specially, so the corrected command can be pasted as it is.
func shellQuote(arg string) string {
	if shell.PowerShell {
		return shell.QuotePowerShell(arg)
	}
	if arg != "" && !strings.ContainsAny(arg, " \t\n'\"\\$`&|;<>()*?[]{}!#~") {
		return arg
	}

	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}
