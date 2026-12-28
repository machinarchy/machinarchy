package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

func onEngines(t *testing.T, test func(t *testing.T, f *managedFixture)) {
	for _, engine := range []string{store.EngineSQLite, store.EnginePostgres} {
		t.Run(engine, func(t *testing.T) { test(t, newManagedFixtureOn(t, engine)) })
	}
}

func configDocument(content string) []byte {
	return []byte("apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec:\n      path: /etc/motd\n      content: " + content + "\n")
}

func secretDocument(id string, version int) []byte {
	return fmt.Appendf(nil, "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: key\n    type: file\n    spec:\n      path: /etc/app.key\n      contentFrom:\n        secret: {id: %s, version: %d}\n", id, version)
}

func detect(configuration resource.ID, revision uint64, maxTargets int) resource.ConfigAssignmentSpec {
	return resource.ConfigAssignmentSpec{ConfigurationID: configuration, Revision: revision,
		Targets: domain.TargetRule{All: true}, MaxTargets: maxTargets}
}

func tokenOf(principal domain.Principal) domain.Principal {
	principal.APITokenID = 12
	return principal
}

func TestConfigurationAccess(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 2)

		for name, principal := range map[string]domain.Principal{"reader": f.reader, "reader token": tokenOf(f.reader), "nobody": {}} {
			if _, err := s.CreateConfiguration(ctx, principal, "motd", configDocument("hello"), nil, nil); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("%s create = %v", name, err)
			}
		}
		created, err := s.CreateConfiguration(ctx, tokenOf(f.operator), "motd", configDocument("hello"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		assignment, err := s.CreateConfigAssignment(ctx, tokenOf(f.operator), "all", detect(created.ID, 1, 2), "")
		if err != nil {
			t.Fatal(err)
		}
		if assignment.Mode != resource.ModeDetect || assignment.UpdatedBy != f.operator.UserID || assignment.UpdatedByTokenID != 12 || assignment.AcceptedHosts != nil {
			t.Fatalf("assignment = %+v", assignment)
		}
		for name, err := range map[string]error{
			"publish":           second(s.PublishConfigurationRevision(ctx, f.reader, created.ID, 1, configDocument("x"), nil, nil, false)),
			"delete":            s.DeleteConfiguration(ctx, f.reader, created.ID, 1),
			"create assignment": second(s.CreateConfigAssignment(ctx, f.reader, "x", detect(created.ID, 1, 2), "")),
			"update assignment": second(s.UpdateConfigAssignment(ctx, f.reader, assignment.ID, 1, detect(created.ID, 1, 2), "")),
			"delete assignment": s.DeleteConfigAssignment(ctx, f.reader, assignment.ID, 1),
		} {
			if !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("reader %s = %v", name, err)
			}
		}
		if read, err := s.GetConfigurationRevision(ctx, f.reader, "motd", 1); err != nil || read.Document != nil || !read.TextHidden || len(read.Items) != 1 {
			t.Fatalf("reader revision = %+v, %v", read, err)
		}
		if page, err := s.ListConfigurationRevisions(ctx, f.reader, "motd", 0, 10); err != nil || len(page.Items) != 1 || page.Items[0].Document != nil {
			t.Fatalf("revisions = %+v, %v", page, err)
		}
		if read, err := s.GetConfigAssignment(ctx, tokenOf(f.reader), "all"); err != nil || read.ID != assignment.ID {
			t.Fatalf("reader assignment = %+v, %v", read, err)
		}

		elsewhere := f.owner
		elsewhere.WorkspaceID++
		for name, got := range map[string]struct{ err, want error }{
			"get":      {second(s.GetConfiguration(ctx, elsewhere, string(created.ID))), resource.ErrConfigurationNotFound},
			"revision": {second(s.GetConfigurationRevision(ctx, elsewhere, "motd", 1)), resource.ErrConfigurationNotFound},
			"publish":  {second(s.PublishConfigurationRevision(ctx, elsewhere, created.ID, 1, configDocument("x"), nil, nil, false)), resource.ErrConfigurationNotFound},
			"delete":   {s.DeleteConfiguration(ctx, elsewhere, created.ID, 1), resource.ErrConfigurationNotFound},
			"assign":   {second(s.CreateConfigAssignment(ctx, elsewhere, "x", detect(created.ID, 1, 2), "")), resource.ErrConfigurationRevisionNotFound},
			"read":     {second(s.GetConfigAssignment(ctx, elsewhere, "all")), resource.ErrConfigAssignmentNotFound},
			"update":   {second(s.UpdateConfigAssignment(ctx, elsewhere, assignment.ID, 1, detect(created.ID, 1, 2), "")), resource.ErrConfigAssignmentNotFound},
			"remove":   {s.DeleteConfigAssignment(ctx, elsewhere, assignment.ID, 1), resource.ErrConfigAssignmentNotFound},
		} {
			if !errors.Is(got.err, got.want) {
				t.Errorf("other workspace %s = %v, want %v", name, got.err, got.want)
			}
		}

		for name, spec := range map[string]resource.ConfigAssignmentSpec{
			"unknown mode": func() resource.ConfigAssignmentSpec { s := detect(created.ID, 1, 2); s.Mode = "apply"; return s }(), "no maxTargets": detect(created.ID, 1, 0), "maxTargets above the limit": detect(created.ID, 1, 201),
			"more hosts than maxTargets": detect(created.ID, 1, 1),
		} {
			if _, err := s.CreateConfigAssignment(ctx, f.owner, "refused", spec, ""); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("%s = %v", name, err)
			}
		}
		if _, err := s.CreateConfigAssignment(ctx, f.owner, "refused", detect(created.ID, 9, 2), ""); !errors.Is(err, resource.ErrConfigurationRevisionNotFound) {
			t.Errorf("unknown revision = %v", err)
		}
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 9, configDocument("x"), nil, nil, false); !errors.Is(err, resource.ErrConflict) {
			t.Errorf("stale publish = %v", err)
		}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, 9, detect(created.ID, 1, 2), ""); !errors.Is(err, resource.ErrConflict) {
			t.Errorf("stale update = %v", err)
		}
		changed, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, 1, detect(created.ID, 1, 3), "")
		if err != nil || changed.UpdatedBy != f.owner.UserID || changed.UpdatedByTokenID != 0 || changed.CreatedBy != f.operator.UserID {
			t.Fatalf("update = %+v, %v", changed, err)
		}
		if err := s.DeleteConfiguration(ctx, f.operator, created.ID, 1); !errors.Is(err, resource.ErrConfigurationInUse) {
			t.Errorf("delete in use = %v", err)
		}
		if len(auditActions(t, f, domain.AuditConfigAssignmentUpdated)) != 1 || len(auditActions(t, f, domain.AuditConfigurationCreated)) != 1 {
			t.Error("writes are not audited")
		}
	})
}

