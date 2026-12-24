package managedresource

import (
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Every use case answers through call, so this is where a run gets its words.
func TestExplainedRun(t *testing.T) {
	op := &resource.Operation{Status: resource.OperationStatus{Targets: []resource.OperationTarget{
		{State: resource.TargetFailed, Result: &resource.TargetResult{ErrorClass: resource.ErrorClassConnectionRefused}}}}}
	got, ok := explained(op).(*resource.Operation)
	if !ok || got.Status.Targets[0].Result.Explanation == nil {
		t.Fatalf("explained = %+v", got)
	}
	if other := explained("text"); other != "text" {
		t.Fatalf("another result changed: %v", other)
	}
}
