package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/service"
)

// allowOnlyPrinted takes every configuration line out of the hosts' allow
// lists and adds the lines the server prints for the assignment, as a person
// would: nothing else lets a configuration task through.
func allowOnlyPrinted(t *testing.T, client *api, assignment string, hosts ...rootExecutorHost) {
	t.Helper()
	var list service.ConfigAllowListView
	if got := client.do(t, "GET", "/api/v1/managed/config-assignments/"+assignment+"/allow-list", nil, &list); got != 200 {
		t.Fatalf("allow list: status %d", got)
	}
	if len(list.Hosts) != len(hosts) || len(list.Lines) == 0 {
		t.Fatalf("allow list = %+v", list)
	}
	for _, h := range hosts {
		h.sh(t, "sed -i '/^config\\./d' /etc/machinarchy/executor/allow; printf '%s\n' '"+strings.Join(list.Lines, "' '")+"' >>/etc/machinarchy/executor/allow")
	}
}

// planOf requests a plan of the assignment and waits for it.
func planOf(t *testing.T, client *api, assignment string) service.ConfigPlanView {
	t.Helper()
	plan := requestPlan(t, client, assignment)
	waitFor(t, time.Minute, "the plan", func() bool {
		if got := client.do(t, "GET", "/api/v1/managed/config-plans/"+string(plan.ID), nil, &plan); got != 200 {
			t.Fatalf("read plan: status %d", got)
		}
		return plan.State != service.ConfigPlanPending
	})
	return plan
}

// requestPlan asks for a plan of the assignment. The drift checker plans the
// same assignments, and one plan runs at a time: it waits while the server
// answers 409 for that.
func requestPlan(t *testing.T, client *api, assignment string) service.ConfigPlanView {
	t.Helper()
	var plan service.ConfigPlanView
	waitFor(t, time.Minute, "no other plan of the assignment", func() bool {
		got := client.do(t, "POST", "/api/v1/managed/config-assignments/"+assignment+"/plans", nil, &plan)
		if got != 201 && got != 409 {
			t.Fatalf("plan: status %d", got)
		}
		return got == 201
	})
	return plan
}

// testPrintedAllowList takes one item of every type from refused to compliant
// on an SSH host and an agent host, with only the printed lines. It needs what
// testConfigTasks leaves behind: the package, the group and the test units.
func testPrintedAllowList(t *testing.T, client *api, sshID, agentID string, hosts ...rootExecutorHost) {
	t.Helper()
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		if got := client.do(t, method, "/api/v1/managed/"+path, body, out); got != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
		}
	}
	var configuration, assignment struct{ ID string }
	call("POST", "configurations", map[string]any{"name": "e2e-allow-list", "document": "apiVersion: " + configv1.APIVersion + `
items:
  - {id: file, type: file, spec: {path: /etc/myapp/printed.conf, content: printed}}
  - {id: directory, type: directory, spec: {path: /etc/myapp/printed}}
  - {id: package, type: package, spec: {name: machinarchy-e2e-allowed, state: absent}}
  - {id: service, type: service, spec: {name: e2e-other.service, state: running, enabled: true}}
  - {id: group, type: group, spec: {name: e2eprinted}}
  - {id: user, type: user, spec: {name: e2eprinted, group: users, groups: [audio, e2egroup]}}
`}, 201, &configuration)
	call("POST", "config-assignments", map[string]any{"name": "e2e-allow-list", "configurationId": configuration.ID,
		"revision": 1, "targets": map[string]any{"include": []string{sshID, agentID}}, "maxTargets": 2}, 201, &assignment)

	for _, h := range hosts {
		h.sh(t, "sed -i '/^config\\./d' /etc/machinarchy/executor/allow")
	}
	for _, host := range planOf(t, client, assignment.ID).Hosts {
		if host.ErrorClass != agentv1.CodeTaskNotAllowed {
			t.Fatalf("a host without the lines = %+v", host)
		}
	}

	allowOnlyPrinted(t, client, assignment.ID, hosts...)
	require := func(plan service.ConfigPlanView, want configv1.Status) {
		t.Helper()
		if plan.State != service.ConfigPlanComplete || len(plan.Hosts) != 2 {
			t.Fatalf("plan = %+v", plan)
		}
		for _, host := range plan.Hosts {
			if len(host.Items) != 6 {
				t.Fatalf("planned host = %+v", host)
			}
			for _, item := range host.Items {
				if item.Status != want {
					t.Fatalf("%s on %s = %s (%+v), want %s", item.ID, host.Name, item.Status, item.Error, want)
				}
			}
		}
	}
	plan := planOf(t, client, assignment.ID)
	require(plan, configv1.StatusDrifted)
	var applied service.ConfigApplyView
	call("POST", "config-plans/"+string(plan.ID)+"/apply", map[string]any{"hash": plan.Hash}, 201, &applied)
	waitFor(t, 2*time.Minute, "the apply", func() bool {
		call("GET", "config-plans/"+string(plan.ID)+"/apply", nil, 200, &applied)
		return applied.State != service.ConfigApplyPending
	})
	require(planOf(t, client, assignment.ID), configv1.StatusCompliant)
}
