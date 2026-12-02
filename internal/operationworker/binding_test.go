package operationworker_test

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// enrol registers the agent with the given key seed for the host through the
// real agent store, which binds it (ADR-069 section 2). The bindings the
// worker reads then come from the store.
func (e *capabilityEnv) enrol(host *resource.Host, seed byte) agentgateway.Agent {
	e.t.Helper()
	now := time.Now().UTC()
	e.enrolments++
	if e.enrolments == 1 {
		// Enrolment tokens name their creator.
		if _, err := e.stores.Users.CreateUser(e.ctx, "binding-owner", "owner@example.test", "hash"); err != nil {
			e.t.Fatal(err)
		}
	}
	secret, token, err := agentgateway.NewEnrollmentToken("", 0, 1, now)
	if err != nil {
		e.t.Fatal(err)
	}
	token.HostID = string(host.Metadata.ID)
	if err := e.stores.Agents.CreateEnrollmentToken(e.ctx, token); err != nil {
		e.t.Fatal(err)
	}
	pub := ed25519.NewKeyFromSeed(append(make([]byte, ed25519.SeedSize-1), seed)).Public().(ed25519.PublicKey)
	agent, err := e.stores.Agents.RegisterAgent(e.ctx, agentgateway.Agent{ID: fmt.Sprintf("agent-%d", seed), Hostname: "h", PublicKey: pub,
		LeaseID: "lease", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}, fmt.Sprintf("req-%d", e.enrolments),
		agentgateway.Enrollment{TokenHash: agentgateway.HashEnrollmentToken(secret), Hostname: "h"})
	if err != nil {
		e.t.Fatal(err)
	}
	return agent
}

// storeBindings reads bindings from the agent store.
type storeBindings struct{ e *capabilityEnv }

func (b storeBindings) HostAgent(ctx context.Context, workspaceID int, hostID string) (*agentgateway.Agent, error) {
	return b.e.stores.Agents.HostAgent(ctx, workspaceID, hostID)
}

func TestResultAfterTheBindingChangedIsRefused(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*capabilityEnv, *resource.Host, agentgateway.Agent){
		"rebound":           func(e *capabilityEnv, h *resource.Host, _ agentgateway.Agent) { e.enrol(h, 2) },
		"same key enrolled": func(e *capabilityEnv, h *resource.Host, _ agentgateway.Agent) { e.enrol(h, 1) },
		"revoked": func(e *capabilityEnv, _ *resource.Host, a agentgateway.Agent) {
			if err := e.stores.Agents.RevokeAgent(e.ctx, a.ID, time.Now()); err != nil {
				e.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCapabilityEnv(t)
			e.storeBound = true
			host := e.host("web", "")
			agent := e.enrol(host, 1)
			id := e.submitNamed(agentv1.CapabilitySystemFacts, host)
			e.start()
			cmd := e.waitRequests(1)[0]
			change(e, host, agent)

			// nil: the gateway acknowledges, so the agent stops resending.
			if err := e.result(cmd, agentv1.StatusSucceeded, "", factsOutput(time.Now(), "6.12")); err != nil {
				t.Fatalf("stale result = %v", err)
			}
			got := target(e.waitTerminal(id), host)
			if got.State != resource.TargetInterrupted || errorClass(got) != resource.ErrorClassStaleAssignment || got.Result.Output != "" {
				t.Fatalf("target %+v %+v", got, got.Result)
			}
			facts := e.stores.Operations.(resource.HostFactsRepository)
			if stored, err := facts.GetHostFacts(e.ctx, 1, host.Metadata.ID); err == nil {
				t.Fatalf("facts of a stale result were stored: %+v", stored)
			}
		})
	}
}

func TestResultUnderTheCurrentBindingIsStored(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	e.storeBound = true
	host := e.host("web", "")
	e.enrol(host, 1)
	id := e.submitNamed(agentv1.CapabilitySystemFacts, host)
	e.start()
	if err := e.result(e.waitRequests(1)[0], agentv1.StatusSucceeded, "", factsOutput(time.Now(), "6.12")); err != nil {
		t.Fatal(err)
	}
	if got := target(e.waitTerminal(id), host); got.State != resource.TargetSucceeded || got.Result.Output == "" {
		t.Fatalf("target %+v %+v", got, got.Result)
	}
	if _, err := e.stores.Operations.(resource.HostFactsRepository).GetHostFacts(e.ctx, 1, host.Metadata.ID); err != nil {
		t.Fatalf("facts were not stored: %v", err)
	}
}

