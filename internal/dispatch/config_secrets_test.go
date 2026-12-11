package dispatch_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/agent"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

const (
	itemSecretID    = "3f1c2b9a-1111-4222-8333-444455556666"
	itemSecretValue = "item-secret-value-never-stored"
)

type fakeItemSecrets struct {
	mu       sync.Mutex
	err      error
	requests []secrets.ResolutionRequest
}

func (f *fakeItemSecrets) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeItemSecrets) Resolve(_ context.Context, request secrets.ResolutionRequest) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request)
	if f.err != nil {
		return nil, f.err
	}
	return []byte(itemSecretValue), nil
}

// A configuration task with a secret reference sends the value apart from the
// signed input, bound to it, only when the resolution is allowed, and keeps no
// value from the answer (ADR-079 §3, §4).
func TestConfigSecretsOverSSH(t *testing.T) {
	t.Parallel()
	encoded := base64.StdEncoding.EncodeToString([]byte(itemSecretValue))
	echo, err := json.Marshal(configv1.TaskOutput{Items: []configv1.ItemResult{
		{ID: "key", Type: configv1.TypeFile, Status: configv1.StatusFailed,
			Error: &configv1.ItemError{Class: configv1.ClassIOError, Message: "cannot write " + itemSecretValue}},
		{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusDrifted, Fingerprint: "sha256:" + strings.Repeat("a", 64),
			Changes: []configv1.Change{{Property: "owner", From: itemSecretValue, To: encoded}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	reply := agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &zero, Output: echo}
	// A Host that was sent no value has none to echo.
	empty := agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &zero, Output: json.RawMessage(`{"items":[` +
		`{"id":"key","type":"file","status":"failed","error":{"class":"secret_unavailable"}},` +
		`{"id":"motd","type":"file","status":"failed","error":{"class":"io_error"}}]}`)}
	input := fmt.Sprintf(`{"fingerprintKey":"%s=","items":[`+
		`{"id":"key","type":"file","spec":{"path":"/etc/app.key","contentFrom":{"secret":{"id":"%s","version":2}}}},`+
		`{"id":"motd","type":"file","spec":{"path":"/etc/motd","content":"x"}}]}`, strings.Repeat("A", 43), itemSecretID)

	for name, tc := range map[string]struct {
		err    error
		state  resource.TargetState
		class  resource.ErrorClass
		sends  int
		values bool
	}{
		// A failed item fails the target and keeps its results (contract §6).
		"allowed":    {state: resource.TargetFailed, class: resource.ErrorClassItemsFailed, sends: 1, values: true},
		"denied":     {err: secrets.ErrUnauthorized, state: resource.TargetFailed, class: "secret_access_denied"},
		"unreadable": {err: secrets.ErrNotFound, state: resource.TargetFailed, class: resource.ErrorClassItemsFailed, sends: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCapabilityEnv(t)
			fake, resolver := &answeringExecutor{reply: reply}, &fakeItemSecrets{err: tc.err}
			if !tc.values {
				fake.reply = empty
			}
			e.executor, e.itemSecrets = fake, resolver
			profile, revision, err := resource.NewAccessProfile(1, "ssh", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
				Username: "deploy", Authentication: resource.AuthenticationPassword, Enabled: true,
				Credential: resource.SecretReference{ID: "secret-1", Version: 1}}, 1, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.stores.ResourceProfiles.CreateAccessProfile(e.ctx, profile, revision); err != nil {
				t.Fatal(err)
			}
			e.profile = profile
			host := e.host("ssh-host", "")
			op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
				Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
					DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}},
				Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: json.RawMessage(input), TimeoutSeconds: 10}}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
				t.Fatal(err)
			}
			e.start()
			finished := e.waitTerminal(op.ID)
			got := target(finished, host)
			if got.State != tc.state || errorClass(got) != tc.class {
				t.Fatalf("target %s/%s, want %s/%s", got.State, errorClass(got), tc.state, tc.class)
			}
			e.stop()

			if len(resolver.requests) != 1 {
				t.Fatalf("resolved %+v", resolver.requests)
			}
			asked := resolver.requests[0]
			if asked.Purpose != secrets.PurposeConfigurationItem || asked.WorkloadID != secrets.WorkloadDispatcher ||
				asked.HostID != string(host.Metadata.ID) || asked.OperationID != string(op.ID) ||
				asked.Ref != (secrets.Ref{ID: itemSecretID, Version: 2}) {
				t.Fatalf("request %+v", asked)
			}
			if len(fake.requests) != tc.sends {
				t.Fatalf("sent %d requests", len(fake.requests))
			}
			audited, err := e.stores.Audit.ListAuditEvents(e.ctx, 1, domain.AuditFilter{Action: domain.AuditSecretResolved})
			if err != nil {
				t.Fatal(err)
			}
			// Nothing the controller keeps holds the value.
			stored, err := json.Marshal([]any{finished, audited})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(stored), itemSecretValue) || strings.Contains(string(stored), encoded) {
				t.Fatalf("the value is stored: %s", stored)
			}
			if tc.sends == 0 {
				if len(audited) != 0 {
					t.Fatalf("audit %+v", audited)
				}
				return
			}

			sent := string(fake.requests[0].Launch.Input)
			if strings.Contains(sent, itemSecretValue) || strings.Contains(sent, encoded) {
				t.Fatalf("the signed input holds the value: %s", sent)
			}
			decoded, err := configv1.DecodeTaskInput(fake.requests[0].Launch.Input, false)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.values {
				if len(decoded.Secrets) != 0 || fake.lines[0] != nil || len(audited) != 0 {
					t.Fatalf("sent without a value: %+v %q %+v", decoded.Secrets, fake.lines[0], audited)
				}
				return
			}
			filtered, complete := configv1.FilterSecretValues(decoded.Secrets, fake.lines[0])
			if len(decoded.Secrets) != 1 || filtered == nil || !complete {
				t.Fatalf("bindings %+v, values complete %v", decoded.Secrets, complete)
			}
			if len(audited) != 1 || audited[0].TargetID != itemSecretID || audited[0].Details["host_id"] != string(host.Metadata.ID) {
				t.Fatalf("audit %+v", audited)
			}
			var output configv1.TaskOutput
			if err := json.Unmarshal([]byte(got.Result.Output), &output); err != nil {
				t.Fatal(err)
			}
			if output.Items[0].Error.Message != "" || output.Items[1].Changes[0].Property != "owner" {
				t.Fatalf("output %+v", output.Items)
			}
		})
	}
}

