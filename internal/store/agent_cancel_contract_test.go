package store_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// cancelQueue is the queue of one agent, on which tests of the cancel order
// (ADR-082, amendment of 2026-12-24) dispatch requests and cancel them.
type cancelQueue struct {
	t            *testing.T
	f            *fixture
	capabilities resource.CapabilityRepository
	rows         resource.AgentDeliveryRepository
	host         *resource.Host
	target       resource.OperationTargetSpec
	owner        int
	agentID      string
	now          time.Time
	n            int
}

func newCancelQueue(t *testing.T, f *fixture) *cancelQueue {
	t.Helper()
	ctx, ws, now := context.Background(), domain.DefaultWorkspaceID, time.Now().UTC()
	owner := f.member(t, "cancel-owner", domain.RoleOwner)
	profile, revision, err := resource.NewAccessProfile(ws, "cancel-agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(ws, 0, "cancel-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	return &cancelQueue{t: t, f: f, capabilities: f.stores.Operations.(resource.CapabilityRepository),
		rows: f.stores.Operations.(resource.AgentDeliveryRepository), host: host, owner: owner.ID, now: now,
		target: resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}}
}

// newAgent gives the queue a new agent, so a test starts with an empty queue.
func (q *cancelQueue) newAgent() {
	q.t.Helper()
	q.n++
	ctx := context.Background()
	secret, token, err := resource.NewEnrollmentToken("", 0, q.owner, q.now)
	if err != nil {
		q.t.Fatal(err)
	}
	token.HostID = string(q.host.Metadata.ID)
	if err := q.f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		q.t.Fatal(err)
	}
	seed := append(make([]byte, ed25519.SeedSize-1), byte(100+q.n))
	agent, err := q.f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: fmt.Sprintf("agent-cancel-%d", q.n), Hostname: "h",
		PublicKey: ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), LeaseID: "lease", LeaseExpiresAt: q.now.Add(time.Hour),
		RegisteredAt: time.Now().UTC(), LastSeenAt: q.now}, fmt.Sprintf("req-cancel-%d", q.n),
		resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret), Hostname: "h"})
	if err != nil {
		q.t.Fatal(err)
	}
	q.agentID = agent.ID
}

// request dispatches a request of a new Operation, created at after q.now.
func (q *cancelQueue) request(at time.Duration) resource.AgentCommand {
	q.t.Helper()
	q.n++
	ctx := context.Background()
	op, err := resource.NewOperation(domain.DefaultWorkspaceID, resource.ActorRef{UserID: q.owner}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{q.target},
		Task:    resource.TaskSpec{Name: "service.status", Input: json.RawMessage(`{"service":"nginx.service"}`), TimeoutSeconds: 30}}, q.now)
	if err != nil {
		q.t.Fatal(err)
	}
	if err := q.f.stores.Operations.CreateOperation(ctx, op); err != nil {
		q.t.Fatal(err)
	}
	expected := op.Revision
	if err := op.Start(q.now); err != nil {
		q.t.Fatal(err)
	}
	if err := q.f.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
		q.t.Fatal(err)
	}
	created := q.now.Add(at)
	c := resource.AgentCommand{CommandID: fmt.Sprintf("cmd-cancel-%04d", q.n), OperationID: op.ID, HostID: q.host.Metadata.ID,
		WorkspaceID: domain.DefaultWorkspaceID, AgentID: q.agentID, AgentOperationID: fmt.Sprintf("op-cancel-%04d", q.n),
		Type: resource.AgentCommandRequest, CreatedAt: created, ExpiresAt: created.Add(5 * time.Minute), ResultDueAt: created.Add(10 * time.Minute)}
	if err := q.capabilities.DispatchCapabilityTarget(ctx, c); err != nil {
		q.t.Fatal(err)
	}
	return c
}

// running is a request the agent has acknowledged.
func (q *cancelQueue) running(at time.Duration) resource.AgentCommand {
	q.t.Helper()
	c := q.request(at)
	q.delivered(c)
	return c
}

func (q *cancelQueue) delivered(c resource.AgentCommand) {
	q.t.Helper()
	if err := q.rows.MarkAgentCommandDelivered(context.Background(), c, q.now); err != nil {
		q.t.Fatal(err)
	}
}

