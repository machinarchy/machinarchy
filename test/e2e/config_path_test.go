package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/service"
)

const pathContent = "managed-by-the-path-test"

// testConfigurationPath runs the configuration path of stages D to G against
// two real systemd Hosts, over either transport (SSH with the pinned executor,
// or the Hosts' agents), with the root executor service making the changes: a
// plan, a rollout with a canary (a batch of one host, then the other), drift found by
// the periodic check in detect mode, and enforce mode putting it back. The
// controller needs MACHINARCHY_DRIFT_CHECK_INTERVAL=1m for the last two. The
// Hosts allow what the server prints for the assignment, and nothing more.
func testConfigurationPath(t *testing.T, client *api, name, firstID, secondID string, hosts ...rootExecutorHost) {
	t.Helper()
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		if got := client.do(t, method, "/api/v1/managed/"+path, body, out); got != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
		}
	}
	for _, h := range hosts {
		h.sh(t, "install -d -m 0755 /etc/myapp")
	}
	file := func(h rootExecutorHost) string { return h.sh(t, "cat /etc/myapp/path.conf 2>/dev/null || true") }

	var configuration, assignment struct {
		ID              string
		ResourceVersion uint64
	}
	call("POST", "configurations", map[string]any{"name": name, "document": "apiVersion: " + configv1.APIVersion +
		"\nitems:\n  - id: app\n    type: file\n    spec:\n      path: /etc/myapp/path.conf\n      content: " + pathContent + "\n"}, 201, &configuration)
	targets := map[string]any{"include": []string{firstID, secondID}}
	assignmentBody := func(mode string) map[string]any {
		return map[string]any{"name": name, "configurationId": configuration.ID, "revision": 1,
			"mode": mode, "targets": targets, "maxTargets": 2}
	}
	call("POST", "config-assignments", assignmentBody("detect"), 201, &assignment)
	allowOnlyPrinted(t, client, assignment.ID, hosts...)

	// Plan: both Hosts differ, neither is changed.
	var plan service.ConfigPlanView
	call("POST", "config-assignments/"+assignment.ID+"/plans", nil, 201, &plan)
	waitFor(t, time.Minute, "the plan", func() bool {
		call("GET", "config-plans/"+string(plan.ID), nil, 200, &plan)
		return plan.State != service.ConfigPlanPending
	})
	if plan.State != service.ConfigPlanComplete || len(plan.Hosts) != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	for _, host := range plan.Hosts {
		if len(host.Items) != 1 || host.Items[0].Status != configv1.StatusDrifted {
			t.Fatalf("planned host = %+v", host)
		}
	}
	for _, h := range hosts {
		if got := file(h); got != "" {
			t.Fatalf("the plan wrote %q", got)
		}
	}

	// Rollout with a canary: one Host in batch 1, the other in batch 2, and
	// the second only after the first.
	var applied service.ConfigApplyView
	call("POST", "config-plans/"+string(plan.ID)+"/apply", map[string]any{"hash": plan.Hash,
		"rollout": map[string]any{"batchSize": 1, "failureThreshold": 1, "canarySize": 1}}, 201, &applied)
	if applied.RolloutID == "" {
		t.Fatalf("no rollout: %+v", applied)
	}
	var rollout service.ConfigRolloutView
	waitFor(t, 3*time.Minute, "the rollout", func() bool {
		call("GET", "config-rollouts/"+string(applied.RolloutID), nil, 200, &rollout)
		return rollout.State == "completed" || rollout.State == "aborted" || rollout.State == "paused"
	})
	if rollout.State != "completed" || rollout.CanarySize != 1 || len(rollout.Hosts) != 2 {
		t.Fatalf("rollout = %+v", rollout)
	}
	batches := map[int]int{}
	for _, host := range rollout.Hosts {
		if host.State != "succeeded" {
			t.Fatalf("rollout host = %+v", host)
		}
		batches[host.Batch]++
	}
	if batches[1] != 1 || batches[2] != 1 {
		t.Fatalf("rollout batches = %v", batches)
	}
	for _, h := range hosts {
		if got := file(h); got != pathContent {
			t.Fatalf("rolled out file: %q", got)
		}
	}

	// A repeat plan after the apply has nothing left to change (vision §8).
	var repeat service.ConfigPlanView
	call("POST", "config-assignments/"+assignment.ID+"/plans", nil, 201, &repeat)
	waitFor(t, time.Minute, "the repeat plan", func() bool {
		call("GET", "config-plans/"+string(repeat.ID), nil, 200, &repeat)
		return repeat.State != service.ConfigPlanPending
	})
	if repeat.State != service.ConfigPlanComplete || len(repeat.Hosts) != 2 {
		t.Fatalf("repeat plan = %+v", repeat)
	}
	for _, host := range repeat.Hosts {
		if len(host.Items) != 1 || host.Items[0].Status != configv1.StatusCompliant {
			t.Fatalf("repeat plan reports a change: %+v", host)
		}
	}

	// Drift in detect mode: the periodic check finds it and changes nothing.
	hosts[0].sh(t, "echo tampered >/etc/myapp/path.conf")
	driftState := func() string {
		var drift service.ConfigDriftView
		call("GET", "config-assignments/"+assignment.ID+"/drift", nil, 200, &drift)
		return drift.State
	}
	waitFor(t, 4*time.Minute, "the drift check to find the change", func() bool { return driftState() == service.DriftDrifted })
	if got := file(hosts[0]); !strings.HasPrefix(got, "tampered") {
		t.Fatalf("detect mode changed the Host: %q", got)
	}

	// Enforce mode: the controller applies the drifted item itself.
	call("GET", "config-assignments/"+assignment.ID, nil, 200, &assignment)
	body := assignmentBody("enforce")
	delete(body, "name") // immutable, and not part of an update
	body["expectedResourceVersion"] = assignment.ResourceVersion
	call("PUT", "config-assignments/"+assignment.ID, body, 200, &assignment)
	waitFor(t, 6*time.Minute, "enforce mode to restore the file", func() bool { return file(hosts[0]) == pathContent })
	waitFor(t, 4*time.Minute, "the next check to find the Hosts compliant", func() bool { return driftState() == service.DriftCompliant })
}
