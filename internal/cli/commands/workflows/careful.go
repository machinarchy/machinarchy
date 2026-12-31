package workflows

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// documentStep is what a caution needs of a step in a workflow document.
type documentStep struct {
	ID         string         `yaml:"id"`
	Argv       []string       `yaml:"argv"`
	Task       string         `yaml:"task"`
	Input      any            `yaml:"input"`
	When       any            `yaml:"when"`
	Compensate []documentStep `yaml:"compensate"`
}

// writeCautions says which steps of a document, YAML or JSON, can cut the
// connection or cannot be undone. It is a hint: a document it cannot read gets
// none, and the server decides about it. names are the hosts, when known.
func writeCautions(out io.Writer, document []byte, names []string) {
	var parsed struct {
		Stages []struct {
			Steps []documentStep `yaml:"steps"`
		} `yaml:"stages"`
	}
	if yaml.Unmarshal(document, &parsed) != nil {
		return
	}
	for _, stage := range parsed.Stages {
		for _, step := range stage.Steps {
			step.writeCaution(out, names)
		}
	}
}

func (s documentStep) writeCaution(out io.Writer, names []string) {
	if s.When != nil {
		names = nil // which hosts match is worked out when the step starts
	}
	if caution := s.caution(); caution != nil {
		shared.WriteLine(out, fmt.Sprintf("Careful, step %s: %s %s", sanitize.Line(s.ID), sanitize.Line(caution.On(names)), caution.Then))
	}
	for _, undo := range s.Compensate {
		undo.writeCaution(out, names)
	}
}

func (s documentStep) caution() *shared.Caution {
	if len(s.Argv) > 0 {
		return shared.CautionFor(s.Argv)
	}
	input, err := json.Marshal(s.Input)
	if err != nil {
		return nil
	}

	return shared.CautionForRun(nil, &api.TaskSpec{Name: s.Task, Input: input})
}

// writeRunCautions says the same about a run that waits for a decision. The
// server leaves the arguments out for who may not see them; then, and when the
// version cannot be read, there is no hint.
func writeRunCautions(ctx context.Context, out io.Writer, client api.WorkflowClient, run *api.WorkflowRun) {
	version, err := client.GetWorkflowVersion(ctx, run.WorkflowID, run.Version)
	if err != nil {
		return
	}
	document, err := json.Marshal(version.Document) // JSON is YAML too
	if err != nil {
		return
	}
	names := make([]string, len(run.Hosts))
	for i, host := range run.Hosts {
		if names[i] = host.Name; host.Name == "" {
			names[i] = host.HostID
		}
	}
	writeCautions(out, document, names)
}