// cancel cancels the Operation of request and returns the cancel command.
func (q *cancelQueue) cancel(request resource.AgentCommand, at time.Duration) resource.AgentCommand {
	q.t.Helper()
	ctx := context.Background()
	if n, err := q.capabilities.AddCancelCommands(ctx, request.WorkspaceID, request.OperationID, q.now.Add(at), 5*time.Minute); err != nil || n != 1 {
		q.t.Fatalf("cancel commands = %d, %v", n, err)
	}
	due, err := q.rows.ListDueAgentCommands(ctx, q.now.Add(max(at, 10*time.Second)), 1000)
	if err != nil {
		q.t.Fatal(err)
	}
	for _, c := range due {
		if c.Type == resource.AgentCommandCancel && c.AgentOperationID == request.AgentOperationID {
			return c
		}
	}
	q.t.Fatalf("the cancel of %s is not queued", request.AgentOperationID)
	return resource.AgentCommand{}
}

func (q *cancelQueue) claim(replica string, at time.Duration) string {
	q.t.Helper()
	now := q.now.Add(at)
	id, ok, err := q.rows.ClaimNextAgentCommand(context.Background(), q.agentID, replica, now, now.Add(resource.AgentAckTimeout))
	if err != nil {
		q.t.Fatal(err)
	}
	if !ok {
		return ""
	}
	return id
}

func (q *cancelQueue) expect(replica string, at time.Duration, want resource.AgentCommand, why string) {
	q.t.Helper()
	if got := q.claim(replica, at); got != want.CommandID {
		q.t.Fatalf("claimed %q, want %q (%s %s): %s", got, want.CommandID, want.Type, want.AgentOperationID, why)
	}
}

// unacknowledged records a send of a claimed command and frees it.
func (q *cancelQueue) unacknowledged(replica string, c resource.AgentCommand, at time.Duration) {
	q.t.Helper()
	if sent, err := q.rows.RecordAgentSend(context.Background(), c, q.now.Add(at)); err != nil || !sent {
		q.t.Fatalf("send %s = %v, %v", c.CommandID, sent, err)
	}
	q.release(replica, c)
}

func (q *cancelQueue) release(replica string, c resource.AgentCommand) {
	q.t.Helper()
	if err := q.rows.ReleaseAgentClaim(context.Background(), c.CommandID, replica); err != nil {
		q.t.Fatal(err)
	}
}