func TestConfigurationProtectedEnvironment(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		ids := approvalHosts(t, f, 1)
		prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod", Protected: true}
		if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
			t.Fatal(err)
		}
		host, err := f.service.GetHost(ctx, f.owner, ids[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.UpdateHostInEnvironment(domain.WithConfirmedEnvironments(ctx, []string{"prod"}), f.owner, host.Metadata.ID,
			host.Metadata.Revision, host.Metadata.Generation, prod.ID, host.Spec); err != nil {
			t.Fatal(err)
		}
		created, err := f.service.CreateConfiguration(ctx, f.operator, "motd", configDocument("hello"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A confirmation on the request alone does not count.
		spec := detect(created.ID, 1, 1)
		_, err = f.service.CreateConfigAssignment(domain.WithConfirmedEnvironments(ctx, []string{"prod"}), f.owner, "prod", spec, "")
		requireProtected(t, err, "prod")
		spec.ConfirmEnvironment = []string{"prod"}
		assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, "prod", spec, "")
		if err != nil {
			t.Fatal(err)
		}
		spec.ConfirmEnvironment = nil
		_, err = f.service.UpdateConfigAssignment(ctx, f.operator, assignment.ID, 1, spec, "")
		requireProtected(t, err, "prod")
	})
}

func TestConfigurationSecretReferences(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		ids := approvalHosts(t, f, 2)
		value := "never-echoed-value"
		item, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: value})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "runtime", Purpose: secrets.PurposeConfiguration, Value: value})
		if err != nil {
			t.Fatal(err)
		}
		plain, err := s.CreateConfiguration(ctx, f.operator, "plain", configDocument("hello"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, principal := range map[string]domain.Principal{"operator": f.operator, "operator token": tokenOf(f.operator), "owner token": tokenOf(f.owner)} {
			if _, err := s.CreateConfiguration(ctx, principal, "keys", secretDocument(item.ID, 1), nil, nil); !errors.Is(err, ErrSecretConfigurationOwnerRequired) {
				t.Errorf("%s publish = %v", name, err)
			}
		}
		for name, document := range map[string][]byte{
			"another purpose": secretDocument(runtime.ID, 1),
			"unknown secret":  secretDocument("00000000-0000-4000-8000-000000000000", 1),
			"unknown version": secretDocument(item.ID, 2),
		} {
			_, err := s.CreateConfiguration(ctx, f.owner, "keys", document, nil, nil)
			if !errors.Is(err, domain.ErrInvalidInput) || strings.Contains(err.Error(), value) {
				t.Errorf("%s = %v", name, err)
			}
		}
		keys, err := s.CreateConfiguration(ctx, f.owner, "keys", secretDocument(item.ID, 1), nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		set, err := s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true})
		if err != nil {
			t.Fatal(err)
		}
		spec := detect(keys.ID, 1, 2)
		if _, err := s.CreateConfigAssignment(ctx, f.operator, "keys", spec, set.TargetsHash); !errors.Is(err, ErrSecretConfigurationOwnerRequired) {
			t.Fatalf("operator assign = %v", err)
		}
		if _, err := s.CreateConfigAssignment(ctx, f.owner, "keys", spec, ""); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("without a hash = %v", err)
		}
		if _, err := s.CreateConfigAssignment(ctx, f.owner, "keys", spec, "stale"); !errors.Is(err, resource.ErrTargetsChanged) {
			t.Fatalf("stale hash = %v", err)
		}
		assignment, err := s.CreateConfigAssignment(ctx, f.owner, "keys", spec, set.TargetsHash)
		if err != nil || len(assignment.AcceptedHosts) != 2 {
			t.Fatalf("assign = %+v, %v", assignment, err)
		}
		if read, err := s.GetConfigAssignment(ctx, f.reader, "keys"); err != nil || len(read.AcceptanceRequired) != 0 {
			t.Fatalf("fresh acceptance = %+v, %v", read, err)
		}
		// An operator cannot move it off the secrets, nor narrow it.
		if _, err := s.UpdateConfigAssignment(ctx, f.operator, assignment.ID, 1, detect(plain.ID, 1, 2), ""); !errors.Is(err, ErrSecretConfigurationOwnerRequired) {
			t.Fatalf("operator move = %v", err)
		}

		host, err := s.GetHost(ctx, f.owner, ids[0])
		if err != nil {
			t.Fatal(err)
		}
		moved := host.Spec
		moved.AccessTarget.Endpoint = "192.0.2.99:22"
		if err := s.UpdateHost(ctx, f.owner, host.Metadata.ID, host.Metadata.Revision, host.Metadata.Generation, moved); err != nil {
			t.Fatal(err)
		}
		read, err := s.GetConfigAssignment(ctx, f.owner, "keys")
		if err != nil || len(read.AcceptanceRequired) != 1 || read.AcceptanceRequired[0] != ids[0] {
			t.Fatalf("after an endpoint change = %+v, %v", read, err)
		}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, 1, spec, set.TargetsHash); !errors.Is(err, resource.ErrTargetsChanged) {
			t.Fatalf("acceptance of an old preview = %v", err)
		}
		if set, err = s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, 1, spec, set.TargetsHash); err != nil {
			t.Fatal(err)
		}
		if read, err = s.GetConfigAssignment(ctx, f.owner, "keys"); err != nil || len(read.AcceptanceRequired) != 0 {
			t.Fatalf("after accepting again = %+v, %v", read, err)
		}
		if err := s.DeleteConfigAssignment(ctx, f.operator, assignment.ID, 2); err != nil {
			t.Fatalf("operator delete = %v", err)
		}
	})
}

