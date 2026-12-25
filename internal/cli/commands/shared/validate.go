package shared

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// CompleteFile offers the names of files for the one argument of a command.
func CompleteFile(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	return nil, cobra.ShellCompDirectiveDefault
}

// ValidationError is the server's refusal of document, read from file, with the
// lines of the file it is about where they can be found.
func ValidationError(file, document string, err error) error {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return fmt.Errorf("check %s: %w", sanitize.Line(file), err)
	}
	switch apiErr.Status {
	case 404, 405:
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server cannot check a file (it may predate this command); nothing was checked")
	case 400:
		if place := documentPlace(document, apiErr.Message); place != "" {
			return fmt.Errorf("check %s: %w; see %s", sanitize.Line(file), err, place)
		}
	}

	return fmt.Errorf("check %s: %w", sanitize.Line(file), err)
}

// quotedPointer finds the fields that a refusal names, such as "/items/0/spec".
var quotedPointer = regexp.MustCompile(`"(/[A-Za-z0-9_/]+)"`)

// documentPlace says on which lines of document the fields stand that message
// names, or where it stops being YAML.
func documentPlace(document, message string) string {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(document), &root); err != nil {
		return sanitize.Line(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if len(root.Content) == 0 {
		return ""
	}
	var lines []string
	for _, match := range quotedPointer.FindAllStringSubmatch(message, -1) {
		if line := fmt.Sprintf("line %d", pointerLine(root.Content[0], match[1])); !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}

	return strings.Join(lines, ", ")
}

// pointerLine is the line of the field pointer names, or of the deepest part of
// the way that the document has.
func pointerLine(node *yaml.Node, pointer string) int {
	line := node.Line
	for _, name := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		var next *yaml.Node
		if node.Kind == yaml.SequenceNode {
			if i, err := strconv.Atoi(name); err == nil && i >= 0 && i < len(node.Content) {
				next, line = node.Content[i], node.Content[i].Line
			}
		}
		if node.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == name {
					next, line = node.Content[i+1], node.Content[i].Line
				}
			}
		}
		if next == nil {
			break
		}
		node = next
	}

	return line
}
