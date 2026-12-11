package shared

import (
	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
)

// markOwner marks a command and everything below it as acting as the owner.
func MarkOwner(command *cobra.Command) {
	if command.Annotations == nil {
		command.Annotations = make(map[string]string)
	}
	command.Annotations[cli.AnnotationOwner] = "true"
	for _, child := range command.Commands() {
		MarkOwner(child)
	}
}
