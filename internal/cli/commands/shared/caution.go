package shared

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// cautionJSON lists the commands that can cut the connection to a host, or that
// cannot be undone. The web UI reads the same file (web/src/run/caution.ts).
//
//go:embed caution.json
var cautionJSON []byte

// Caution is what to know before a command runs. It is a hint: it blocks
// nothing, and a command without one is not safe because of that.
type Caution struct {
	What string `json:"what"` // {hosts} stands for where
	Then string `json:"then"`
}

// On says what happens on these hosts; without a name, on hosts that are not
// known yet.
func (c Caution) On(names []string) string {
	where := "the hosts"
	switch {
	case len(names) == 1:
		where = names[0]
	case len(names) > 1:
		where = Plural(len(names), "host")
	}

	return strings.ReplaceAll(c.What, "{hosts}", where)
}

type cautionList struct {
	Kinds map[string]Caution `json:"kinds"`
	// Wrappers are programs that start another one, with the letters of their
	// options that take a value.
	Wrappers map[string]string `json:"wrappers"`
	Shells   word              `json:"shells"`
	Rules    []cautionRule     `json:"rules"`
}

type cautionRule struct {
	Kind    string `json:"kind"`
	Program word   `json:"program"`
	With    []word `json:"with"`
	Without *word  `json:"without"`
}

// word is a pattern for one whole argument.
type word struct{ pattern *regexp.Regexp }

// UnmarshalText reads the pattern.
func (w *word) UnmarshalText(text []byte) (err error) {
	w.pattern, err = regexp.Compile("^(?:" + string(text) + ")$")

	return err
}

func (w *word) in(args []string) bool { return slices.ContainsFunc(args, w.pattern.MatchString) }

func (r cautionRule) fits(name string, args []string) bool {
	for i := range r.With {
		if !r.With[i].in(args) {
			return false
		}
	}

	return r.Program.pattern.MatchString(name) && (r.Without == nil || !r.Without.in(args))
}

// readCautions panics on a list that cannot be read: it is part of the binary,
// and its test reads it first.
var readCautions = sync.OnceValue(func() cautionList {
	var list cautionList
	if err := json.Unmarshal(cautionJSON, &list); err != nil {
		panic(fmt.Sprintf("caution.json: %v", err))
	}

	return list
})

var (
	scriptOption = regexp.MustCompile(`^-[a-z]*c$`)
	// beforeProgram are the words between a wrapper and what it starts: its
	// options, variables and a time limit.
	beforeProgram = regexp.MustCompile(`^-|^\w+=|^[\d.]+[smhd]?$`)
)

// CautionFor is what to know before a command runs, nil when the list has
// nothing about it.
func CautionFor(argv []string) *Caution {
	list := readCautions()
	argv = list.started(argv)
	if len(argv) == 0 {
		return nil
	}
	name, args := path.Base(argv[0]), argv[1:]
	if list.Shells.pattern.MatchString(name) {
		at := slices.IndexFunc(args, scriptOption.MatchString)
		if at < 0 || at+1 >= len(args) {
			return nil
		}
		for _, command := range scriptCommands(args[at+1]) {
			if caution := CautionFor(command); caution != nil {
				return caution
			}
		}

		return nil
	}
	for _, rule := range list.Rules {
		if rule.fits(name, args) {
			caution := list.Kinds[rule.Kind]

			return &caution
		}
	}

	return nil
}

// started is the command that really runs: what stands behind sudo, env,
// timeout and the like.
func (l cautionList) started(argv []string) []string {
	for len(argv) > 0 {
		valued, wraps := l.Wrappers[path.Base(argv[0])]
		if !wraps {
			break
		}
		at := 1
		for at < len(argv) && beforeProgram.MatchString(argv[at]) {
			if option := argv[at]; len(option) == 2 && option[0] == '-' && strings.Contains(valued, option[1:]) {
				at++
			}
			at++
		}
		argv = argv[min(at, len(argv)):]
	}

	return argv
}

// scriptCommands are the commands in the text of `sh -c`, roughly: a hint need
// not know the whole language.
func scriptCommands(script string) [][]string {
	var commands [][]string
	for _, command := range strings.FieldsFunc(script, func(r rune) bool { return strings.ContainsRune(";&|\n(){}`", r) }) {
		words := strings.Fields(strings.NewReplacer("'", "", `"`, "").Replace(command))
		if len(words) > 0 {
			commands = append(commands, words)
		}
	}

	return commands
}

// CautionForRun is CautionFor a program or for the capability that controls a
// service, which does what systemctl does.
func CautionForRun(run *api.RunSpec, do *api.TaskSpec) *Caution {
	if run != nil {
		return CautionFor(run.Argv)
	}
	if do == nil || do.Name != "service.control" {
		return nil
	}
	var input struct {
		Action  string `json:"action"`
		Service string `json:"service"`
	}
	if json.Unmarshal(do.Input, &input) != nil {
		return nil
	}

	return CautionFor([]string{"systemctl", input.Action, input.Service})
}
