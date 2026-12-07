package e2e

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// configContent must reach the hosts and never come back in a result.
const configContent = "managed-by-e2e-content"

// testConfigTasks runs config.observe and config.apply on an SSH host and on an
// agent host and requires byte-identical results from both (ADR-076). No API
// submits these tasks, so the Operations are stored as the controller's own
// plan and apply will store them. probeID names an Operation on both hosts,
// whose targets are reused.
func testConfigTasks(t *testing.T, client *api, env []string, probeID, sshID, agentID string, hosts ...rootExecutorHost) {
	t.Helper()
	ctx := context.Background()
	value := func(name string) string {
		for _, entry := range env {
			if v, ok := strings.CutPrefix(entry, name+"="); ok {
				return v
			}
		}
		return ""
	}
	engine := "sqlite"
	if v := value("MACHINARCHY_DATABASE_ENGINE"); v != "" {
		engine = v
	}
	stores, err := store.Open(ctx, store.Config{Engine: engine, SQLitePath: value("MACHINARCHY_DATABASE_PATH"),
		PostgresURL: value("MACHINARCHY_DATABASE_URL"), EncryptionSecret: value("MACHINARCHY_ENCRYPTION_SECRET"),
		StatementTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.DB.Close() }()
	probe, err := stores.Operations.GetOperation(ctx, 1, resource.ID(probeID))
	if err != nil {
		t.Fatal(err)
	}

	key := make([]byte, configv1.FingerprintKeyBytes)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	items := []configv1.TaskItem{
		{ID: "app", Type: configv1.TypeFile, Spec: json.RawMessage(`{"path":"/etc/myapp/app.conf","content":"` + configContent + `\n","mode":"0640"}`)},
		{ID: "outside", Type: configv1.TypeFile, Spec: json.RawMessage(`{"path":"/etc/outside.conf","content":"x\n"}`)},
	}
	submit := func(task string, items []configv1.TaskItem) operationView {
		t.Helper()
		input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: items})
		if err != nil {
			t.Fatal(err)
		}
		op, err := resource.NewOperation(1, probe.CreatedBy, resource.OperationSpec{Targets: probe.Spec.Targets,
			Task: resource.TaskSpec{Name: task, Input: input, TimeoutSeconds: 30}}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if err := stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		return waitOperation(t, client, string(op.ID))
	}
	// run requires the same result of both hosts and returns it.
	run := func(task string, items []configv1.TaskItem) []configv1.ItemResult {
		t.Helper()
		op := submit(task, items)
		sshState, sshOutput, sshClass := op.target(sshID)
		agentState, agentOutput, agentClass := op.target(agentID)
		if sshState != "Succeeded" || agentState != "Succeeded" || sshOutput != agentOutput {
			t.Fatalf("%s: SSH %s %s %q, agent %s %s %q", task, sshState, sshClass, sshOutput, agentState, agentClass, agentOutput)
		}
		if strings.Contains(sshOutput, configContent) {
			t.Fatalf("%s result holds file content: %s", task, sshOutput)
		}
		var output configv1.TaskOutput
		if err := json.Unmarshal([]byte(sshOutput), &output); err != nil || len(output.Items) != len(items) {
			t.Fatalf("%s output %q: %v", task, sshOutput, err)
		}
		return output.Items
	}
	require := func(got []configv1.ItemResult, want configv1.Status) {
		t.Helper()
		outside := got[1]
		if got[0].Status != want || outside.Status != configv1.StatusFailed || outside.Error == nil || outside.Error.Class != configv1.ClassNotAllowed {
			t.Fatalf("items %+v, want %s and a refusal outside the scope", got, want)
		}
	}

	// No scope line names the task: the host refuses it as a whole.
	op := submit(agentv1.TaskConfigObserve, items)
	for _, id := range []string{sshID, agentID} {
		if state, _, class := op.target(id); state != "Failed" || class != agentv1.CodeTaskNotAllowed {
			t.Fatalf("observe without a scope: %s %s", state, class)
		}
	}
	for _, h := range hosts {
		h.sh(t, "install -d -m 0755 /etc/myapp; printf '%s\n' 'config.observe file /etc/myapp/' 'config.apply file /etc/myapp/' >>/etc/machinarchy/executor/allow")
	}

	planned := run(agentv1.TaskConfigObserve, items)
	require(planned, configv1.StatusDrifted)
	for _, h := range hosts {
		h.sh(t, "test ! -e /etc/myapp/app.conf && test ! -e /etc/outside.conf")
	}
	apply := []configv1.TaskItem{items[0], items[1]}
	apply[0].Fingerprint = planned[0].Fingerprint
	// A refused item has no fingerprint; the executor refuses it again.
	apply[1].Fingerprint = planned[0].Fingerprint
	require(run(agentv1.TaskConfigApply, apply), configv1.StatusChanged)
	for _, h := range hosts {
		if got := h.sh(t, "stat -c '%a' /etc/myapp/app.conf && cat /etc/myapp/app.conf && test ! -e /etc/outside.conf"); got != "640\n"+configContent {
			t.Fatalf("applied file: %q", got)
		}
	}
	require(run(agentv1.TaskConfigApply, apply), configv1.StatusUnchanged)
	require(run(agentv1.TaskConfigObserve, items), configv1.StatusCompliant)
}
