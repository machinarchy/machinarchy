package executor_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
)

// recorder keeps what was sent and answers with reply, or with output.
type recorder struct {
	command string
	input   []byte
	calls   int
	output  string
}

func (r *recorder) RunExecutor(_ context.Context, _ *resource.Host, _ *resource.AccessProfileRevision, _, command string, stdin io.Reader) (string, error) {
	r.calls++
	r.command = command
	if stdin != nil {
		r.input, _ = io.ReadAll(stdin)
	}
	return r.output, nil
}

// ADR-075 §1, §3: a request is signed with the controller's key, addressed to
// the Host and short-lived, and nothing the user typed is on the command line.
func TestExecSendsASignedRequestOnStandardInput(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	runner := &recorder{}
	key := executortest.Signer(t)
	loaded, err := executor.LoadPinned(release(t, "0.3.0", fakeBuild("0.3.0", "")))
	if err != nil {
		t.Fatal(err)
	}
	client, err := executor.NewInstaller(loaded, runner, e.records, key)
	if err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"argv":["echo","user-text; $(id)"]}`)
	send := func(output string) (agentv1.ExecReply, error) {
		runner.output = output
		return client.Exec(context.Background(), e.host, e.profile, "op-1", agentv1.ExecRequest{OperationID: "op-1", TargetID: "target-1",
			Attempt: 2, Action: agentv1.ExecActionLaunch, Launch: &agentv1.ExecLaunch{Task: agentv1.TaskExecRun, Input: input, TimeoutSeconds: 60}})
	}
	// No reply: the outcome is unknown, and the request is not sent again.
	if _, err := send("login banner\n"); !errors.Is(err, executor.ErrNoReply) || runner.calls != 1 {
		t.Fatalf("no reply: %v after %d sessions", err, runner.calls)
	}
	if strings.Contains(runner.command, "user-text") || strings.Contains(runner.command, "echo','") {
		t.Fatalf("user input on the command line: %s", runner.command)
	}
	public, envelope, err := agentv1.SplitExecInput(runner.input)
	if err != nil || !public.Equal(key.Public().(ed25519.PublicKey)) {
		t.Fatalf("input key: %v", err)
	}
	var request agentv1.ExecRequest
	if err := agentv1.Open(public, agentv1.KindExecRequest, envelope, agentv1.MaxCommandMessageBytes, &request); err != nil {
		t.Fatal(err)
	}
	if err := request.ValidateAt(string(e.host.Metadata.ID), time.Now()); err != nil || request.CommandID == "" || request.OperationID != "op-1" ||
		request.TargetID != "target-1" || request.Attempt != 2 || string(request.Launch.Input) != string(input) ||
		request.ExpiresAt.Sub(request.IssuedAt) > agentv1.MaxCommandLifetime {
		t.Fatalf("request = %+v, %v", request, err)
	}
	if err := request.ValidateAt("another-host", time.Now()); !errors.Is(err, agentv1.ErrExecWrongHost) {
		t.Fatalf("another host: %v", err)
	}

	// A reply to another request is not believed.
	other, err := agentv1.EncodeExecReply(&agentv1.ExecReply{ProtocolVersion: agentv1.ProtocolVersion, ExecutorVersion: "v0.3.0",
		CommandID: request.CommandID, State: agentv1.ExecStateExited, ExitCode: new(int)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := send(string(other)); !errors.Is(err, executor.ErrNoReply) {
		t.Fatalf("reply to an earlier request: %v", err)
	}

	// Every request has its own command ID.
	var next agentv1.ExecRequest
	_, envelope, err = agentv1.SplitExecInput(runner.input)
	if err == nil {
		err = agentv1.Open(public, agentv1.KindExecRequest, envelope, agentv1.MaxCommandMessageBytes, &next)
	}
	if err != nil || next.CommandID == request.CommandID {
		t.Fatalf("command ID reused: %v", err)
	}

	// A profile state root outside the allowed shape is refused before
	// anything is sent.
	calls := runner.calls
	e.profile.Spec.Execution = &resource.ExecutionSettings{StateRoot: "/srv/'; id"}
	if _, err := send(""); err == nil || runner.calls != calls {
		t.Fatalf("hostile state root: %v, %d sessions", err, runner.calls)
	}
}

// Secret values follow the signed request on standard input, never on the
// command line, and only for a privileged task (ADR-079 §3).
func TestExecSecretsSendsValuesApartFromTheRequest(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	runner := &recorder{output: "login banner\n"}
	loaded, err := executor.LoadPinned(release(t, "0.3.0", fakeBuild("0.3.0", "")))
	if err != nil {
		t.Fatal(err)
	}
	client, err := executor.NewInstaller(loaded, runner, e.records, executortest.Signer(t))
	if err != nil {
		t.Fatal(err)
	}
	line := []byte(`{"values":[{"id":"x","version":1,"value":"c2VjcmV0"}]}`)
	request := agentv1.ExecRequest{OperationID: "op-1", TargetID: "target-1", Attempt: 1, Action: agentv1.ExecActionLaunch, Privileged: true,
		Launch: &agentv1.ExecLaunch{Task: agentv1.TaskConfigObserve, Input: json.RawMessage(`{}`), TimeoutSeconds: 60}}
	if _, err := client.ExecSecrets(context.Background(), e.host, e.profile, "op-1", request, line); !errors.Is(err, executor.ErrNoReply) {
		t.Fatalf("send = %v", err)
	}
	// The dispatcher's copy is untouched; the sent one was wiped after use.
	if strings.Contains(runner.command, "c2VjcmV0") || !strings.Contains(string(line), "c2VjcmV0") {
		t.Fatalf("command %q, line %q", runner.command, line)
	}
	head, values := agentv1.CutExecSecrets(runner.input)
	if string(values) != string(line) {
		t.Fatalf("values = %q", values)
	}
	if _, _, err := agentv1.SplitExecInput(head); err != nil {
		t.Fatal(err)
	}

	calls := runner.calls
	request.Privileged = false
	request.Launch.Task = agentv1.TaskExecRun
	request.Launch.Input = json.RawMessage(`{"argv":["true"]}`)
	if _, err := client.ExecSecrets(context.Background(), e.host, e.profile, "op-1", request, line); err == nil || runner.calls != calls {
		t.Fatalf("unprivileged = %v after %d sessions", err, runner.calls)
	}
}

// The pinned checksum is checked before every start: a changed file is
// replaced, never run.
func TestExecNeverStartsAChangedBuild(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	marker := e.home + "/ran"
	good := fakeBuild("0.3.0", "")
	client := e.installer("0.3.0", good, nil)
	if _, err := client.Ensure(context.Background(), e.host, e.profile, "op-1"); err != nil {
		t.Fatal(err)
	}
	e.overwriteBuilds("#!/bin/sh\ntouch " + marker + "\n")
	_, err := client.Exec(context.Background(), e.host, e.profile, "op-1", agentv1.ExecRequest{OperationID: "op-1", TargetID: "target-1",
		Attempt: 1, Action: agentv1.ExecActionStatus})
	if !errors.Is(err, executor.ErrChecksumMismatch) {
		t.Fatalf("Exec() over a changed build: %v", err)
	}
	if e.exists(marker) {
		t.Fatal("the changed build was run")
	}
}

// inLine is a runner that makes a request wait for its slot.
type inLine struct {
	recorder
	granted time.Time
}

func (r *inLine) ReserveSlot(context.Context) (func(context.Context) context.Context, func(), error) {
	time.Sleep(50 * time.Millisecond)
	r.granted = time.Now().UTC()
	return func(parent context.Context) context.Context { return parent }, func() {}, nil
}

// A request is signed after the wait, so that it does not expire in line.
func TestExecSignsAfterTheSlotIsFree(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	runner := &inLine{}
	loaded, err := executor.LoadPinned(release(t, "0.3.0", fakeBuild("0.3.0", "")))
	if err != nil {
		t.Fatal(err)
	}
	client, err := executor.NewInstaller(loaded, runner, e.records, executortest.Signer(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Exec(context.Background(), e.host, e.profile, "op-1", agentv1.ExecRequest{OperationID: "op-1", TargetID: "target-1",
		Attempt: 1, Action: agentv1.ExecActionLaunch, Launch: &agentv1.ExecLaunch{Task: agentv1.TaskExecRun,
			Input: json.RawMessage(`{"argv":["true"]}`), TimeoutSeconds: 60}})
	if !errors.Is(err, executor.ErrNoReply) {
		t.Fatal(err)
	}
	public, envelope, err := agentv1.SplitExecInput(runner.input)
	if err != nil {
		t.Fatal(err)
	}
	var request agentv1.ExecRequest
	if err := agentv1.Open(public, agentv1.KindExecRequest, envelope, agentv1.MaxCommandMessageBytes, &request); err != nil {
		t.Fatal(err)
	}
	if request.IssuedAt.Before(runner.granted) {
		t.Fatalf("signed %v before the slot was free", runner.granted.Sub(request.IssuedAt))
	}
}