// An accepted agent Host is planned, and its secrets are allowed only while its
// agent binding is the accepted one.
// Checking a document gives the refusals of create, to the same callers, and
// leaves nothing behind.
func TestValidateConfiguration(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		item, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: "never-echoed-value"})
		if err != nil {
			t.Fatal(err)
		}
		before, err := s.ListConfigurations(ctx, f.owner, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		for name, tc := range map[string]struct {
			principal domain.Principal
			document  []byte
		}{
			"plain":                      {f.operator, configDocument("hello")},
			"plain by a token":           {tokenOf(f.operator), configDocument("hello")},
			"reader":                     {f.reader, configDocument("hello")},
			"reader with a bad document": {f.reader, []byte("items: [")},
			"nobody":                     {domain.Principal{}, configDocument("hello")},
			"not YAML":                   {f.operator, []byte("items: [")},
			"empty":                      {f.operator, nil},
			"an anchor":                  {f.operator, configDocument("&a never-echoed-value")},
			"a bad path":                 {f.operator, bytes.Replace(configDocument("hello"), []byte("/etc/motd"), []byte("never-echoed-value"), 1)},
			"secret by the owner":        {f.owner, secretDocument(item.ID, 1)},
			"secret by an operator":      {f.operator, secretDocument(item.ID, 1)},
			"secret by an owner token":   {tokenOf(f.owner), secretDocument(item.ID, 1)},
			"unknown secret version":     {f.owner, secretDocument(item.ID, 2)},
		} {
			check, refused := s.ValidateConfiguration(ctx, tc.principal, tc.document)
			after, err := s.ListConfigurations(ctx, f.owner, "", 10)
			if err != nil || len(after.Items) != len(before.Items) {
				t.Fatalf("%s: the check stored something: %+v, %v", name, after, err)
			}
			created, err := s.CreateConfiguration(ctx, tc.principal, "same-as-create", tc.document, nil, nil)
			if fmt.Sprint(err) != fmt.Sprint(refused) {
				t.Errorf("%s: check = %v, create = %v", name, refused, err)
			}
			if refused != nil && strings.Contains(refused.Error(), "never-echoed-value") {
				t.Errorf("%s: the refusal holds a value: %v", name, refused)
			}
			if err != nil {
				continue
			}
			revision, err := s.GetConfigurationRevision(ctx, f.owner, string(created.ID), 1)
			if err != nil || check.SHA256 != revision.SHA256 || check.Items != 1 {
				t.Errorf("%s: check = %+v, stored %+v, %v", name, check, revision, err)
			}
			if err := s.DeleteConfiguration(ctx, f.owner, created.ID, 1); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestConfigPlanSecretsOnAgentHosts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	profile, err := s.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	bound := &boundAgent{agent: &resource.Agent{ID: "agent-1", BindingEpoch: 1}}
	setDependency(t, s, "agentBindings", bound)
	if _, err := s.CreateHost(ctx, f.owner, "web", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID}); err != nil {
		t.Fatal(err)
	}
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
	plan, err := s.PlanConfigAssignment(ctx, f.owner, "keys")
	if err != nil || len(plan.Hosts) != 1 || plan.Hosts[0].OperationID == "" {
		t.Fatalf("agent secret plan = %+v, %v", plan, err)
	}
	op, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, plan.Hosts[0].OperationID)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := secrets.NewItemAuthorizer(itemBindings{f})
	if err != nil {
		t.Fatal(err)
	}
	target := op.Spec.Targets[0]
	request := secrets.ResolutionRequest{WorkloadID: secrets.WorkloadDispatcher, Ref: secrets.Ref{ID: item.ID, Version: 1},
		Purpose: secrets.PurposeConfigurationItem, WorkspaceID: f.owner.WorkspaceID, HostID: string(target.HostID), OperationID: string(op.ID),
		AccessProfileID: string(target.AccessProfileID), AccessProfileRevision: target.AccessProfileRevision}
	if err := authorizer.AuthorizeSecretResolution(ctx, request); err != nil {
		t.Fatalf("accepted agent host = %v", err)
	}
	for name, agent := range map[string]*resource.Agent{
		"another agent": {ID: "agent-2", BindingEpoch: 1},
		"a new binding": {ID: "agent-1", BindingEpoch: 2},
	} {
		bound.agent = agent
		if err := authorizer.AuthorizeSecretResolution(ctx, request); !errors.Is(err, secrets.ErrUnauthorized) {
			t.Errorf("%s = %v", name, err)
		}
	}
}

