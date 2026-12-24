package managedresource

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// Every use case answers through call, so this is where a run gets its words.
func TestExplainedResults(t *testing.T) {
	op := &resource.Operation{Status: resource.OperationStatus{Targets: []resource.OperationTarget{
		{State: resource.TargetFailed, Result: &resource.TargetResult{ErrorClass: resource.ErrorClassConnectionRefused}}}}}
	got, ok := explained(op).(*resource.Operation)
	if !ok || got.Status.Targets[0].Result.Explanation == nil {
		t.Fatalf("explained = %+v", got)
	}
	host := resource.Host{Status: resource.HostStatus{Conditions: []resource.Condition{{Type: "Ready", Status: resource.ConditionFalse, Reason: "ConnectionRefused"}}}}
	for name, result := range map[string]any{"host": &host, "detail": &service.HostDetail{Host: host}, "page": &resource.Page[resource.Host]{Items: []resource.Host{host}}} {
		body, err := json.Marshal(explained(result))
		if err != nil || !strings.Contains(string(body), `"explanation":{"summary"`) {
			t.Errorf("%s: %s %v", name, body, err)
		}
	}
	if host.Status.Conditions[0].Explanation != nil {
		t.Error("the host itself changed")
	}
	if other := explained("text"); other != "text" {
		t.Fatalf("another result changed: %v", other)
	}
}
