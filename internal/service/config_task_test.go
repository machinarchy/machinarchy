package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ADR-076 and ADR-078 §2: nobody, an owner included, submits or schedules a
// configuration task; the input being valid changes nothing.
func TestConfigurationTasksCannotBeSubmitted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 1)
	input := json.RawMessage(`{"fingerprintKey":"` + strings.Repeat("A", 43) + `=","items":[{"id":"motd","type":"file","spec":{"path":"/etc/motd","content":"x"}}]}`)
	for _, name := range []string{agentv1.TaskConfigObserve, agentv1.TaskConfigApply} {
		task := resource.TaskSpec{Name: name, Input: input}
		if _, err := f.service.SubmitOperation(ctx, f.owner, hosts, TaskRequest{Task: task}); !errors.Is(err, resource.ErrInvalidResource) ||
			!strings.Contains(err.Error(), "cannot be submitted") {
			t.Errorf("submit %s: %v", name, err)
		}
		// config.apply input needs fingerprints, so only observe gets as far as
		// the refusal; both must be refused.
		_, err := f.service.CreateSchedule(ctx, f.owner, "nightly", resource.ScheduleSpec{HostIDs: hosts, Task: task,
			Timetable: resource.ScheduleTimetable{Cron: "0 3 * * *"}}, "")
		if !errors.Is(err, resource.ErrInvalidResource) {
			t.Errorf("schedule %s: %v", name, err)
		}
	}
	if queued := queuedIDs(t, f); len(queued) != 0 {
		t.Errorf("queued: %v", queued)
	}
}
