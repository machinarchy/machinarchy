package managedresource_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestPreviewOfARunSaysWhetherItNeedsApproval(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const preview = "/managed/operations/preview"
	web := map[string]any{"selector": "tier=web"}
	uptime := map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}

	// As before without run, for everybody.
	for _, role := range []domain.Role{operator, reader} {
		plain := f.expect(f.do(role, http.MethodPost, preview, map[string]any{"targets": web, "task": "exec.run"}), http.StatusOK, "preview")
		if _, there := plain.body["run"]; there || len(plain.body["hosts"].([]any)) != 2 {
			t.Errorf("%s: a preview without run = %v", role, plain.raw)
		}
	}
	body := map[string]any{"targets": web, "run": map[string]any{"task": uptime}}
	said, _ := f.expect(f.do(operator, http.MethodPost, preview, body), http.StatusOK, "preview of a run").body["run"].(map[string]any)
	if said["allowed"] != true || said["needsApproval"] != false || said["approver"] == nil || said["waitSeconds"] != float64(3600) {
		t.Errorf("the preview says %v", said)
	}
	if got := f.expect(f.do(reader, http.MethodPost, preview, body), http.StatusOK, "a reader's preview"); got.body["run"] != nil {
		t.Errorf("a reader learns %v", got.body["run"])
	}
	f.expect(f.do(operator, http.MethodPost, preview, map[string]any{"targets": web, "task": "exec.run", "run": map[string]any{"task": uptime}}), http.StatusBadRequest, "task and run")
	f.expect(f.do(operator, http.MethodPost, preview, map[string]any{"targets": web, "run": map[string]any{}}), http.StatusBadRequest, "an empty run")
	f.expect(f.do(operator, http.MethodPost, preview, map[string]any{"targets": web, "run": map[string]any{"task": uptime, "template": map[string]any{"ref": "x"}}}),
		http.StatusBadRequest, "task and template")
}

func TestSubmitAsksForApproval(t *testing.T) {
	f := newAPI(t)
	const operator, owner = domain.RoleOperator, domain.RoleOwner
	uptime := map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}
	body := map[string]any{"targets": map[string]any{"selector": "tier=web"}, "task": uptime, "concurrency": 1, "askApproval": true}

	user, err := f.stores.Users.CreateUser(t.Context(), "ann", "", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Users.UpdateWorkspaceMemberRole(t.Context(), 1, user.ID, domain.RoleOwner, 0); err != nil {
		t.Fatal(err)
	}
	refused := f.expect(f.postWithKeyAs(strconv.Itoa(user.ID), owner, "/managed/operations", body), http.StatusConflict, "the only owner asks")
	if refused.body["code"] != "conflict" {
		t.Errorf("refused with %v", refused.raw)
	}
	held := f.expect(f.postWithKeyAs("77", operator, "/managed/operations", body), http.StatusAccepted, "an operator asks")
	if state := held.body["status"].(map[string]any)["state"]; state != "PendingApproval" {
		t.Errorf("the run is %v", state)
	}
	if held.body["spec"].(map[string]any)["approvalReasons"].([]any)[0].(map[string]any)["code"] != "asked" {
		t.Errorf("the run does not say why: %v", held.body["spec"])
	}

	// A schedule has no such wish.
	f.expect(f.do(operator, http.MethodPost, "/managed/schedules", map[string]any{"name": "nightly", "spec": map[string]any{"askApproval": true, "task": uptime}}),
		http.StatusBadRequest, "a schedule that asks")
	f.expect(f.do(operator, http.MethodPost, "/managed/schedules", map[string]any{"name": "nightly", "askApproval": true}), http.StatusBadRequest, "a schedule that asks")
}