func TestSupersededRequestIsNotPublished(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	e.storeBound = true
	host := e.host("web", "")
	e.enrol(host, 1)
	e.agents.down = true // dispatched, but every publish is refused
	id := e.submit(30, host)
	e.start()
	// Rebind between publish attempts: the next one is a backoff away.
	e.waitFor("a refused publish", func() bool {
		var attempts int
		err := e.stores.DB.QueryRowContext(e.ctx, `SELECT attempts FROM operation_agent_commands`).Scan(&attempts)
		return err == nil && attempts > 0
	})
	e.enrol(host, 2)
	e.agents.setDown(false)
	if got := target(e.waitTerminal(id), host); got.State != resource.TargetFailed || errorClass(got) != "assignment_superseded" {
		t.Fatalf("target %+v %+v", got, got.Result)
	}
	if got := e.agents.published(agentv1.CommandOperationRequest); len(got) != 0 {
		t.Fatalf("a superseded request was published: %+v", got)
	}
}

// Restart before the publish: the next worker publishes the stored command.
func TestRestartBeforePublishPublishesTheCommand(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	e.storeBound = true
	host := e.host("web", "")
	e.enrol(host, 1)
	e.agents.down = true
	id := e.submit(30, host)
	e.start()
	e.waitFor("a dispatched target", func() bool { return target(e.op(id), host).State == resource.TargetRunning })
	e.stop()
	e.agents.setDown(false)
	e.start()
	if err := e.result(e.waitRequests(1)[0], agentv1.StatusSucceeded, "", `{}`); err != nil {
		t.Fatal(err)
	}
	if op := e.waitTerminal(id); op.Status.State != resource.OperationSucceeded {
		t.Fatalf("operation %s %v", op.Status.State, targetStates(op))
	}
}

// Restart after the publish but before it was marked: the command is sent
// again with the same ID, which JetStream and the agent's ledger drop.
func TestRestartBeforePublishMarkResendsTheSameCommand(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	e.storeBound = true
	host := e.host("web", "")
	e.enrol(host, 1)
	id := e.submit(30, host)
	e.start()
	first := e.waitRequests(1)[0]
	e.stop()
	if _, err := e.stores.DB.ExecContext(e.ctx, `UPDATE operation_agent_commands SET state = 'pending', published_at_ns = 0`); err != nil {
		t.Fatal(err)
	}
	e.start()
	again := e.waitRequests(2)[1]
	if again.CommandID != first.CommandID || again.OperationID != first.OperationID {
		t.Fatalf("resent %+v, first %+v", again, first)
	}
	if err := e.result(again, agentv1.StatusSucceeded, "", `{}`); err != nil {
		t.Fatal(err)
	}
	if op := e.waitTerminal(id); op.Status.State != resource.OperationSucceeded {
		t.Fatalf("operation %s %v", op.Status.State, targetStates(op))
	}
}

// Restart before the acknowledgement: the agent sends the result again, and
// it is acknowledged without changing the target, even after a rebind.
func TestResultResentAfterRestartIsAcknowledged(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	e.storeBound = true
	host := e.host("web", "")
	e.enrol(host, 1)
	id := e.submit(30, host)
	e.start()
	cmd := e.waitRequests(1)[0]
	if err := e.result(cmd, agentv1.StatusSucceeded, "", `{"active":true}`); err != nil {
		t.Fatal(err)
	}
	e.waitTerminal(id)
	e.stop()
	e.start()
	e.enrol(host, 2)
	if err := e.result(cmd, agentv1.StatusSucceeded, "", `{"active":true}`); err != nil {
		t.Fatalf("resent result = %v", err)
	}
	if got := target(e.op(id), host); got.State != resource.TargetSucceeded || got.Result.Output != `{"active":true}` {
		t.Fatalf("a resent result changed the target: %+v", got)
	}
}
