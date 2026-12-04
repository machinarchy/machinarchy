package hostaccess

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type executorRecords struct{ record *resource.HostExecutor }

func (r executorRecords) GetHostExecutor(context.Context, int, resource.ID) (*resource.HostExecutor, error) {
	if r.record == nil {
		return nil, resource.ErrHostExecutorNotFound
	}
	return r.record, nil
}

func TestExecutorCondition(t *testing.T) {
	host, _ := testHostAndRevision(t, "127.0.0.1:22", "SHA256:x")
	record := func(state resource.ExecutorState, generation uint64) *resource.HostExecutor {
		return &resource.HostExecutor{State: state, HostGeneration: generation, Version: "1.0.0", Protocol: 1, CheckedAt: time.Now()}
	}
	for name, tc := range map[string]struct {
		record *resource.HostExecutor
		status resource.ConditionStatus
		reason string
	}{
		"none":           {},
		"old generation": {record: record(resource.ExecutorInstalled, host.Metadata.Generation+1)},
		"installed":      {record(resource.ExecutorInstalled, 1), resource.ConditionTrue, "ExecutorInstalled"},
		"noexec":         {record(resource.ExecutorNoExec, 1), resource.ConditionFalse, "ExecutorStateDirectoryNoExec"},
		"platform":       {record(resource.ExecutorPlatformUnsupported, 1), resource.ConditionFalse, "ExecutorPlatformUnsupported"},
	} {
		reconciler := &HostReconciler{executors: executorRecords{tc.record}}
		condition, ok := reconciler.executorCondition(context.Background(), host)
		if ok != (tc.reason != "") || (ok && (condition.Status != tc.status || condition.Reason != tc.reason || condition.Message == "")) {
			t.Errorf("%s: %+v %v", name, condition, ok)
		}
	}
}
