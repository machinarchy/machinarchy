package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

const planContent = "planned-content-never-shown"

func fileDocument(items ...string) []byte {
	document := "apiVersion: machinarchy.io/config/v1\nitems:\n"
	for _, name := range items {
		document += "  - id: " + name + "\n    type: file\n    spec:\n      path: /etc/" + name + "\n      content: " + planContent + "\n"
	}
	return []byte(document)
}

// assign publishes a Configuration and assigns it to the rule.
func assign(t *testing.T, f *managedFixture, name string, rule domain.TargetRule, items ...string) *resource.ConfigAssignment {
	t.Helper()
	ctx := context.Background()
	created, err := f.service.CreateConfiguration(ctx, f.operator, name, fileDocument(items...), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(created.ID, 1, 10)
	spec.Targets = rule
	assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, name, spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

func drifted(id string) configv1.ItemResult {
	return configv1.ItemResult{ID: id, Type: configv1.TypeFile, Status: configv1.StatusDrifted,
		Changes: []configv1.Change{{Property: "mode", From: "0600", To: "0644"}}, Fingerprint: "sha256:" + strings.Repeat("a", 64)}
}

// finishObserve ends an Operation as a dispatcher would. answer gives each
// target's state and result.
func finishObserve(t *testing.T, f *managedFixture, id resource.ID, answer func(resource.ID) (resource.TargetState, resource.TargetResult)) {
	t.Helper()
	ctx := context.Background()
	update := func(change func(*resource.Operation) error) {
		t.Helper()
		op, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		expected := op.Revision
		if err := change(op); err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
			t.Fatal(err)
		}
	}
	update(func(op *resource.Operation) error { return op.Start(time.Now()) })
	update(func(op *resource.Operation) error {
		for _, target := range op.Spec.Targets {
			state, result := answer(target.HostID)
			if err := op.SetTargetState(target.HostID, state, &result); err != nil {
				return err
			}
		}
		return op.Finish(resource.OperationSucceeded, time.Now())
	})
}

func answerWith(items ...configv1.ItemResult) func(resource.ID) (resource.TargetState, resource.TargetResult) {
	return func(resource.ID) (resource.TargetState, resource.TargetResult) {
		output, _ := json.Marshal(configv1.TaskOutput{Items: items})
		return resource.TargetSucceeded, resource.TargetResult{Output: string(output)}
	}
}

func planInput(t *testing.T, f *managedFixture, id resource.ID) configv1.TaskInput {
	t.Helper()
	op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	if op.Spec.Task.Name != agentv1.TaskConfigObserve {
		t.Fatalf("task = %s", op.Spec.Task.Name)
	}
	input, err := configv1.DecodeTaskInput(op.Spec.Task.Input, false)
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func TestConfigPlan(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")

		for name, principal := range map[string]domain.Principal{"reader": f.reader, "nobody": {}} {
			if _, err := s.PlanConfigAssignment(ctx, principal, "motd"); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("%s plan = %v", name, err)
			}
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("refused plans queued %v", queued)
		}

		plan, err := s.PlanConfigAssignment(ctx, f.operator, "motd")
		if err != nil {
			t.Fatal(err)
		}
		if plan.State != ConfigPlanPending || plan.Hash != "" || len(plan.Hosts) != 2 || plan.AssignmentID != assignment.ID {
			t.Fatalf("plan = %+v", plan)
		}
		operationID := plan.Hosts[0].OperationID
		if operationID == "" || plan.Hosts[1].OperationID != operationID || !queuedIDs(t, f)[operationID] {
			t.Fatalf("operations of %+v", plan.Hosts)
		}
		first := planInput(t, f, operationID)
		if len(first.Items) != 1 || first.Items[0].ID != "motd" || first.Items[0].Fingerprint != "" {
			t.Fatalf("input = %+v", first.Items)
		}
		if _, err := s.PlanConfigAssignment(ctx, f.operator, "motd"); !errors.Is(err, resource.ErrConfigPlanInProgress) {
			t.Fatalf("second plan = %v", err)
		}

		// The fingerprint key is never shown, whoever reads the Operation.
		shown := func(name string, op *resource.Operation, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if strings.Contains(string(op.Spec.Task.Input), "fingerprintKey") {
				t.Errorf("%s shows the fingerprint key", name)
			}
		}
		op, err := s.GetOperation(ctx, f.owner, operationID)
		shown("get", op, err)
		if !strings.Contains(string(op.Spec.Task.Input), "/etc/motd") {
			t.Errorf("input = %s", op.Spec.Task.Input)
		}

		finishObserve(t, f, operationID, answerWith(drifted("motd")))
		exported, err := s.ExportOperation(ctx, f.owner, operationID)
		if err != nil {
			t.Fatal(err)
		}
		shown("export", exported.Operation, nil)

		read, err := s.GetConfigPlan(ctx, f.operator, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		if read.State != ConfigPlanComplete || !strings.HasPrefix(read.Hash, "sha256:") || len(read.Hosts) != 2 {
			t.Fatalf("read = %+v", read)
		}
		item := read.Hosts[0].Items[0]
		if read.Hosts[0].State != ConfigHostObserved || item.Status != configv1.StatusDrifted || len(item.Changes) != 1 || item.Fingerprint == "" {
			t.Fatalf("host = %+v", read.Hosts[0])
		}
		if again, err := s.GetConfigPlan(ctx, f.owner, plan.ID); err != nil || again.Hash != read.Hash {
			t.Fatalf("hash is not stable: %+v, %v", again, err)
		}
		encoded, err := json.Marshal(read)
		if err != nil || strings.Contains(string(encoded), planContent) {
			t.Fatalf("plan holds content: %s %v", encoded, err)
		}

		// A reader sees statuses, not what differs.
		redacted, err := s.GetConfigPlan(ctx, f.reader, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		item = redacted.Hosts[0].Items[0]
		if redacted.Hash != "" || item.Status != configv1.StatusDrifted || item.Changes != nil || item.Fingerprint != "" {
			t.Fatalf("redacted = %+v", redacted)
		}
		elsewhere := f.owner
		elsewhere.WorkspaceID++
		if _, err := s.GetConfigPlan(ctx, elsewhere, plan.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("other workspace read = %v", err)
		}
		if _, err := s.PlanConfigAssignment(ctx, elsewhere, string(assignment.ID)); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			t.Errorf("other workspace plan = %v", err)
		}
		if len(auditActions(t, f, domain.AuditConfigAssignmentPlanned)) != 1 {
			t.Error("the plan is not audited")
		}

		// A finished plan allows the next, which has its own key and hash.
		next, err := s.PlanConfigAssignment(ctx, tokenOf(f.operator), "motd")
		if err != nil {
			t.Fatal(err)
		}
		second := planInput(t, f, next.Hosts[0].OperationID)
		if string(second.FingerprintKey) == string(first.FingerprintKey) || next.CreatedBy.APITokenID != 12 {
			t.Fatalf("next = %+v", next)
		}

		// Output retention takes the results away, and the hash with them.
		if _, err := f.stores.Operations.(resource.OutputExpirer).ExpireOperationOutput(ctx, time.Now().Add(time.Hour), 100); err != nil {
			t.Fatal(err)
		}
		expired, err := s.GetConfigPlan(ctx, f.operator, plan.ID)
		if err != nil || expired.State != ConfigPlanExpired || expired.Hash != "" || len(expired.Hosts[0].Items) != 0 {
			t.Fatalf("expired = %+v, %v", expired, err)
		}
	})
}

