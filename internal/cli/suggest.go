package cli

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/shell"
)

var unknownCommand = regexp.MustCompile(`^unknown command "([^"]*)" for "([^"]*)"`)

// importWords are what people type who know another tool, for what `import`
// does here.
var importWords = map[string]bool{"apply": true, "install": true, "upgrade": true}

func importInstead(root *cobra.Command, args []string, word string) error {
	file := "FILE"
	for _, arg := range args[slices.Index(args, word)+1:] {
		if ext := strings.ToLower(filepath.Ext(arg)); !strings.HasPrefix(arg, "-") && (ext == ".yaml" || ext == ".yml" || ext == ".json") {
			file = shellQuote(arg)
		}
	}

	return &clierr.Error{Code: clierr.ExitUsage, Err: errors.New(`there is no command "` + word + `" here`),
		Why: "One command brings a file in, the first time and every time. It shows what changes, and asks.", Hint: root.Name() + " import " + file}
}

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
	if path == root.Name() && importWords[word] {
		return importInstead(root, args, word)
	}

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
