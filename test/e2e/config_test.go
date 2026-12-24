package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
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
		{ID: "dir", Type: configv1.TypeDirectory, Spec: json.RawMessage(`{"path":"/etc/myapp/data","mode":"0750"}`)},
		{ID: "pkg", Type: configv1.TypePackage, Spec: json.RawMessage(`{"name":"machinarchy-e2e-allowed"}`)},
		{ID: "otherpkg", Type: configv1.TypePackage, Spec: json.RawMessage(`{"name":"machinarchy-e2e-other"}`)},
		{ID: "svc", Type: configv1.TypeService, Spec: json.RawMessage(`{"name":"e2e-allowed.service","state":"running","enabled":true}`)},
		{ID: "othersvc", Type: configv1.TypeService, Spec: json.RawMessage(`{"name":"e2e-other.service","state":"running"}`)},
		{ID: "grp", Type: configv1.TypeGroup, Spec: json.RawMessage(`{"name":"e2egroup","gid":4200}`)},
		{ID: "usr", Type: configv1.TypeUser, Spec: json.RawMessage(`{"name":"e2euser","uid":4201,"shell":"/usr/sbin/nologin"}`)},
		{ID: "otherusr", Type: configv1.TypeUser, Spec: json.RawMessage(`{"name":"e2eother"}`)},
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
		// The item outside the scope fails, so each target does (contract §6).
		if sshState != "Failed" || agentState != "Failed" || sshClass != string(resource.ErrorClassItemsFailed) || agentClass != sshClass ||
			sshOutput != agentOutput {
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
	// require takes the status of the file item and of the other items in the
	// scope: the directory, the package, the service, the group and the user.
	require := func(got []configv1.ItemResult, want, other configv1.Status) {
		t.Helper()
		for _, outside := range []configv1.ItemResult{got[1], got[4], got[6], got[9]} {
			if outside.Status != configv1.StatusFailed || outside.Error == nil || outside.Error.Class != configv1.ClassNotAllowed {
				t.Fatalf("items %+v, want a refusal outside the scope", got)
			}
		}
		if got[0].Status != want || got[2].Status != other || got[3].Status != other || got[5].Status != other || got[7].Status != other || got[8].Status != other {
			t.Fatalf("items %+v, want %s, then %s for the directory, the package, the service, the group and the user", got, want, other)
		}
	}
	// installed lists the test packages a host holds.
	installed := func(h rootExecutorHost) string {
		t.Helper()
		return h.sh(t, "dpkg-query -W -f '${db:Status-Status} ${Package}\\n' 'machinarchy-e2e-*' 2>/dev/null | sed -n 's/^installed //p'")
	}

	// service reads both test units of a host: running and enabled, or not.
	service := func(h rootExecutorHost) string {
		t.Helper()
		return h.sh(t, "for u in e2e-allowed e2e-other; do echo $(systemctl is-active $u) $(systemctl is-enabled $u); done")
	}

	// accounts lists the test group and the two test users a host holds.
	accounts := func(h rootExecutorHost) string {
		t.Helper()
		return h.sh(t, "getent group e2egroup | cut -d: -f1; getent passwd e2euser e2eother | cut -d: -f1,7")
	}

	// No scope line names the task: the host refuses it as a whole.
	op := submit(agentv1.TaskConfigObserve, items)
	for _, id := range []string{sshID, agentID} {
		if state, _, class := op.target(id); state != "Failed" || class != agentv1.CodeTaskNotAllowed {
			t.Fatalf("observe without a scope: %s %s", state, class)
		}
	}
	for _, h := range hosts {
		h.sh(t, "install -d -m 0755 /etc/myapp; printf '%s\n' 'config.observe file /etc/myapp/' 'config.apply file /etc/myapp/' 'config.observe directory /etc/myapp/' 'config.apply directory /etc/myapp/' 'config.observe package machinarchy-e2e-allowed' 'config.apply package machinarchy-e2e-allowed' 'config.observe service e2e-allowed.service' 'config.apply service e2e-allowed.service' 'config.observe group e2egroup' 'config.apply group e2egroup' 'config.observe user e2euser' 'config.apply user e2euser' >>/etc/machinarchy/executor/allow")
	}

	testConfigPlan(t, client, sshID, agentID, hosts...)
	testSecretPlan(t, client, sshID, agentID, hosts...)
	audited, err := stores.Audit.ListAuditEvents(ctx, 1, domain.AuditFilter{Action: domain.AuditSecretResolved})
	if err != nil {
		t.Fatal(err)
	}
	// SSH reads once; an agent Host at the send, the request and the result.
	resolved := map[string]int{}
	for _, event := range audited {
		resolved[event.Details["host_id"]]++
	}
	if resolved[sshID] != 1 || resolved[agentID] < 3 || len(resolved) != 2 {
		t.Fatalf("secret resolutions = %v", resolved)
	}
	if path := value("MACHINARCHY_DATABASE_PATH"); path != "" {
		for _, name := range []string{path, path + "-wal"} {
			data, err := os.ReadFile(name)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte(secretPlanValue)) || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString([]byte(secretPlanValue)))) {
				t.Fatalf("%s holds the secret value", name)
			}
		}
	}

	planned := run(agentv1.TaskConfigObserve, items)
	require(planned, configv1.StatusDrifted, configv1.StatusDrifted)
	for _, h := range hosts {
		h.sh(t, "test ! -e /etc/myapp/app.conf && test ! -e /etc/outside.conf && test ! -e /etc/myapp/data")
		if got := installed(h); got != "" {
			t.Fatalf("observe installed %q", got)
		}
		if got := service(h); got != "inactive disabled\ninactive disabled" {
			t.Fatalf("observe changed a service: %q", got)
		}
		if got := accounts(h); got != "" {
			t.Fatalf("observe changed an account: %q", got)
		}
	}
	apply := slices.Clone(items)
	apply[0].Fingerprint = planned[0].Fingerprint
	// A refused item has no fingerprint; the executor refuses it again.
	apply[1].Fingerprint = planned[0].Fingerprint
	apply[2].Fingerprint = planned[2].Fingerprint
	apply[3].Fingerprint = planned[3].Fingerprint
	apply[4].Fingerprint = planned[0].Fingerprint
	apply[5].Fingerprint = planned[5].Fingerprint
	apply[6].Fingerprint = planned[0].Fingerprint
	apply[7].Fingerprint = planned[7].Fingerprint
	apply[8].Fingerprint = planned[8].Fingerprint
	apply[9].Fingerprint = planned[0].Fingerprint
	require(run(agentv1.TaskConfigApply, apply), configv1.StatusChanged, configv1.StatusChanged)
	for _, h := range hosts {
		if got := h.sh(t, "stat -c '%a' /etc/myapp/app.conf && cat /etc/myapp/app.conf && test ! -e /etc/outside.conf"); got != "640\n"+configContent {
			t.Fatalf("applied file: %q", got)
		}
	}
	for _, h := range hosts {
		if got := h.sh(t, "stat -c '%F %a %U %G' /etc/myapp/data"); got != "directory 750 root root" {
			t.Fatalf("applied directory: %q", got)
		}
		if got := installed(h); got != "machinarchy-e2e-allowed" {
			t.Fatalf("installed packages: %q", got)
		}
		if got := service(h); got != "active enabled\ninactive disabled" {
			t.Fatalf("applied services: %q", got)
		}
		if got := accounts(h); got != "e2egroup\ne2euser:/usr/sbin/nologin" {
			t.Fatalf("applied accounts: %q", got)
		}
	}
	require(run(agentv1.TaskConfigApply, apply), configv1.StatusUnchanged, configv1.StatusUnchanged)
	require(run(agentv1.TaskConfigObserve, items), configv1.StatusCompliant, configv1.StatusCompliant)

	// A Host that changed since the observation refuses the item and writes
	// nothing.
	for _, h := range hosts {
		h.sh(t, "printf edited >/etc/myapp/app.conf")
	}
	stale := run(agentv1.TaskConfigApply, apply)
	require(stale, configv1.StatusFailed, configv1.StatusUnchanged)
	if stale[0].Error == nil || stale[0].Error.Class != configv1.ClassStalePlan || stale[0].HostMayHaveChanged {
		t.Fatalf("stale apply = %+v", stale[0])
	}
	for _, h := range hosts {
		if got := h.sh(t, "cat /etc/myapp/app.conf"); got != "edited" {
			t.Fatalf("a stale apply wrote %q", got)
		}
	}
	testPrintedAllowList(t, client, sshID, agentID, hosts...)
}