// A plan names each host that cannot be reached for want of an access entry.
func TestConfigPlanNamesTheHostWithoutAccess(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		approvalHosts(t, f, 1)
		for _, name := range []string{"db-01", "db-02"} {
			if _, err := f.service.CreateHost(context.Background(), f.owner, name, nil, resource.HostSpec{Presence: resource.PresenceManaged,
				AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.11:22"}}); err != nil {
				t.Fatal(err)
			}
		}
		assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		_, err := f.service.PlanConfigAssignment(context.Background(), f.operator, "motd")
		if !errors.Is(err, resource.ErrInvalidResource) || !strings.Contains(err.Error(), "db-01, db-02") || !strings.Contains(err.Error(), "access entry") || strings.Contains(err.Error(), "web-a") {
			t.Fatalf("plan = %v", err)
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("queued %v", queued)
		}
	})
}

// A code that a host answered with is explained, and the hash of the plan does
// not depend on the words.
func TestConfigPlanExplainsAFailedHost(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		approvalHosts(t, f, 1)
		assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		pending, err := f.service.PlanConfigAssignment(ctx, f.operator, "motd")
		if err != nil {
			t.Fatal(err)
		}
		finishObserve(t, f, pending.Hosts[0].OperationID, func(resource.ID) (resource.TargetState, resource.TargetResult) {
			return resource.TargetFailed, resource.TargetResult{ErrorClass: "privileged_executor_missing"}
		})
		plan, err := f.service.GetConfigPlan(ctx, f.operator, pending.ID)
		if err != nil {
			t.Fatal(err)
		}
		said := plan.Hosts[0].Explanation
		if said == nil || said.Summary != "The host has no root service." || said.Command != "machinarchy hosts show web-a" {
			t.Fatalf("host = %+v, %+v", plan.Hosts[0], said)
		}
		stored, err := f.service.configReader.configurations.GetConfigPlan(ctx, f.operator.WorkspaceID, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		without := slices.Clone(plan.Hosts)
		without[0].Explanation = nil
		if hash, err := configPlanHash(stored, without); err != nil || hash != plan.Hash {
			t.Fatalf("hash without the explanation = %q, %v; want %q", hash, err, plan.Hash)
		}
	})
}

