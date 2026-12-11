package agentgateway_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const gatewaySecretValue = "gateway-secret-value-never-stored"

// fakeCommandSecrets binds a marker into the input and answers with the value.
type fakeCommandSecrets struct {
	deny  bool
	asked int
}

func (f *fakeCommandSecrets) Input(context.Context, *resource.Operation, resource.ID) (json.RawMessage, bool, error) {
	if f.deny {
		return nil, false, nil
	}
	return json.RawMessage(`{"bound":true}`), true, nil
}

func (f *fakeCommandSecrets) Values(context.Context, *resource.Operation, resource.ID) ([]byte, error) {
	f.asked++
	if f.deny {
		return nil, agentgateway.ErrNotAuthorized
	}
	return []byte(`{"value":"` + gatewaySecretValue + `"}`), nil
}

// secretsCall is one request; the zero change leaves it valid.
type secretsCall struct {
	signer  ed25519.PrivateKey
	request agentv1.SecretsRequest
	cert    agentgateway.ClientCert
}

// The values go only to the agent that holds the command, over its live lease
// and client certificate, whichever engine delivered the command (ADR-079 §3).
func TestSecretsAreGivenOnlyForAHeldCommand(t *testing.T) {
	for name, install := range engines {
		t.Run(name, func(t *testing.T) {
			i := install(t)
			values := &fakeCommandSecrets{}
			i.secrets = values
			r := i.start(options{})
			var agentID, otherID string
			var key, otherKey ed25519.PrivateKey
			_, command := i.request(r, func(hostID string) string {
				agentID = i.register(r, i.hostToken(r, hostID))
				key = seedKey(byte(10 + i.agents))
				return agentID
			})
			otherID = i.register(r, contractToken)
			otherKey = seedKey(byte(10 + i.agents))
			sent := expect(t, r, agentID, command.CommandID)
			if string(sent.command.Input) != `{"bound":true}` {
				t.Fatalf("signed input = %s", sent.command.Input)
			}
			sent.delivery.Ack()

			// A replica that did not send the command answers too.
			other := i.start(options{})
			ctx := context.Background()
			lease := func(id string) string {
				agent, err := r.stores.Agents.GetAgent(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				return agent.LeaseID
			}
			ask := func(gateway *agentgateway.Gateway, change func(*secretsCall)) ([]byte, error) {
				call := secretsCall{signer: key, request: agentv1.SecretsRequest{ProtocolVersion: agentv1.ProtocolVersion,
					RequestID: "secrets-1", AgentID: agentID, LeaseID: lease(agentID), CommandID: command.CommandID, SentAt: time.Now().UTC()},
					cert: agentgateway.ClientCert{Presented: true, Key: key.Public().(ed25519.PublicKey)}}
				change(&call)
				payload, err := agentv1.Seal(call.signer, agentv1.KindSecretsRequest, &call.request)
				if err != nil {
					t.Fatal(err)
				}
				return gateway.Secrets(ctx, payload, call.cert, nil)
			}

			for gatewayName, gateway := range map[string]*agentgateway.Gateway{"sender": r.gateway, "other replica": other.gateway} {
				out, err := ask(gateway, func(*secretsCall) {})
				if err != nil {
					t.Fatalf("%s: %v", gatewayName, err)
				}
				var response agentv1.SecretsResponse
				if err := agentv1.Open(seedKey(1).Public().(ed25519.PublicKey), agentv1.KindSecretsResponse, out,
					agentv1.MaxResultMessageBytes, &response); err != nil {
					t.Fatalf("%s: response does not verify: %v", gatewayName, err)
				}
				if response.AgentID != agentID || response.CommandID != command.CommandID || response.RequestID != "secrets-1" ||
					!strings.Contains(string(response.Secrets), gatewaySecretValue) {
					t.Fatalf("%s: response = %+v", gatewayName, response)
				}
			}

			asked := values.asked
			for refusal, change := range map[string]func(*secretsCall){
				"no certificate": func(c *secretsCall) { c.cert = agentgateway.ClientCert{} },
				"another key's certificate": func(c *secretsCall) {
					c.cert.Key = otherKey.Public().(ed25519.PublicKey)
				},
				"another signer":  func(c *secretsCall) { c.signer = otherKey },
				"an old lease":    func(c *secretsCall) { c.request.LeaseID = "lease-old" },
				"a stale request": func(c *secretsCall) { c.request.SentAt = time.Now().Add(-time.Hour) },
				"another command": func(c *secretsCall) { c.request.CommandID = "cmd-unknown-0001" },
				"another agent": func(c *secretsCall) {
					c.signer, c.request.AgentID, c.request.LeaseID = otherKey, otherID, lease(otherID)
					c.cert.Key = otherKey.Public().(ed25519.PublicKey)
				},
			} {
				if out, err := ask(r.gateway, change); out != nil || !errors.Is(err, agentgateway.ErrNotAuthorized) {
					t.Errorf("%s = %d bytes, %v", refusal, len(out), err)
				}
			}
			if values.asked != asked {
				t.Errorf("a refused request read %d values", values.asked-asked)
			}

			// No stored row holds the value.
			row, err := r.rows.GetAgentCommand(ctx, agentID, command.CommandID)
			if err != nil {
				t.Fatal(err)
			}
			op, err := r.stores.Operations.GetOperation(ctx, 1, command.OperationID)
			if err != nil {
				t.Fatal(err)
			}
			if stored := fmt.Sprintf("%+v %s", row, op.Spec.Task.Input); strings.Contains(stored, gatewaySecretValue) {
				t.Fatalf("stored: %s", stored)
			}

			// A target that is no longer running gets nothing.
			if _, err := r.stores.Operations.(resource.CapabilityRepository).StoreAgentResult(ctx, resource.StoreAgentResultCommand{
				Command: row,
				State:   resource.TargetFailed,
				Result:  &resource.TargetResult{ErrorClass: "failed"},
			}); err != nil {
				t.Fatal(err)
			}
			if out, err := ask(r.gateway, func(*secretsCall) {}); out != nil || !errors.Is(err, agentgateway.ErrNotAuthorized) {
				t.Errorf("finished target = %d bytes, %v", len(out), err)
			}
		})
	}
}

// A command the Host may not receive is not sent at all.
func TestDeniedSecretsSendNothing(t *testing.T) {
	i := sqliteInstallation(t, engines["database/sqlite"](t).engine)
	i.secrets = &fakeCommandSecrets{deny: true}
	r := i.start(options{})
	var agentID string
	i.request(r, func(hostID string) string {
		agentID = i.register(r, i.hostToken(r, hostID))
		return agentID
	})
	none(t, r, agentID)
}
