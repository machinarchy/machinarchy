package dispatch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
)

// answeringExecutor records what the SSH dispatcher sends and answers it.
type answeringExecutor struct {
	mu       sync.Mutex
	requests []agentv1.ExecRequest
	lines    [][]byte
	reply    agentv1.ExecReply
	err      error
	// away is how many requests the database keeps from being sent.
	away int
}

func (*answeringExecutor) Ensure(context.Context, *resource.Host, *resource.AccessProfileRevision, string) (bool, error) {
	return false, nil
}

func (a *answeringExecutor) Exec(_ context.Context, _ *resource.Host, _ *resource.AccessProfileRevision, _ string,
	request agentv1.ExecRequest) (agentv1.ExecReply, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.away > 0 {
		a.away--
		return agentv1.ExecReply{}, errDatabaseAway
	}
	a.requests = append(a.requests, request)
	return a.reply, a.err
}

func (a *answeringExecutor) ExecSecrets(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest, secrets []byte) (agentv1.ExecReply, error) {
	a.mu.Lock()
	// The dispatcher wipes what it passed.
	a.lines = append(a.lines, bytes.Clone(secrets))
	a.mu.Unlock()
	return a.Exec(ctx, host, profile, operationID, request)
}

func (e *capabilityEnv) submitProbe(profile resource.ID, revision uint64, input string, host *resource.Host) resource.ID {
	e.t.Helper()
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile, AccessProfileRevision: revision}},
		Task: resource.TaskSpec{Name: agentv1.TaskExecutorProbe, Input: json.RawMessage(input), TimeoutSeconds: 10}}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
		e.t.Fatal(err)
	}
	return op.ID
}

func (e *capabilityEnv) rootExecutor(host *resource.Host) (resource.RootExecutorState, string) {
	e.t.Helper()
	record, err := e.stores.ResourceHosts.(resource.HostRootExecutorRepository).GetHostRootExecutor(e.ctx, 1, host.Metadata.ID)
	if errors.Is(err, resource.ErrHostRootExecutorNotFound) {
		return "", ""
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return record.State, record.Version
}

// A privileged task on an SSH Host is sent once, marked privileged, and every
// answer ends in a typed outcome (ADR-075 §4).
func TestPrivilegedTaskOverSSH(t *testing.T) {
	t.Parallel()
	zero, one := 0, 1
	exited := func(code *int) agentv1.ExecReply {
		return agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: code, Output: json.RawMessage(`{"executor_version":"v0.4.0"}`)}
	}
	refused := func(code string) agentv1.ExecReply {
		return agentv1.ExecReply{Refusal: &agentv1.ExecRefusal{Code: code}}
	}
	type outcome struct {
		input  string
		reply  agentv1.ExecReply
		err    error
		state  resource.TargetState
		class  resource.ErrorClass
		record resource.RootExecutorState
		sends  int
		away   int
	}
	failed := resource.TargetFailed
	for name, tc := range map[string]outcome{
		"success":       {reply: exited(&zero), state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		"database away": {away: 2, reply: exited(&zero), state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		"missing":       {reply: refused(agentv1.CodePrivilegedExecutorMissing), state: failed, class: "privileged_executor_missing", record: resource.RootExecutorMissing},
		"denied":        {reply: refused(agentv1.CodePrivilegedExecutorDenied), state: failed, class: "privileged_executor_denied", record: resource.RootExecutorDenied},
		"not allowed":   {reply: refused(agentv1.CodeTaskNotAllowed), state: failed, class: "task_not_allowed_on_host", record: resource.RootExecutorPresent},
		"forged":        {reply: refused("bad_signature"), state: failed, class: "bad_signature"},
		"replayed":      {reply: refused("replayed"), state: failed, class: "replayed"},
		"expired":       {reply: refused("expired"), state: failed, class: "expired"},
		"exit status":   {reply: exited(&one), state: failed, class: "execution_failed"},
		"no reply":      {err: executor.ErrNoReply, state: resource.TargetInterrupted, class: "outcome_unknown"},
		"lost link":     {err: hostaccess.ErrConnection, state: resource.TargetInterrupted, class: "outcome_unknown"},
		"auth":          {err: hostaccess.ErrAuth, state: failed, class: "authentication_failed"},
		"unknown name":  {err: hostaccess.ErrNameUnknown, state: failed, class: "host_name_not_resolved"},
		"input":         {input: `{"path":"/etc/shadow"}`, state: failed, class: "invalid_input", sends: -1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCapabilityEnv(t)
			fake := &answeringExecutor{reply: tc.reply, err: tc.err, away: tc.away}
			e.executor, e.outage = fake, &outage{query: "host", left: tc.away}
			profile, revision, err := resource.NewAccessProfile(1, "ssh", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
				Username: "deploy", Authentication: resource.AuthenticationPassword, Enabled: true,
				Credential: resource.SecretReference{ID: "secret-1", Version: 1}}, 1, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.stores.ResourceProfiles.CreateAccessProfile(e.ctx, profile, revision); err != nil {
				t.Fatal(err)
			}
			e.profile = profile // the Host is created on the SSH profile
			host := e.host("ssh-host", "")
			input := tc.input
			if input == "" {
				input = `{}`
			}
			id := e.submitProbe(profile.ID, revision.Revision, input, host)
			e.start()
			got := target(e.waitTerminal(id), host)
			if got.State != tc.state || errorClass(got) != tc.class {
				t.Fatalf("target %s/%s, want %s/%s", got.State, errorClass(got), tc.state, tc.class)
			}
			e.stop()
			fake.mu.Lock()
			defer fake.mu.Unlock()
			want := 1
			if tc.sends < 0 {
				want = 0
			}
			if len(fake.requests) != want {
				t.Fatalf("sent %d requests, want %d", len(fake.requests), want)
			}
			for _, request := range fake.requests {
				if !request.Privileged || request.Action != agentv1.ExecActionLaunch || request.Launch == nil ||
					request.Launch.Task != agentv1.TaskExecutorProbe || request.Launch.Detach {
					t.Fatalf("request %+v", request)
				}
			}
			state, version := e.rootExecutor(host)
			if state != tc.record || (name == "success" && version != "v0.4.0") {
				t.Fatalf("record %q %q, want %q", state, version, tc.record)
			}
			if len(e.agents.published(agentv1.CommandOperationRequest)) != 0 {
				t.Fatal("an SSH target reached an agent")
			}
		})
	}
}

func TestPrivilegedTaskOverAgentRecordsTheRootExecutor(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	web := e.host("web", "agent-web")
	run := func(status agentv1.OperationStatus, code, output string) resource.OperationTarget {
		before := len(e.agents.published(agentv1.CommandOperationRequest))
		id := e.submitProbe(e.profile.ID, e.revision.Revision, `{}`, web)
		requests := e.waitRequests(before + 1)
		if err := e.result(requests[before], status, code, output); err != nil {
			t.Fatal(err)
		}
		return target(e.waitTerminal(id), web)
	}
	e.start()
	if got := run(agentv1.StatusRejected, agentv1.CodePrivilegedExecutorMissing, ""); errorClass(got) != "privileged_executor_missing" {
		t.Fatalf("target %+v", got)
	}
	if state, _ := e.rootExecutor(web); state != resource.RootExecutorMissing {
		t.Fatalf("record %q", state)
	}
	if got := run(agentv1.StatusSucceeded, "", `{"executor_version":"v0.4.0"}`); got.State != resource.TargetSucceeded {
		t.Fatalf("target %+v", got)
	}
	// A refusal of an allowed service keeps the version already known.
	if got := run(agentv1.StatusRejected, agentv1.CodeTaskNotAllowed, ""); errorClass(got) != "task_not_allowed_on_host" {
		t.Fatalf("target %+v", got)
	}
	if state, version := e.rootExecutor(web); state != resource.RootExecutorPresent || version != "v0.4.0" {
		t.Fatalf("record %q %q", state, version)
	}
}

func configInput() string {
	return `{"fingerprintKey":"` + strings.Repeat("A", 43) + `=","items":[{"id":"motd","type":"file","spec":{"path":"/etc/motd","content":"x"}}]}`
}

func (e *capabilityEnv) submitObserve(profile resource.ID, revision uint64, host *resource.Host) resource.ID {
	e.t.Helper()
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile, AccessProfileRevision: revision}},
		Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: json.RawMessage(configInput()), TimeoutSeconds: 10}}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
		e.t.Fatal(err)
	}
	return op.ID
}

