package grpc_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

func (e *env) secretsRequest(a *agent) []byte {
	e.t.Helper()
	data, err := agentv1.Seal(a.key, agentv1.KindSecretsRequest, &agentv1.SecretsRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "req-secrets", AgentID: a.id, LeaseID: a.leaseID, CommandID: "cmd-1", SentAt: time.Now().UTC()})
	if err != nil {
		e.t.Fatal(err)
	}
	return data
}

func (e *env) renewStatus(a *agent) *status.Status {
	_, err := e.unary("Renew", a.openRequest(a.leaseID, time.Now().UTC()))
	return status.Convert(err)
}

// answers returns the status of every call that needs a live lease.
func (e *env) answers(a *agent) map[string]*status.Status {
	e.t.Helper()
	out := map[string]*status.Status{}
	for method, payload := range map[string][]byte{
		"SendResult": a.result(a.id, "op-1", a.key), "Secrets": e.secretsRequest(a),
	} {
		_, err := e.unary(method, payload)
		out[method] = status.Convert(err)
	}
	stream, cancel, err := e.open(a, a.leaseID, time.Now().UTC())
	if err == nil {
		defer cancel()
		_, err = recv(e.t, stream, 5*time.Second)
	}
	out["Commands"] = status.Convert(err)
	return out
}

// An agent gives up its lease when it is refused, so a database that is down
// must not look like a refusal, whoever asks.
func TestADatabaseThatIsDownIsNotARefusal(t *testing.T) {
	e := newEnv(t, nil)
	known := e.mustRegister(1, "one")
	unknown := &agent{id: "agent-ffffffffffffffff", leaseID: known.leaseID, key: seedKey(9)}
	forged := &agent{id: known.id, leaseID: known.leaseID, key: seedKey(9)}
	stream, cancel := e.mustOpen(known)
	defer cancel()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(e.logs.String(), "agent stream opened"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stream did not open")
		}
	}

	e.store.setDown(errors.New("dial tcp 10.1.2.3:5432: connection refused"))
	for name, a := range map[string]*agent{"enrolled": known, "unknown": unknown, "wrong key": forged} {
		answers := e.answers(a)
		answers["Renew"] = e.renewStatus(a)
		for method, got := range answers {
			if got.Code() != codes.Unavailable || strings.Contains(got.Message(), "10.1.2.3") {
				t.Errorf("%s of the %s agent = %v, want Unavailable without detail", method, name, got)
			}
		}
	}
	if _, err := recv(t, stream, 5*time.Second); code(err) != codes.Unavailable {
		t.Errorf("open stream = %v, want Unavailable", err)
	}

	e.store.setDown(nil)
	if got := e.renewStatus(known); got.Code() != codes.OK {
		t.Errorf("Renew after the database is back = %v", got)
	}
}

// Refusals still do not tell which check failed.
func TestRefusedAgentsAreAnsweredAlike(t *testing.T) {
	e := newEnv(t, nil)
	expired, revoked := e.mustRegister(1, "one"), e.mustRegister(2, "two")
	e.store.expireLease(expired.id)
	if err := e.store.RevokeAgent(t.Context(), revoked.id, time.Now()); err != nil {
		t.Fatal(err)
	}
	unknown := &agent{id: "agent-ffffffffffffffff", leaseID: expired.leaseID, key: seedKey(9)}
	for name, a := range map[string]*agent{"expired": expired, "revoked": revoked, "unknown": unknown} {
		for method, got := range e.answers(a) {
			if got.Code() != codes.Unauthenticated || got.Message() != "not authorized" {
				t.Errorf("%s of the %s agent = %v, want the common refusal", method, name, got)
			}
		}
	}
}