// testAgentCancelOrder: a cancel is not held back by commands of other
// Operations, and nothing else changes its place (ADR-082, amendment of
// 2026-12-24).
func testAgentCancelOrder(t *testing.T, f *fixture) {
	base := newCancelQueue(t, f)
	run := func(name string, test func(t *testing.T, q *cancelQueue)) {
		t.Run(name, func(t *testing.T) {
			outer := base.t
			base.t = t
			defer func() { base.t = outer }()
			base.newAgent()
			test(t, base)
		})
	}

	run("a cancel goes before older commands of other Operations", func(t *testing.T, q *cancelQueue) {
		b := q.running(0)
		a := q.request(time.Second)
		later := q.request(2 * time.Second)
		ack := resource.AgentCommand{CommandID: "cmd-cancel-ack", AgentID: q.agentID, AgentOperationID: "op-other",
			Type: resource.AgentCommandResultAck, CreatedAt: q.now.Add(3 * time.Second), ExpiresAt: q.now.Add(5 * time.Minute)}
		if err := q.rows.AddResultAck(context.Background(), ack); err != nil {
			t.Fatal(err)
		}
		q.expect("r1", 4*time.Second, a, "the oldest first")
		q.unacknowledged("r1", a, 4*time.Second)
		cancel := q.cancel(b, 5*time.Second)
		q.expect("r1", 5*time.Second, cancel, "a cancel is not held back")
		q.delivered(cancel)
		// A delivered command holds nothing back, and the others keep order.
		for _, c := range []resource.AgentCommand{a, later, ack} {
			q.expect("r1", 5*time.Second, c, "creation order after the cancel")
			q.delivered(c)
		}
		if id := q.claim("r1", 5*time.Second); id != "" {
			t.Fatalf("claimed %q from an empty queue", id)
		}
	})

	run("a cancel never overtakes its own request", func(t *testing.T, q *cancelQueue) {
		a, b := q.request(0), q.request(time.Second)
		cancel := q.cancel(b, -time.Minute) // a clock that runs behind
		if !cancel.ExpiresAt.After(b.ExpiresAt) || !cancel.CreatedAt.After(b.CreatedAt) {
			t.Fatalf("the cancel lives %s to %s, its request %s to %s", cancel.CreatedAt, cancel.ExpiresAt, b.CreatedAt, b.ExpiresAt)
		}
		q.expect("r1", 2*time.Second, a, "the cancel waits for its request, which waits its turn")
		q.unacknowledged("r1", a, 2*time.Second)
		q.expect("r1", 2*time.Second, a, "the request keeps its place too")
		q.delivered(a)
		q.expect("r1", 2*time.Second, b, "the request before its cancel")
		q.unacknowledged("r1", b, 2*time.Second)
		q.expect("r1", 2*time.Second, b, "the request is not acknowledged yet")
		q.delivered(b)
		q.expect("r1", 2*time.Second, cancel, "the cancel after its request")
	})

	// Another replica's clock may still see an expired request as valid.
	run("a cancel waits until its expired request is settled", func(t *testing.T, q *cancelQueue) {
		b := q.request(0)
		cancel := q.cancel(b, time.Minute)
		at := 5*time.Minute + time.Second
		if id := q.claim("r1", at); id != "" {
			t.Fatalf("claimed %q while the request is not settled", id)
		}
		if settled, err := q.capabilities.SettleAgentCommand(context.Background(), b, resource.AgentCommandExpired); err != nil || !settled {
			t.Fatalf("settle = %v, %v", settled, err)
		}
		q.expect("r1", at, cancel, "the request is settled")
	})

	run("unacknowledged cancels take turns and keep the send cap", func(t *testing.T, q *cancelQueue) {
		b, c := q.running(0), q.running(time.Second)
		a := q.request(2 * time.Second)
		first, second := q.cancel(b, 3*time.Second), q.cancel(c, 4*time.Second)
		for range resource.MaxAgentSends {
			for _, cancel := range []resource.AgentCommand{first, second} {
				q.expect("r1", 5*time.Second, cancel, "the cancel with the fewest sends")
				q.unacknowledged("r1", cancel, 5*time.Second)
			}
		}
		unsettled, err := q.capabilities.ListUnsettledAgentCommands(context.Background(), q.now.Add(time.Minute), 1000)
		if err != nil {
			t.Fatal(err)
		}
		given := 0
		for _, u := range unsettled {
			if u.AgentID != q.agentID || u.Type != resource.AgentCommandCancel {
				continue
			}
			given++
			if settled, err := q.capabilities.SettleAgentCommand(context.Background(), u, resource.AgentCommandUndeliverable); err != nil || !settled {
				t.Fatalf("settle = %v, %v", settled, err)
			}
		}
		if given != 2 {
			t.Fatalf("%d cancels are out of sends, want 2", given)
		}
		q.expect("r1", time.Minute, a, "cancels that are given up hold nothing back")
	})

	run("one command is in flight across replicas", func(t *testing.T, q *cancelQueue) {
		b := q.running(0)
		a := q.request(time.Second)
		q.expect("r1", 2*time.Second, a, "the oldest first")
		cancel := q.cancel(b, 3*time.Second)
		if id := q.claim("r2", 3*time.Second); id != "" {
			t.Fatalf("a second replica claimed %q while a command is in flight", id)
		}
		q.release("r1", a)
		q.expect("r2", 3*time.Second, cancel, "the claim was released")
		if id := q.claim("r1", 4*time.Second); id != "" {
			t.Fatalf("claimed %q while the cancel is in flight", id)
		}
		q.expect("r1", 3*time.Second+resource.AgentAckTimeout, cancel, "the claim lapsed")
	})

	// Replicas that see different heads must not both succeed.
	run("a cancel queued during a claim puts no second command in flight", func(t *testing.T, q *cancelQueue) {
		ctx := context.Background()
		at := q.now.Add(time.Minute)
		q.request(0)
		for round := range 25 {
			b := q.running(time.Second)
			var mu sync.Mutex
			claimed := map[string]string{} // by replica
			var wg sync.WaitGroup
			start := make(chan struct{})
			for r := range 6 {
				wg.Go(func() {
					<-start
					replica := fmt.Sprintf("r%d", r)
					id, ok, err := q.rows.ClaimNextAgentCommand(ctx, q.agentID, replica, at, at.Add(resource.AgentAckTimeout))
					if err != nil {
						t.Errorf("claim: %v", err)
					}
					if ok {
						mu.Lock()
						claimed[replica] = id
						mu.Unlock()
					}
				})
			}
			wg.Go(func() {
				<-start
				if _, err := q.capabilities.AddCancelCommands(ctx, b.WorkspaceID, b.OperationID, q.now, 5*time.Minute); err != nil {
					t.Errorf("cancel: %v", err)
				}
			})
			close(start)
			wg.Wait()
			if len(claimed) != 1 {
				t.Fatalf("round %d: commands in flight = %v, want one", round, claimed)
			}
			for replica, id := range claimed {
				q.release(replica, resource.AgentCommand{CommandID: id})
			}
			// Take this round's cancel off the queue.
			id := q.claim("r0", time.Minute)
			c, err := q.rows.GetQueuedAgentCommand(ctx, q.agentID, id)
			if err != nil || c.Type != resource.AgentCommandCancel {
				t.Fatalf("next command = %+v, %v; want the cancel", c, err)
			}
			q.delivered(c)
		}
	})
}