// testConfigPlan plans an assignment through the API, requiring the same
// per-item results of both hosts and nothing written to either, then applies it
// (ADR-078 §1, §2).
func testConfigPlan(t *testing.T, client *api, sshID, agentID string, hosts ...rootExecutorHost) {
	t.Helper()
	var configuration, assignment struct{ ID string }
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		if got := client.do(t, method, "/api/v1/managed/"+path, body, out); got != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
		}
	}
	call("POST", "configurations", map[string]any{"name": "e2e-plan", "document": "apiVersion: " + configv1.APIVersion +
		"\nitems:\n  - id: app\n    type: file\n    spec:\n      path: /etc/myapp/planned.conf\n      content: " + configContent + "\n"}, 201, &configuration)
	call("POST", "config-assignments", map[string]any{"name": "e2e-plan", "configurationId": configuration.ID,
		"revision": 1, "targets": map[string]any{"include": []string{sshID, agentID}}, "maxTargets": 2}, 201, &assignment)
	var plan service.ConfigPlanView
	call("POST", "config-assignments/"+assignment.ID+"/plans", nil, 201, &plan)
	for deadline := time.Now().Add(time.Minute); plan.State == service.ConfigPlanPending; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("plan stayed pending: %+v", plan)
		}
		call("GET", "config-plans/"+string(plan.ID), nil, 200, &plan)
	}
	if plan.State != service.ConfigPlanComplete || plan.Hash == "" || len(plan.Hosts) != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	for _, host := range plan.Hosts {
		if host.State != service.ConfigHostObserved || len(host.Items) != 1 || host.Items[0].Status != configv1.StatusDrifted {
			t.Fatalf("planned host = %+v", host)
		}
	}
	for _, h := range hosts {
		h.sh(t, "test ! -e /etc/myapp/planned.conf")
	}

	// The apply changes exactly what the plan showed; applying it again, and
	// planning again, find nothing left to change.
	apply := func(want configv1.Status) {
		t.Helper()
		var applied service.ConfigApplyView
		call("POST", "config-plans/"+string(plan.ID)+"/apply", map[string]any{"hash": plan.Hash}, 201, &applied)
		for deadline := time.Now().Add(time.Minute); applied.State == service.ConfigApplyPending; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("apply stayed pending: %+v", applied)
			}
			call("GET", "config-plans/"+string(plan.ID)+"/apply", nil, 200, &applied)
		}
		if applied.State != service.ConfigApplyComplete || len(applied.Hosts) != len(plan.Hosts) {
			t.Fatalf("apply = %+v", applied)
		}
		for i, host := range applied.Hosts {
			if host.HostID != plan.Hosts[i].HostID || host.State != service.ConfigHostApplied || len(host.Items) != 1 ||
				host.Items[0].ID != plan.Hosts[i].Items[0].ID || host.Items[0].Status != want {
				t.Fatalf("applied host = %+v, want %s", host, want)
			}
		}
		for _, h := range hosts {
			if got := h.sh(t, "cat /etc/myapp/planned.conf"); got != configContent {
				t.Fatalf("applied file: %q", got)
			}
		}
	}
	apply(configv1.StatusChanged)
	apply(configv1.StatusUnchanged)
	call("POST", "config-assignments/"+assignment.ID+"/plans", nil, 201, &plan)
	for deadline := time.Now().Add(time.Minute); plan.State == service.ConfigPlanPending; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("second plan stayed pending: %+v", plan)
		}
		call("GET", "config-plans/"+string(plan.ID), nil, 200, &plan)
	}
	for _, host := range plan.Hosts {
		if len(host.Items) != 1 || host.Items[0].Status != configv1.StatusCompliant {
			t.Fatalf("host after the apply = %+v", host)
		}
	}
	call("POST", "config-plans/"+string(plan.ID)+"/apply", map[string]any{"hash": plan.Hash}, 409, nil)
}

