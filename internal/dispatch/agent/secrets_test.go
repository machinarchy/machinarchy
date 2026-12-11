package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

const testSecretValue = "agent-test-secret-value"

type stubSecrets struct{ resolveErr, authorizeErr, auditErr error }

func (s stubSecrets) Resolve(context.Context, secrets.ResolutionRequest) ([]byte, error) {
	if s.resolveErr != nil {
		return nil, s.resolveErr
	}
	return []byte(testSecretValue), nil
}

func (s stubSecrets) AuthorizeSecretResolution(context.Context, secrets.ResolutionRequest) error {
	return s.authorizeErr
}

func (s stubSecrets) AuditSecretResolution(context.Context, resource.AuditSecretResolutionCommand) error {
	return s.auditErr
}

func commandSecrets(t *testing.T, stub stubSecrets) *CommandSecrets {
	t.Helper()
	c, err := NewCommandSecrets(stub, stub, stub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func secretOperation() *resource.Operation {
	return &resource.Operation{ID: "operation-1", WorkspaceID: 1, Spec: resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: "host-1"}},
		Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: configInput(agentv1.TaskConfigObserve,
			`"contentFrom":{"secret":{"id":"3f1c2b9a-1111-4222-8333-444455556666","version":1}}`)},
	}}
}

// The signed input binds the value without holding it; the value is only in
// what the agent asks for.
func TestSecretValuesTravelApartFromTheInput(t *testing.T) {
	c, op := commandSecrets(t, stubSecrets{}), secretOperation()
	input, ok, err := c.Input(context.Background(), op, "host-1")
	if err != nil || !ok || bytes.Contains(input, []byte(testSecretValue)) || bytes.Equal(input, op.Spec.Task.Input) {
		t.Fatalf("input = %s, %v, %v", input, ok, err)
	}
	values, err := c.Values(context.Background(), op, "host-1")
	if err != nil || len(values) == 0 || bytes.Equal(values, make([]byte, len(values))) {
		t.Fatalf("values were not returned, or were wiped: %d bytes, %v", len(values), err)
	}
}

func TestSecretsAreNotSentWhenRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		stub      stubSecrets
		host      resource.ID
		inputErr  bool // the command is offered again
		valuesErr error
	}{
		"denied":            {stub: stubSecrets{resolveErr: secrets.ErrUnauthorized}, host: "host-1", valuesErr: resource.ErrAgentNotAuthorized},
		"not a target":      {host: "host-2", valuesErr: resource.ErrAgentNotAuthorized},
		"audit unavailable": {stub: stubSecrets{auditErr: errors.New("down")}, host: "host-1", inputErr: true, valuesErr: resource.ErrSecretValuesUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			c, op := commandSecrets(t, tc.stub), secretOperation()
			input, ok, err := c.Input(context.Background(), op, tc.host)
			if input != nil || ok || (err != nil) != tc.inputErr {
				t.Fatalf("input = %s, %v, %v", input, ok, err)
			}
			values, err := c.Values(context.Background(), op, tc.host)
			if values != nil || !errors.Is(err, tc.valuesErr) {
				t.Fatalf("values = %d bytes, %v, want %v", len(values), err, tc.valuesErr)
			}
		})
	}
}

// A value that cannot be read is left out: there are no values to hand over.
func TestUnreadableSecretHasNoValues(t *testing.T) {
	c := commandSecrets(t, stubSecrets{resolveErr: secrets.ErrNotFound})
	if _, err := c.Values(context.Background(), secretOperation(), "host-1"); !errors.Is(err, resource.ErrSecretValuesUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestSecretCheckBeforeEnqueue(t *testing.T) {
	op := secretOperation()
	for name, tc := range map[string]struct {
		secrets *CommandSecrets
		host    resource.ID
		want    resource.ErrorClass
	}{
		"allowed":      {secrets: commandSecrets(t, stubSecrets{}), host: "host-1"},
		"denied":       {secrets: commandSecrets(t, stubSecrets{authorizeErr: secrets.ErrUnauthorized}), host: "host-1", want: resource.ErrorClassSecretDenied},
		"not a target": {secrets: commandSecrets(t, stubSecrets{}), host: "host-2", want: resource.ErrorClassSecretDenied},
		"not set up":   {host: "host-1", want: resource.ErrorClassSecretUnavailable},
	} {
		if got := tc.secrets.check(context.Background(), op, tc.host); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestNewCommandSecretsRequiresDependencies(t *testing.T) {
	if _, err := NewCommandSecrets(nil, nil, nil, nil); err == nil {
		t.Fatal("built without dependencies")
	}
}