func TestConfigPlanConflicts(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 3)
		assign(t, f, "base", domain.TargetRule{All: true}, "motd", "issue")
		// One host shares one item, another both.
		assign(t, f, "one", domain.TargetRule{Include: []string{string(hosts[1])}}, "motd")
		assign(t, f, "both", domain.TargetRule{Include: []string{string(hosts[2])}}, "issue", "motd")

		plan, err := s.PlanConfigAssignment(ctx, f.operator, "base")
		if err != nil {
			t.Fatal(err)
		}
		byID := map[resource.ID]ConfigPlanHostView{}
		for _, host := range plan.Hosts {
			byID[host.HostID] = host
		}
		free, partial, blocked := byID[hosts[0]], byID[hosts[1]], byID[hosts[2]]
		if free.OperationID == "" || partial.OperationID == "" || free.OperationID == partial.OperationID || blocked.OperationID != "" {
			t.Fatalf("operations = %+v", plan.Hosts)
		}
		if items := planInput(t, f, partial.OperationID).Items; len(items) != 1 || items[0].ID != "issue" {
			t.Fatalf("a conflicting item was sent: %+v", items)
		}
		if len(planInput(t, f, free.OperationID).Items) != 2 {
			t.Fatal("the free host lacks an item")
		}
		if blocked.State != ConfigHostObserved || len(blocked.Items) != 2 {
			t.Fatalf("blocked = %+v", blocked)
		}
		conflict := partial.Items[0]
		if conflict.ID != "motd" || conflict.Status != configv1.StatusNotRun || conflict.Error.Class != configv1.ClassConflict ||
			len(conflict.Conflicts) != 1 || conflict.Conflicts[0].AssignmentName != "one" || conflict.Conflicts[0].OtherItemID != "motd" {
			t.Fatalf("conflict = %+v", conflict)
		}
		finishObserve(t, f, free.OperationID, answerWith(drifted("motd"), drifted("issue")))
		finishObserve(t, f, partial.OperationID, answerWith(drifted("issue")))
		read, err := s.GetConfigPlan(ctx, f.reader, plan.ID)
		if err != nil || read.State != ConfigPlanComplete {
			t.Fatalf("read = %+v, %v", read, err)
		}
		for _, host := range read.Hosts {
			if len(host.Items) != 2 || host.Items[0].ID != "motd" || host.Items[1].ID != "issue" {
				t.Fatalf("items of %s = %+v", host.Name, host.Items)
			}
		}
	})
}