type allowItems struct{ err error }

func (a allowItems) AuthorizeSecretResolution(context.Context, secrets.ResolutionRequest) error {
	return a.err
}

// A result of an agent Host is stored as an SSH Host's is: masked for the
// values, and with no free text when they cannot be read again (ADR-079 §4).
func TestConfigSecretsOnAgentHosts(t *testing.T) {
	t.Parallel()
	encoded := base64.StdEncoding.EncodeToString([]byte(itemSecretValue))
	echo, err := json.Marshal(configv1.TaskOutput{Items: []configv1.ItemResult{
		{ID: "key", Type: configv1.TypeFile, Status: configv1.StatusFailed,
			Error: &configv1.ItemError{Class: configv1.ClassIOError, Message: "cannot write " + itemSecretValue}},
		{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusDrifted, Fingerprint: "sha256:" + strings.Repeat("a", 64),
			Changes: []configv1.Change{{Property: "owner", From: itemSecretValue, To: encoded}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	input := fmt.Sprintf(`{"fingerprintKey":"%s=","items":[`+
		`{"id":"key","type":"file","spec":{"path":"/etc/app.key","contentFrom":{"secret":{"id":"%s","version":2}}}},`+
		`{"id":"motd","type":"file","spec":{"path":"/etc/motd","content":"x"}}]}`, strings.Repeat("A", 43), itemSecretID)

	for name, tc := range map[string]struct {
		denied, unreadable bool
		output             string
		state              resource.TargetState
		class              resource.ErrorClass
		owner              string
	}{
		"masked":       {output: string(echo), state: resource.TargetFailed, class: resource.ErrorClassItemsFailed, owner: strings.Repeat("*", len(itemSecretValue))},
		"unreadable":   {output: string(echo), unreadable: true, state: resource.TargetFailed, class: resource.ErrorClassItemsFailed},
		"not a result": {output: `"` + itemSecretValue + `"`, state: resource.TargetFailed, class: "invalid_result"},
		"denied":       {denied: true, state: resource.TargetFailed, class: "secret_access_denied"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCapabilityEnv(t)
			resolver, authorizer := &fakeItemSecrets{}, allowItems{}
			if tc.denied {
				authorizer.err = secrets.ErrUnauthorized
			}
			var err error // not the parent's: the subtests run in parallel
			e.agentSecrets, err = agent.NewCommandSecrets(resolver, authorizer,
				e.stores.Operations.(resource.SecretResolutionAuditor), testLogger())
			if err != nil {
				t.Fatal(err)
			}
			host := e.host("agent-host", "agent-1")
			op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
				Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
					DisplayName: host.Metadata.Name, AccessProfileID: e.profile.ID, AccessProfileRevision: e.revision.Revision}},
				Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: json.RawMessage(input), TimeoutSeconds: 10}}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
				t.Fatal(err)
			}
			e.start()
			if !tc.denied {
				command := e.waitRequests(1)[0]
				if tc.unreadable {
					resolver.fail(secrets.ErrNotFound)
				}
				if err := e.result(command, agentv1.StatusSucceeded, "", tc.output); err != nil {
					t.Fatal(err)
				}
			}
			finished := e.waitTerminal(op.ID)
			got := target(finished, host)
			if got.State != tc.state || errorClass(got) != tc.class {
				t.Fatalf("target %s/%s, want %s/%s", got.State, errorClass(got), tc.state, tc.class)
			}
			stored, err := json.Marshal(finished)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(stored), itemSecretValue) || strings.Contains(string(stored), encoded) {
				t.Fatalf("the value is stored: %s", stored)
			}
			if tc.denied {
				if sent := e.agents.published(agentv1.CommandOperationRequest); len(sent) != 0 || len(resolver.requests) != 0 {
					t.Fatalf("sent %+v after reading %d values", sent, len(resolver.requests))
				}
				return
			}
			if tc.class == resource.ErrorClassInvalidResult {
				return
			}
			var output configv1.TaskOutput
			if err := json.Unmarshal([]byte(got.Result.Output), &output); err != nil {
				t.Fatal(err)
			}
			if output.Items[0].Error.Message != "" || output.Items[1].Changes[0].From != tc.owner {
				t.Fatalf("output %+v", output.Items)
			}
		})
	}
}
