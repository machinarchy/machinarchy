package managedresource_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type answerChecker struct{ reason string }

func (a answerChecker) ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error) {
	status := resource.ConditionFalse
	if a.reason == "SSHVerified" {
		status = resource.ConditionTrue
	}
	return resource.HostObservation{Conditions: []resource.Condition{
		{Type: "Ready", Status: status, Reason: a.reason}, {Type: "Reachable", Status: resource.ConditionTrue, Reason: "Reachable"},
	}, Steps: resource.CheckSteps(resource.CheckStepHostKey, a.reason, true)}, nil
}

func TestCheckHostAPI(t *testing.T) {
	f := newAPI(t)
	id := string(f.hosts[0].Metadata.ID)
	path := "/managed/hosts/" + id + "/check"

	f.expect(f.do("", http.MethodPost, path, nil), http.StatusUnauthorized, "anonymous")
	f.expect(f.do(domain.RoleReader, http.MethodPost, path, nil), http.StatusForbidden, "reader")
	f.expect(f.do(domain.RoleOperator, http.MethodPost, path, nil), http.StatusServiceUnavailable, "no checker in this process")

	f = newAPIWithChecker(t, answerChecker{reason: "HostKeyChanged"})
	id = string(f.hosts[0].Metadata.ID)
	path = "/managed/hosts/" + id + "/check"
	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/hosts/not-an-id/check", nil), http.StatusBadRequest, "bad id")
	unknown, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/hosts/"+string(unknown)+"/check", nil), http.StatusNotFound, "unknown host")

	got := f.expect(f.do(domain.RoleOperator, http.MethodPost, path, nil), http.StatusOK, "operator check")
	if got.body["ready"] != false || got.body["reason"] != "HostKeyChanged" || got.body["hostId"] != id || got.body["checkedAt"] == nil {
		t.Fatalf("answer = %s", got.raw)
	}
	if said, ok := got.body["explanation"].(map[string]any); !ok || said["summary"] == "" || said["next"] == "" {
		t.Fatalf("a host that is not ready has no explanation: %s", got.raw)
	}
	if steps, ok := got.body["steps"].([]any); !ok || len(steps) != 5 || steps[2].(map[string]any)["state"] != "failed" ||
		steps[2].(map[string]any)["explanation"] == nil || steps[3].(map[string]any)["state"] != "notChecked" {
		t.Fatalf("steps = %s", got.raw)
	}
	f = newAPIWithChecker(t, answerChecker{reason: "SSHVerified"})
	id = string(f.hosts[0].Metadata.ID)
	path = "/managed/hosts/" + id + "/check"
	got = f.expect(f.do(domain.RoleOwner, http.MethodPost, path, nil), http.StatusOK, "owner check")
	if got.body["ready"] != true || got.body["reason"] != "SSHVerified" || got.body["explanation"] != nil {
		t.Fatalf("answer = %s", got.raw)
	}
}