const secretPlanValue = "e2e-secret-value-never-shown"

// testSecretPlan plans a secret-backed file on both Hosts. Each finds the file
// that already holds the value compliant, which it can only when the value
// reached the Host and matched its binding (ADR-079 §3).
func testSecretPlan(t *testing.T, client *api, sshID, agentID string, hosts ...rootExecutorHost) {
	t.Helper()
	const value = secretPlanValue
	var secret, configuration, assignment struct{ ID string }
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		if got := client.do(t, method, "/api/v1/"+path, body, out); got != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
		}
	}
	call("POST", "secrets", map[string]any{"name": "e2e-item", "purpose": "configuration-item", "value": value}, 201, &secret)
	call("POST", "managed/configurations", map[string]any{"name": "e2e-secret", "document": "apiVersion: " + configv1.APIVersion +
		"\nitems:\n  - id: key\n    type: file\n    spec:\n      path: /etc/myapp/secret.key\n      mode: \"0600\"\n      contentFrom:\n        secret: {id: " +
		secret.ID + ", version: 1}\n"}, 201, &configuration)
	targets := map[string]any{"include": []string{sshID, agentID}}
	var preview struct{ TargetsHash string }
	call("POST", "managed/operations/preview", map[string]any{"targets": targets}, 200, &preview)
	call("POST", "managed/config-assignments", map[string]any{"name": "e2e-secret", "configurationId": configuration.ID,
		"revision": 1, "targets": targets, "maxTargets": 2, "expectTargetsHash": preview.TargetsHash}, 201, &assignment)

	for _, h := range hosts {
		h.sh(t, "umask 077; printf '%s' '"+value+"' >/etc/myapp/secret.key")
	}
	var plan service.ConfigPlanView
	call("POST", "managed/config-assignments/"+assignment.ID+"/plans", nil, 201, &plan)
	for deadline := time.Now().Add(time.Minute); plan.State == service.ConfigPlanPending; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("plan stayed pending: %+v", plan)
		}
		call("GET", "managed/config-plans/"+string(plan.ID), nil, 200, &plan)
	}
	if plan.State != service.ConfigPlanComplete || len(plan.Hosts) != 2 {
		t.Fatalf("secret plan = %+v", plan)
	}
	shownParts := []any{plan}
	for _, host := range plan.Hosts {
		if len(host.Items) != 1 || host.Items[0].Status != configv1.StatusCompliant {
			t.Fatalf("secret plan host = %+v", host)
		}
		var operation json.RawMessage
		call("GET", "managed/operations/"+string(host.OperationID), nil, 200, &operation)
		shownParts = append(shownParts, operation)
	}
	shown, err := json.Marshal(shownParts)
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{value, base64.StdEncoding.EncodeToString([]byte(value)), `"salt"`} {
		if strings.Contains(string(shown), form) {
			t.Fatalf("the controller shows %q: %s", form, shown)
		}
	}
}