// Both transports send a configuration task's stored input unchanged
// (ADR-076).
func TestConfigurationTaskSendsItsInput(t *testing.T) {
	t.Parallel()
	output := `{"items":[{"id":"motd","type":"file","status":"drifted","fingerprint":"sha256:` + strings.Repeat("a", 64) + `","hostMayHaveChanged":false}]}`
	t.Run("ssh", func(t *testing.T) {
		t.Parallel()
		e := newCapabilityEnv(t)
		zero := 0
		fake := &answeringExecutor{reply: agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &zero, Output: json.RawMessage(output)}}
		e.executor = fake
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
		id := e.submitObserve(profile.ID, revision.Revision, host)
		e.start()
		got := target(e.waitTerminal(id), host)
		if got.State != resource.TargetSucceeded || got.Result.Output != output {
			t.Fatalf("target %+v %+v", got, got.Result)
		}
		e.stop()
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if len(fake.requests) != 1 || !fake.requests[0].Privileged || fake.requests[0].Launch.Task != agentv1.TaskConfigObserve ||
			string(fake.requests[0].Launch.Input) != configInput() {
			t.Fatalf("requests %+v", fake.requests)
		}
	})
	t.Run("agent", func(t *testing.T) {
		t.Parallel()
		e := newCapabilityEnv(t)
		web := e.host("web", "agent-web")
		e.start()
		id := e.submitObserve(e.profile.ID, e.revision.Revision, web)
		request := e.waitRequests(1)[0]
		// The gateway marks it privileged (internal/agentgateway).
		if request.Capability != agentv1.TaskConfigObserve || string(request.Input) != configInput() {
			t.Fatalf("command %+v", request)
		}
		if err := e.result(request, agentv1.StatusRejected, agentv1.CodePrivilegedExecutorMissing, ""); err != nil {
			t.Fatal(err)
		}
		if got := target(e.waitTerminal(id), web); errorClass(got) != "privileged_executor_missing" {
			t.Fatalf("target %+v", got)
		}
		if state, _ := e.rootExecutor(web); state != resource.RootExecutorMissing {
			t.Fatalf("record %q", state)
		}
	})
}
