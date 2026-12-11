package runs

import (
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// specText is what a run did, for a list: the program or the capability.
func specText(spec api.OperationSpec) string {
	if run := spec.Program(); run != nil && len(run.Argv) > 0 {
		return shared.CommandText(run.Argv)
	}
	if capability := spec.Capability(); capability != nil {
		return "--do " + sanitize.Line(capability.Name)
	}

	return ""
}
