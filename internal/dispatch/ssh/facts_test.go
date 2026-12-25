package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// factsStore records what a collection writes. Any other store call panics.
type factsStore struct {
	resource.DispatchStore
	states  []resource.TargetState
	results []*resource.TargetResult
	saved   []resource.HostFacts
	saveErr error
}

func (s *factsStore) UpdateOperationTarget(_ context.Context, c resource.UpdateOperationTargetCommand) error {
	s.states, s.results = append(s.states, c.State), append(s.results, c.Result)
	return nil
}

func (s *factsStore) GetOperationState(context.Context, domain.WorkspaceID, resource.ID) (resource.OperationState, error) {
	return resource.OperationRunning, nil
}

func (s *factsStore) SaveHostFacts(_ context.Context, facts resource.HostFacts) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saved = append(s.saved, facts)
	return nil
}

type scriptedExecutor struct {
	Executor
	ensureErr, execErr error
	reply              agentv1.ExecReply
	sent               []agentv1.ExecRequest
}

func (e *scriptedExecutor) Ensure(context.Context, *resource.Host, *resource.AccessProfileRevision, string) (bool, error) {
	return false, e.ensureErr
}

func (e *scriptedExecutor) Exec(_ context.Context, _ *resource.Host, _ *resource.AccessProfileRevision, _ string,
	request agentv1.ExecRequest) (agentv1.ExecReply, error) {
	e.sent = append(e.sent, request)
	return e.reply, e.execErr
}

type maskingConnector struct {
	HostConnector
	credential string
}

func (c maskingConnector) OutputMasker(context.Context, *resource.Host, *resource.AccessProfileRevision, string) (*resource.OutputMasker, error) {
	return resource.NewOutputMasker([][]byte{[]byte(c.credential)}), nil
}

func factsReply(kernel string) agentv1.ExecReply {
	zero := 0
	return agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &zero, Output: json.RawMessage(fmt.Sprintf(
		`{"collected_at":%q,"os":{"platform":"linux","kernel":%q},"architecture":"amd64","logical_cpus":2}`,
		time.Now().UTC().Format(time.RFC3339Nano), kernel))}
}

func collect(t *testing.T, store *factsStore, executor *scriptedExecutor, connector HostConnector, input string) {
	t.Helper()
	hostID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{
		deps:  Dependencies{Executor: executor, Connector: connector},
		sink:  &core.Sink{Operations: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: core.NewMetrics(nil)},
		facts: store,
	}
	op := &resource.Operation{ID: "operation-1", WorkspaceID: 1, Spec: resource.OperationSpec{
		Task: resource.TaskSpec{Name: agentv1.CapabilitySystemFacts, Input: json.RawMessage(input), TimeoutSeconds: 10}}}
	host := &resource.Host{Metadata: resource.HostMetadata{ID: hostID, WorkspaceID: 1}}
	a.collectSSHTarget(context.Background(), resource.OperationKey{WorkspaceID: 1, ID: op.ID}, resource.Dispatch{Operation: op},
		sshFactsTarget{host: host, revision: &resource.AccessProfileRevision{}})
}

// A credential the Host echoes is masked in both the stored facts and the
// target's output.
func TestCollectedFactsAreStoredMasked(t *testing.T) {
	const credential = "ssh-test-password"
	store, executor := &factsStore{}, &scriptedExecutor{reply: factsReply("6.1 " + credential)}
	collect(t, store, executor, maskingConnector{credential: credential}, `{}`)
	if len(store.states) != 1 || store.states[0] != resource.TargetSucceeded || len(store.saved) != 1 {
		t.Fatalf("states = %v, saved = %d", store.states, len(store.saved))
	}
	if kept := store.saved[0].Kernel + store.results[0].Output; strings.Contains(kept, credential) {
		t.Fatalf("the credential was kept: %q", kept)
	}
	if len(executor.sent) != 1 || executor.sent[0].Privileged || string(executor.sent[0].Launch.Input) != `{}` {
		t.Fatalf("sent = %+v", executor.sent)
	}
}

func TestFactsCollectionFailures(t *testing.T) {
	zero, one := 0, 1
	for name, tc := range map[string]struct {
		executor scriptedExecutor
		input    string
		saveErr  error
		state    resource.TargetState
		class    resource.ErrorClass
		notSent  bool
	}{
		"caller input":    {input: `{"argv":["id"]}`, class: resource.ErrorClassInvalidInput, notSent: true},
		"bad checksum":    {executor: scriptedExecutor{ensureErr: resource.ErrExecutorChecksumMismatch}, class: resource.ErrorClassExecutorChecksumMismatch, notSent: true},
		"unreachable":     {executor: scriptedExecutor{ensureErr: resource.ErrSSHRefused}, class: resource.ErrorClassConnectionRefused, notSent: true},
		"unknown name":    {executor: scriptedExecutor{ensureErr: resource.ErrSSHNameNotResolved}, class: resource.ErrorClassHostNameNotResolved, notSent: true},
		"no reply":        {executor: scriptedExecutor{execErr: resource.ErrExecutorNoReply}, class: "executor_no_reply"},
		"authentication":  {executor: scriptedExecutor{execErr: resource.ErrSSHAuth}, class: resource.ErrorClassAuthenticationFailed},
		"refused request": {executor: scriptedExecutor{reply: agentv1.ExecReply{Refusal: &agentv1.ExecRefusal{Code: "replay"}}}, class: "executor_replay"},
		"timed out":       {executor: scriptedExecutor{reply: agentv1.ExecReply{TimedOut: true}}, state: resource.TargetTimedOut, class: resource.ErrorClassTimeout},
		"non-zero exit": {executor: scriptedExecutor{reply: agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &one}},
			class: resource.ErrorClassFactsCollectionFailed},
		"not facts": {executor: scriptedExecutor{reply: agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &zero, Output: json.RawMessage(`[]`)}},
			class: resource.ErrorClassInvalidFacts},
		"not stored": {executor: scriptedExecutor{reply: factsReply("6.1")}, saveErr: errors.New("disk full"), class: resource.ErrorClassFactsNotStored},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.input == "" {
				tc.input = `{}`
			}
			if tc.state == "" {
				tc.state = resource.TargetFailed
			}
			store := &factsStore{saveErr: tc.saveErr}
			collect(t, store, &tc.executor, maskingConnector{credential: "ssh-test-password"}, tc.input)
			if len(store.states) != 1 || store.states[0] != tc.state || store.results[0].ErrorClass != tc.class || len(store.saved) != 0 {
				t.Fatalf("states = %v, result = %+v, saved = %d", store.states, store.results, len(store.saved))
			}
			if tc.notSent != (len(tc.executor.sent) == 0) {
				t.Fatalf("sent = %d requests", len(tc.executor.sent))
			}
		})
	}
}

// A credential too long to mask keeps nothing the Host returned.
func TestFactsAreWithheldWhenTheCredentialCannotBeMasked(t *testing.T) {
	store, executor := &factsStore{}, &scriptedExecutor{reply: factsReply("6.1")}
	collect(t, store, executor, maskingConnector{credential: strings.Repeat("x", resource.MaxMaskedFormBytes+1)}, `{}`)
	if len(store.saved) != 0 || len(store.results) != 1 || store.results[0].ErrorClass != resource.ErrorClassInvalidFacts || store.results[0].Output != "" {
		t.Fatalf("results = %+v, saved = %d", store.results, len(store.saved))
	}
}