func TestConfigPlanDistrustsHosts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	approvalHosts(t, f, 1)
	assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
	other := drifted("other")
	changed := drifted("motd")
	changed.Status = configv1.StatusChanged
	unbound := drifted("motd")
	unbound.Fingerprint = "x"
	strange := configv1.ItemResult{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusFailed,
		Error: &configv1.ItemError{Class: "made_up", Message: "boom"}}

	for name, test := range map[string]struct {
		answer     func(resource.ID) (resource.TargetState, resource.TargetResult)
		state      string
		errorClass string
		itemClass  configv1.ErrorClass
	}{
		"another item":   {answerWith(other), ConfigHostFailed, string(resource.ErrorClassInvalidResult), ""},
		"extra item":     {answerWith(drifted("motd"), other), ConfigHostFailed, string(resource.ErrorClassInvalidResult), ""},
		"apply status":   {answerWith(changed), ConfigHostFailed, string(resource.ErrorClassInvalidResult), ""},
		"no fingerprint": {answerWith(unbound), ConfigHostFailed, string(resource.ErrorClassInvalidResult), ""},
		"unknown class":  {answerWith(strange), ConfigHostObserved, "", configv1.ClassInternal},
		"not JSON": {func(resource.ID) (resource.TargetState, resource.TargetResult) {
			return resource.TargetSucceeded, resource.TargetResult{Output: "no"}
		}, ConfigHostFailed, string(resource.ErrorClassInvalidResult), ""},
		"refused": {func(resource.ID) (resource.TargetState, resource.TargetResult) {
			return resource.TargetFailed, resource.TargetResult{ErrorClass: agentv1.CodeTaskNotAllowed}
		}, ConfigHostFailed, agentv1.CodeTaskNotAllowed, ""},
	} {
		plan, err := f.service.PlanConfigAssignment(ctx, f.operator, "motd")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		finishObserve(t, f, plan.Hosts[0].OperationID, test.answer)
		read, err := f.service.GetConfigPlan(ctx, f.operator, plan.ID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		host := read.Hosts[0]
		if host.State != test.state || host.ErrorClass != test.errorClass || (test.itemClass == "" && len(host.Items) != 0) ||
			(test.itemClass != "" && (len(host.Items) != 1 || host.Items[0].Error.Class != test.itemClass)) {
			t.Errorf("%s: %+v", name, host)
		}
	}
}

