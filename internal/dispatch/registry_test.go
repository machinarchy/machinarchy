package dispatch

import (
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Every task the domain allows over SSH, other than a program, needs a runner:
// without one its targets fail as not_an_agent_host.
func TestTaskRunnersMatchTaskDefinitions(t *testing.T) {
	t.Parallel()
	names := []string{resource.TaskExecutorPrepare, resource.TaskExecutorLook, agentv1.CapabilitySystemFacts, agentv1.TaskExecutorProbe,
		agentv1.TaskConfigObserve, agentv1.TaskConfigApply, agentv1.CapabilityRuntimeInfo, agentv1.CapabilityServiceStatus,
		agentv1.CapabilityServiceControl, agentv1.CapabilitySystemPackages}
	registered := 0
	for _, name := range names {
		definition, err := resource.TaskSpec{Name: name}.Definition()
		if err != nil {
			t.Fatal(err)
		}
		_, ok := taskRunners[taskID{resource.ConnectorSSH, name}]
		if want := slices.Contains(definition.Connectors, resource.ConnectorSSH); ok != want {
			t.Errorf("%s: SSH runner registered = %t, want %t", name, ok, want)
		}
		if ok {
			registered++
		}
	}
	if registered != len(taskRunners) {
		t.Errorf("%d runners registered, %d belong to a known SSH task", len(taskRunners), registered)
	}
}