type boundAgent struct{ agent *resource.Agent }

func (b *boundAgent) HostAgent(context.Context, domain.WorkspaceID, string) (*resource.Agent, error) {
	if b.agent == nil {
		return nil, resource.ErrHostNotBound
	}
	return b.agent, nil
}

func TestHostBinding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host := resource.Host{Metadata: resource.HostMetadata{ID: "h", WorkspaceID: f.owner.WorkspaceID},
		Spec: resource.HostSpec{AccessProfileID: profile.ID, AccessTarget: resource.HostAccessTarget{Endpoint: "a:22", Trust: []string{"one"}}}}
	if _, err := f.service.hostBinding(ctx, &host); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("agent host without bindings = %v", err)
	}
	agents := &boundAgent{}
	setDependency(t, f.service, "agentBindings", agents)
	seen := map[string]string{}
	record := func(change string) {
		binding, err := f.service.hostBinding(ctx, &host)
		if err != nil {
			t.Fatal(err)
		}
		if other, ok := seen[binding]; ok {
			t.Errorf("%s gives the binding of %s", change, other)
		}
		seen[binding] = change
	}
	record("unbound")
	agents.agent = &resource.Agent{ID: "one", BindingEpoch: 1}
	record("agent")
	agents.agent = &resource.Agent{ID: "one", BindingEpoch: 2}
	record("rebinding")
	agents.agent = &resource.Agent{ID: "two", BindingEpoch: 2}
	record("another agent")
	host.Spec.AccessTarget.Trust = []string{"two"}
	record("trust")
	host.Spec.AccessTarget.Endpoint = "b:22"
	record("endpoint")
	host.Spec.AccessProfileID = ""
	record("connector")
}