// A revision with secret references is planned on accepted SSH Hosts only, and
// its secrets are authorized for exactly those, while the acceptance holds
// (ADR-079 §2).
func TestConfigPlanSecrets(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 2)
		const value = "plan-secret-value-never-stored"
		item, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: value})
		if err != nil {
			t.Fatal(err)
		}
		keys, err := s.CreateConfiguration(ctx, f.owner, "keys", secretDocument(item.ID, 1), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true})
		if err != nil {
			t.Fatal(err)
		}
		assignment, err := s.CreateConfigAssignment(ctx, f.owner, "keys", detect(keys.ID, 1, 5), preview.TargetsHash)
		if err != nil {
			t.Fatal(err)
		}
		first, err := s.GetHost(ctx, f.owner, hosts[0])
		if err != nil {
			t.Fatal(err)
		}
		// A Host that matches only later, and one whose endpoint changed.
		later, err := s.CreateHost(ctx, f.owner, "web-later", nil, first.Spec)
		if err != nil {
			t.Fatal(err)
		}
		second, err := s.GetHost(ctx, f.owner, hosts[1])
		if err != nil {
			t.Fatal(err)
		}
		moved := second.Spec
		moved.AccessTarget.Endpoint = "192.0.2.99:22"
		if err := s.UpdateHost(ctx, f.owner, second.Metadata.ID, second.Metadata.Revision, second.Metadata.Generation, moved); err != nil {
			t.Fatal(err)
		}

		plan, err := s.PlanConfigAssignment(ctx, f.operator, "keys")
		if err != nil {
			t.Fatal(err)
		}
		var operationID resource.ID
		excluded := map[resource.ID]bool{}
		for _, host := range plan.Hosts {
			switch {
			case host.HostID == hosts[0]:
				operationID = host.OperationID
			case host.OperationID == "" && host.State == ConfigHostFailed && host.ErrorClass == resource.ExcludedAcceptanceRequired && len(host.Items) == 0:
				excluded[host.HostID] = true
			}
		}
		if operationID == "" || !excluded[hosts[1]] || !excluded[later.Metadata.ID] || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("plan hosts = %+v", plan.Hosts)
		}
		op, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, operationID)
		if err != nil || len(op.Spec.Targets) != 1 || strings.Contains(string(op.Spec.Task.Input), value) ||
			strings.Contains(string(op.Spec.Task.Input), `"secrets"`) {
			t.Fatalf("stored operation = %+v, %v", op, err)
		}

		authorizer, err := secrets.NewItemAuthorizer(itemBindings{f})
		if err != nil {
			t.Fatal(err)
		}
		request := secrets.ResolutionRequest{WorkloadID: secrets.WorkloadDispatcher, Ref: secrets.Ref{ID: item.ID, Version: 1},
			Purpose: secrets.PurposeConfigurationItem, WorkspaceID: f.owner.WorkspaceID, HostID: string(hosts[0]), OperationID: string(operationID),
			AccessProfileID: string(op.Spec.Targets[0].AccessProfileID), AccessProfileRevision: op.Spec.Targets[0].AccessProfileRevision}
		if err := authorizer.AuthorizeSecretResolution(ctx, request); err != nil {
			t.Fatalf("accepted host = %v", err)
		}
		for name, change := range map[string]func(*secrets.ResolutionRequest){
			"another host":      func(r *secrets.ResolutionRequest) { r.HostID = string(later.Metadata.ID) },
			"another version":   func(r *secrets.ResolutionRequest) { r.Ref.Version = 2 },
			"another secret":    func(r *secrets.ResolutionRequest) { r.Ref.ID = "00000000-0000-4000-8000-000000000000" },
			"another purpose":   func(r *secrets.ResolutionRequest) { r.Purpose = secrets.PurposeSSHCredential },
			"another workload":  func(r *secrets.ResolutionRequest) { r.WorkloadID = secrets.WorkloadControlManager },
			"another workspace": func(r *secrets.ResolutionRequest) { r.WorkspaceID++ },
			"no operation":      func(r *secrets.ResolutionRequest) { r.OperationID = "" },
			"another profile":   func(r *secrets.ResolutionRequest) { r.AccessProfileRevision++ },
		} {
			refused := request
			change(&refused)
			if err := authorizer.AuthorizeSecretResolution(ctx, refused); !errors.Is(err, secrets.ErrUnauthorized) {
				t.Errorf("%s = %v", name, err)
			}
		}
		finishObserve(t, f, operationID, answerWith(drifted("key")))
		read, err := s.GetConfigPlan(ctx, f.operator, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		applies, err := applyConfig(t, f, f.operator, plan.ID, read.Hash)
		if err != nil || len(applies) != 1 || len(applies[0].Spec.Targets) != 1 || applies[0].Spec.Targets[0].HostID != hosts[0] {
			t.Fatalf("apply = %+v, %v", applies, err)
		}
		if input := string(applies[0].Spec.Task.Input); strings.Contains(input, value) || strings.Contains(input, `"secrets"`) {
			t.Fatalf("apply input = %s", input)
		}
		// A finished observation no longer resolves; the apply does.
		if err := authorizer.AuthorizeSecretResolution(ctx, request); !errors.Is(err, secrets.ErrUnauthorized) {
			t.Errorf("finished observation = %v", err)
		}
		request.OperationID = string(applies[0].ID)
		if err := authorizer.AuthorizeSecretResolution(ctx, request); err != nil {
			t.Fatalf("apply of the accepted host = %v", err)
		}
		other := request
		other.HostID = string(hosts[1])
		if err := authorizer.AuthorizeSecretResolution(ctx, other); !errors.Is(err, secrets.ErrUnauthorized) {
			t.Errorf("apply of another host = %v", err)
		}

		// Any change to the assignment ends the plan's authority.
		set, err := s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, 1, detect(keys.ID, 1, 5), set.TargetsHash); err != nil {
			t.Fatal(err)
		}
		if err := authorizer.AuthorizeSecretResolution(ctx, request); !errors.Is(err, secrets.ErrUnauthorized) {
			t.Errorf("after an assignment change = %v", err)
		}
		if _, err := s.CancelOperation(ctx, f.owner, applies[0].ID); err != nil {
			t.Fatal(err)
		}
	})
}

// itemBindings reads the fixture's stores for the item authorizer.
type itemBindings struct{ f *managedFixture }

