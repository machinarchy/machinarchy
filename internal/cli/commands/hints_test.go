package commands_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands"
)

var quotedCommand = regexp.MustCompile(`'(machinarchy [^']+)'`)

// Every command that an API error hint tells the user to type must exist.
func TestAPIErrorHintsNameCommandsThatExist(t *testing.T) {
	isolate(t)
	root := cli.NewRootCommand(cli.Options{Groups: commands.DefaultGroups()})

	errs := []*api.Error{
		{Status: http.StatusUnauthorized},
		{Status: http.StatusForbidden},
		{Status: http.StatusForbidden, Fields: map[string]string{"code": "execution_not_allowed"}},
		{Status: http.StatusNotFound},
		{Status: http.StatusConflict},
		{Status: http.StatusConflict, Fields: map[string]string{"code": "already_exists"}},
		{Status: http.StatusConflict, Fields: map[string]string{"code": "protected_environment_confirmation_required"}},
		{Status: http.StatusPreconditionFailed},
		{Status: http.StatusTooManyRequests},
		{Status: http.StatusInternalServerError},
		{Status: http.StatusMovedPermanently},
	}

	for _, apiErr := range errs {
		hint := apiErr.ErrorHint()
		var lines []string
		for _, m := range quotedCommand.FindAllStringSubmatch(hint, -1) {
			lines = append(lines, m[1])
		}
		if strings.HasPrefix(hint, "machinarchy ") {
			lines = append(lines, strings.SplitN(hint, "\n", 2)[0])
		}
		for _, line := range lines {
			var words []string
			for _, word := range strings.Fields(line)[1:] {
				if strings.HasPrefix(word, "-") {
					break
				}
				words = append(words, word)
			}
			found, rest, err := root.Find(words)
			if err != nil || found == root {
				t.Errorf("hint %q: %q is not a command (%v)", hint, line, err)
				continue
			}
			if found.HasSubCommands() && len(rest) > 0 {
				t.Errorf("hint %q: %q: %q is not a subcommand of %q", hint, line, rest[0], found.CommandPath())
			}
		}
	}
}