func (b itemBindings) GetAccessProfile(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	return b.f.stores.ResourceProfiles.GetAccessProfile(ctx, w, id)
}
func (b itemBindings) GetAccessProfileRevision(ctx context.Context, w domain.WorkspaceID, id resource.ID, n uint64) (*resource.AccessProfileRevision, error) {
	return b.f.stores.ResourceProfiles.GetAccessProfileRevision(ctx, w, id, n)
}
func (b itemBindings) GetHost(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	return b.f.stores.ResourceHosts.GetHost(ctx, w, id)
}
func (b itemBindings) GetOperation(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	return b.f.stores.Operations.GetOperation(ctx, w, id)
}
func (b itemBindings) HostAgent(ctx context.Context, w domain.WorkspaceID, hostID string) (*resource.Agent, error) {
	if b.f.service.configReader.agentBindings == nil {
		return nil, resource.ErrHostNotBound
	}
	return b.f.service.configReader.agentBindings.HostAgent(ctx, w, hostID)
}
func (b itemBindings) GetConfigPlanByOperation(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.ConfigPlan, error) {
	return b.f.service.configReader.configurations.GetConfigPlanByOperation(ctx, w, id)
}
func (b itemBindings) GetConfigPlanByGateOperation(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.ConfigPlan, error) {
	return b.f.service.configReader.configurations.GetConfigPlanByGateOperation(ctx, w, id)
}
func (b itemBindings) GetConfigPlanByApplyOperation(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.ConfigPlan, error) {
	return b.f.service.configReader.configurations.GetConfigPlanByApplyOperation(ctx, w, id)
}
func (b itemBindings) GetConfigAssignment(ctx context.Context, w domain.WorkspaceID, ref string) (*resource.ConfigAssignment, error) {
	return b.f.service.configReader.configurations.GetConfigAssignment(ctx, w, ref)
}

func TestConfigPlanRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	hosts := approvalHosts(t, f, 1)
	assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")

	item, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: "value"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := s.CreateConfiguration(ctx, f.owner, "keys", secretDocument(item.ID, 1), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateConfigAssignment(ctx, f.owner, "keys", detect(keys.ID, 1, 1), preview.TargetsHash); err != nil {
		t.Fatal(err)
	}

	// A Host that moves to a protected environment is not covered by the
	// assignment's confirmation, whatever the request carries.
	prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod", Protected: true}
	if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
		t.Fatal(err)
	}
	host, err := s.GetHost(ctx, f.owner, hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	confirmed := domain.WithConfirmedEnvironments(ctx, []string{"prod"})
	if err := s.UpdateHostInEnvironment(confirmed, f.owner, host.Metadata.ID, host.Metadata.Revision, host.Metadata.Generation, prod.ID, host.Spec); err != nil {
		t.Fatal(err)
	}
	_, err = s.PlanConfigAssignment(confirmed, f.owner, "motd")
	requireProtected(t, err, "prod")
	if queued := queuedIDs(t, f); len(queued) != 0 {
		t.Fatalf("refused plans queued %v", queued)
	}

	spec := assignment.ConfigAssignmentSpec
	spec.ConfirmEnvironment = []string{"prod"}
	if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, 1, spec, ""); err != nil {
		t.Fatal(err)
	}
	// An approval list naming the task holds the observation too.
	setRunApproval(s, domain.RunApprovalPolicy{Programs: []string{agentv1.TaskConfigObserve}})
	plan, err := s.PlanConfigAssignment(ctx, f.operator, "motd")
	if err != nil {
		t.Fatal(err)
	}
	op, err := s.GetOperation(ctx, f.owner, plan.Hosts[0].OperationID)
	if err != nil || op.Status.State != resource.OperationPendingApproval || plan.State != ConfigPlanPending {
		t.Fatalf("held plan: %+v, %v", op, err)
	}
	approved, err := s.ApproveOperation(ctx, f.owner, op.ID)
	if err != nil || strings.Contains(string(approved.Spec.Task.Input), "fingerprintKey") {
		t.Fatalf("approve = %+v, %v", approved, err)
	}
	cancelled, err := s.CancelOperation(ctx, f.owner, op.ID)
	if err != nil || strings.Contains(string(cancelled.Spec.Task.Input), "fingerprintKey") {
		t.Fatalf("cancel = %+v, %v", cancelled, err)
	}

	// Deleting the assignment takes its plans with it.
	if err := s.DeleteConfigAssignment(ctx, f.owner, assignment.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetConfigPlan(ctx, f.owner, plan.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
		t.Errorf("plan of a deleted assignment = %v", err)
	}
}
