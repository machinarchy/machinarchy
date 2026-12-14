package store_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ADR-057: per-host enrolment binds agents to hosts;
// capability Operations persist their kind; dispatch, relay states, result
// lookup, overdue detection and cancel commands work on both engines.
func testCapabilityOperations(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID // agents and enrolment tokens live in the default workspace
	owner := f.member(t, "capability-owner", domain.RoleOwner)
	now := time.Now().UTC()

	profile, revision, err := resource.NewAccessProfile(ws, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resource.NewAccessProfile(ws, "bad", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true,
		Username: "root"}, owner.ID, now); err == nil {
		t.Fatal("an agent profile with a username was accepted")
	}
	var hosts []*resource.Host
	for i := range 2 {
		host, err := resource.NewHost(ws, 0, fmt.Sprintf("agent-host-%d", i), nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, host)
	}

	// Enrolment with a per-host token binds the agent to that host.
	enrol := func(host *resource.Host, seed byte, request string) resource.Agent {
		t.Helper()
		secret, token, err := resource.NewEnrollmentToken("", 0, owner.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		token.HostID = string(host.Metadata.ID)
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
			t.Fatal(err)
		}
		pub := ed25519.NewKeyFromSeed(append(make([]byte, ed25519.SeedSize-1), seed)).Public().(ed25519.PublicKey)
		agent, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: fmt.Sprintf("agent-%d", seed), Hostname: "h", PublicKey: pub,
			LeaseID: "lease", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: time.Now().UTC(), LastSeenAt: now}, request,
			resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret), Hostname: "h"})
		if err != nil {
			t.Fatal(err)
		}
		// The registration answers with the Host resource the agent is bound
		// to; the gateway hands it to the agent as its HostID.
		if agent.BoundHostID != string(host.Metadata.ID) {
			t.Fatalf("registered agent bound to %q, want %q", agent.BoundHostID, host.Metadata.ID)
		}
		return agent
	}
	if _, err := f.stores.Agents.HostAgent(ctx, ws, string(hosts[0].Metadata.ID)); !errors.Is(err, resource.ErrHostNotBound) {
		t.Fatalf("unbound host = %v", err)
	}
	// Binding and revocation queue the host for reconciliation, so its Ready
	// condition follows at once instead of at the next resync (F17-04).
	hostEvents := func(host *resource.Host) int {
		t.Helper()
		var n int
		if err := f.raw(t).QueryRowContext(ctx, f.pick(`SELECT count(*) FROM outbox_events e JOIN outbox_deliveries d ON d.event_id = e.event_id
			WHERE e.subject_id = ? AND d.consumer_group = 'control-manager'`, `SELECT count(*) FROM outbox_events e JOIN outbox_deliveries d ON d.event_id = e.event_id
			WHERE e.subject_id = $1 AND d.consumer_group = 'control-manager'`), string(host.Metadata.ID)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	beforeBind := hostEvents(hosts[1])
	first := enrol(hosts[0], 1, "req-1")
	second := enrol(hosts[1], 2, "req-2")
	if got := hostEvents(hosts[1]); got != beforeBind+1 {
		t.Fatalf("binding queued %d reconcile events for the host, want 1", got-beforeBind)
	}
	if bound, err := f.stores.Agents.HostAgent(ctx, ws, string(hosts[0].Metadata.ID)); err != nil || bound.ID != first.ID {
		t.Fatalf("host 0 bound to %+v, %v", bound, err)
	}
	// Replacing the machine: a new agent enrolled for host 0 takes it over.
	replacement := enrol(hosts[0], 3, "req-3")
	if bound, err := f.stores.Agents.HostAgent(ctx, ws, string(hosts[0].Metadata.ID)); err != nil || bound.ID != replacement.ID {
		t.Fatalf("after re-enrolment host 0 bound to %+v, %v", bound, err)
	}
	// A revoked agent no longer serves its host.
	beforeRevoke := hostEvents(hosts[1])
	if err := f.stores.Agents.RevokeAgent(ctx, second.ID, now); err != nil {
		t.Fatal(err)
	}
	if got := hostEvents(hosts[1]); got != beforeRevoke+1 {
		t.Fatalf("revoking the agent queued %d reconcile events for its host, want 1", got-beforeRevoke)
	}
	if _, err := f.stores.Agents.HostAgent(ctx, ws, string(hosts[1].Metadata.ID)); !errors.Is(err, resource.ErrHostNotBound) {
		t.Fatalf("host of a revoked agent = %v", err)
	}
	// A token for a host that does not exist is refused.
	_, ghost, _ := resource.NewEnrollmentToken("", 0, owner.ID, now)
	ghost.HostID = "00000000-0000-4000-8000-000000000000"
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, ghost); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("token for an unknown host = %v", err)
	}

	// A capability Operation round-trips with its kind and spec.
	var targets []resource.OperationTargetSpec
	for _, host := range hosts {
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision})
	}
	op, err := resource.NewOperation(ws, resource.ActorRef{UserID: owner.ID}, resource.OperationSpec{Targets: targets,
		Task: resource.TaskSpec{Name: "service.status", Input: json.RawMessage(`{"service":"nginx.service"}`), TimeoutSeconds: 30}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	capabilities := f.stores.Operations.(resource.CapabilityRepository)
	command := resource.AgentCommand{CommandID: "cmd-aaaa", OperationID: op.ID, HostID: hosts[0].Metadata.ID, WorkspaceID: ws,
		AgentID: replacement.ID, AgentOperationID: "op-aaaa", Type: resource.AgentCommandRequest, CreatedAt: now,
		ExpiresAt: now.Add(5 * time.Minute), ResultDueAt: now.Add(10 * time.Minute)}
	if err := capabilities.DispatchCapabilityTarget(ctx, command); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("dispatch on a queued Operation = %v, want ErrOperationFinished", err)
	}
	expected := op.Revision
	if err := op.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
		t.Fatal(err)
	}
	if err := capabilities.DispatchCapabilityTarget(ctx, command); err != nil {
		t.Fatal(err)
	}
	if err := capabilities.DispatchCapabilityTarget(ctx, command); err == nil {
		t.Fatal("a target was dispatched twice")
	}
	stored, err := f.stores.Operations.GetOperation(ctx, ws, op.ID)
	if err != nil || stored.Spec.Task.Name != "service.status" || string(stored.Spec.Task.Input) != `{"service":"nginx.service"}` ||
		stored.Status.Targets[0].State != resource.TargetRunning || stored.Status.Targets[1].State != resource.TargetPending {
		t.Fatalf("stored capability Operation = %+v, %v", stored, err)
	}

	testAgentQueue(t, capabilities, command)

	// The target's result, once stored, ends it: no longer overdue.
	if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: ws,
		OperationID: op.ID,
		HostID:      hosts[0].Metadata.ID,
		State:       resource.TargetSucceeded,
		Result:      &resource.TargetResult{Output: `{"active_state":"active"}`},
	}); err != nil {
		t.Fatal(err)
	}
	if overdue, _ := capabilities.ListOverdueCapabilityTargets(ctx, now.Add(11*time.Minute), 10); len(overdue) != 0 {
		t.Fatalf("a finished target is overdue: %+v", overdue)
	}

	testBindingEpoch(t, f, capabilities, command, enrol(hosts[1], 4, "req-4"), hosts[1], enrol)
}

// testAgentQueue checks the command queue of one agent (ADR-082) on request, a
// dispatched command: order, claims, the send cap, settling, acknowledgements.
// It leaves the request undeliverable and the cancel delivered.
func testAgentQueue(t *testing.T, capabilities resource.CapabilityRepository, request resource.AgentCommand) {
	t.Helper()
	ctx := context.Background()
	rows := capabilities.(resource.AgentDeliveryRepository)
	agentID, now := request.AgentID, request.CreatedAt
	var woken []string
	rows.OnAgentCommandQueued(func(id string) { woken = append(woken, id) })
	defer rows.OnAgentCommandQueued(func(string) {})

	// Cancel adds one cancel command per running dispatched target, once, and
	// never ahead of its request, even from a clock that runs behind.
	behind := now.Add(-time.Minute)
	if n, err := capabilities.AddCancelCommands(ctx, request.WorkspaceID, request.OperationID, behind, 5*time.Minute); err != nil || n != 1 {
		t.Fatalf("cancel commands = %d, %v", n, err)
	}
	if n, _ := capabilities.AddCancelCommands(ctx, request.WorkspaceID, request.OperationID, behind, 5*time.Minute); n != 0 {
		t.Fatalf("cancel commands added again: %d", n)
	}
	if len(woken) != 1 || woken[0] != agentID {
		t.Fatalf("queued notifications = %v, want one for the agent", woken)
	}
	due, err := rows.ListDueAgentCommands(ctx, now, 10)
	if err != nil || len(due) != 2 || due[0].CommandID != request.CommandID || due[1].Type != resource.AgentCommandCancel ||
		due[1].AgentOperationID != request.AgentOperationID {
		t.Fatalf("due commands = %+v, %v; want the request, then its cancel", due, err)
	}
	head, cancel := due[0], due[1]

	// A head waiting for a retry holds back the rest.
	if err := rows.RetryAgentCommand(ctx, head, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if due, _ := rows.ListDueAgentCommands(ctx, now, 10); len(due) != 0 {
		t.Fatalf("listed past a head that is due later: %+v", due)
	}
	if due, _ := rows.ListDueAgentCommands(ctx, now.Add(2*time.Minute), 10); len(due) != 2 {
		t.Fatalf("due after the backoff = %+v", due)
	}

	if got, err := rows.AgentsWithQueuedCommands(ctx, []string{"agent-none", agentID}, now); err != nil || len(got) != 1 || got[0] != agentID {
		t.Fatalf("agents with queued commands = %v, %v", got, err)
	}
	if _, err := rows.GetQueuedAgentCommand(ctx, "agent-none", head.CommandID); !errors.Is(err, resource.ErrAgentCommandNotFound) {
		t.Fatalf("another agent read the command: %v", err)
	}
	if _, ok, err := rows.ClaimNextAgentCommand(ctx, "agent-none", "r1", now, now.Add(time.Minute)); ok || err != nil {
		t.Fatalf("another agent claimed from the queue: %v, %v", ok, err)
	}

	// Only the head is claimed, by one replica at a time.
	claim := func(replica string, at time.Time) (string, bool) {
		t.Helper()
		id, ok, err := rows.ClaimNextAgentCommand(ctx, agentID, replica, at, at.Add(resource.AgentAckTimeout))
		if err != nil {
			t.Fatal(err)
		}
		return id, ok
	}
	if id, ok := claim("r1", now); !ok || id != head.CommandID {
		t.Fatalf("claim = %q, %v; want the head", id, ok)
	}
	if id, ok := claim("r2", now); ok {
		t.Fatalf("a second replica claimed %q while the head is claimed", id)
	}
	if err := rows.ReleaseAgentClaim(ctx, head.CommandID, "r2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := claim("r2", now); ok {
		t.Fatal("a replica released another's claim")
	}
	if err := rows.ReleaseAgentClaim(ctx, head.CommandID, "r1"); err != nil {
		t.Fatal(err)
	}
	if id, ok := claim("r2", now); !ok || id != head.CommandID {
		t.Fatalf("claim after release = %q, %v", id, ok)
	}
	if id, ok := claim("r1", now.Add(resource.AgentAckTimeout+time.Second)); !ok || id != head.CommandID {
		t.Fatalf("claim after the claim lapsed = %q, %v", id, ok)
	}

	// The send cap, then settling releases the rows behind the head.
	for i := range resource.MaxAgentSends {
		if send, err := rows.RecordAgentSend(ctx, head, now); err != nil || !send {
			t.Fatalf("send %d = %v, %v", i+1, send, err)
		}
	}
	if send, err := rows.RecordAgentSend(ctx, head, now); err != nil || send {
		t.Fatalf("a send past the cap = %v, %v", send, err)
	}
	if unsettled, err := capabilities.ListUnsettledAgentCommands(ctx, now.Add(time.Second), 10); err != nil || len(unsettled) != 0 {
		t.Fatalf("unsettled while the last send may be answered = %+v, %v", unsettled, err)
	}
	later := now.Add(resource.AgentAckTimeout + time.Second)
	unsettled, err := capabilities.ListUnsettledAgentCommands(ctx, later, 10)
	if err != nil || len(unsettled) != 1 || unsettled[0].CommandID != head.CommandID || unsettled[0].Sends != resource.MaxAgentSends {
		t.Fatalf("unsettled after the last send = %+v, %v", unsettled, err)
	}
	stale := unsettled[0]
	stale.Sends--
	if settled, err := capabilities.SettleAgentCommand(ctx, stale, resource.AgentCommandUndeliverable); err != nil || settled {
		t.Fatalf("settled a command that was sent again meanwhile: %v, %v", settled, err)
	}
	if _, err := capabilities.SettleAgentCommand(ctx, unsettled[0], resource.AgentCommandDelivered); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("settling as delivered = %v", err)
	}
	if settled, err := capabilities.SettleAgentCommand(ctx, unsettled[0], resource.AgentCommandUndeliverable); err != nil || !settled {
		t.Fatalf("settle = %v, %v", settled, err)
	}
	if _, err := rows.GetQueuedAgentCommand(ctx, agentID, head.CommandID); !errors.Is(err, resource.ErrAgentCommandNotFound) {
		t.Fatalf("an undeliverable command is still queued: %v", err)
	}
	if id, ok := claim("r1", later); !ok || id != cancel.CommandID {
		t.Fatalf("claim after the head was given up = %q, %v; want the cancel", id, ok)
	}

	// The broker relay publishes once; delivery ends the row.
	if err := rows.MarkAgentCommandPublished(ctx, cancel, now); err != nil {
		t.Fatal(err)
	}
	if err := rows.MarkAgentCommandPublished(ctx, cancel, now); !errors.Is(err, resource.ErrAgentCommandNotFound) {
		t.Fatalf("second publish mark = %v", err)
	}
	if due, _ := rows.ListDueAgentCommands(ctx, now.Add(time.Hour), 10); len(due) != 0 {
		t.Fatalf("a published command is still due: %+v", due)
	}
	if _, err := rows.GetQueuedAgentCommand(ctx, agentID, cancel.CommandID); err != nil {
		t.Fatalf("a published command is not readable: %v", err)
	}
	if err := rows.MarkAgentCommandDelivered(ctx, cancel, now); err != nil {
		t.Fatal(err)
	}
	if send, err := rows.RecordAgentSend(ctx, cancel, now); err != nil || send {
		t.Fatalf("sent a delivered command again: %v, %v", send, err)
	}

	// Result acknowledgements share the agent's queue and are deleted when
	// delivered or given up.
	ack := resource.AgentCommand{CommandID: "cmd-ack-1", AgentID: agentID, AgentOperationID: request.AgentOperationID,
		Type: resource.AgentCommandResultAck, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	woken = nil
	if err := rows.AddResultAck(ctx, ack); err != nil {
		t.Fatal(err)
	}
	if len(woken) != 1 || woken[0] != agentID {
		t.Fatalf("queued notifications = %v", woken)
	}
	queued, err := rows.GetQueuedAgentCommand(ctx, agentID, ack.CommandID)
	if err != nil || queued.Type != resource.AgentCommandResultAck || queued.AgentOperationID != ack.AgentOperationID {
		t.Fatalf("queued ack = %+v, %v", queued, err)
	}
	if id, ok := claim("r1", now); !ok || id != ack.CommandID {
		t.Fatalf("claim = %q, %v; want the ack", id, ok)
	}
	commandStats, ackStats, err := rows.AgentQueueStats(ctx, now.Add(10*time.Second))
	if err != nil || commandStats.Queued != 0 || ackStats.Queued != 1 || ackStats.Oldest != 10*time.Second {
		t.Fatalf("queue stats = %+v %+v, %v", commandStats, ackStats, err)
	}
	if _, ackStats, _ = rows.AgentQueueStats(ctx, now.Add(time.Hour)); ackStats.Queued != 1 || ackStats.Oldest != 0 {
		t.Fatalf("an agent without a lease counts toward the oldest age: %+v", ackStats)
	}
	if err := rows.MarkAgentCommandDelivered(ctx, queued, now); err != nil {
		t.Fatal(err)
	}
	if _, err := rows.GetQueuedAgentCommand(ctx, agentID, ack.CommandID); !errors.Is(err, resource.ErrAgentCommandNotFound) {
		t.Fatalf("a delivered ack is still queued: %v", err)
	}
	ack.CommandID = "cmd-ack-2"
	if err := rows.AddResultAck(ctx, ack); err != nil {
		t.Fatal(err)
	}
	expired, err := capabilities.ListUnsettledAgentCommands(ctx, now.Add(2*time.Minute), 10)
	if err != nil || len(expired) != 1 || expired[0].CommandID != ack.CommandID {
		t.Fatalf("expired acks = %+v, %v", expired, err)
	}
	if settled, err := capabilities.SettleAgentCommand(ctx, expired[0], resource.AgentCommandExpired); err != nil || !settled {
		t.Fatalf("settle the expired ack = %v, %v", settled, err)
	}

	// Results find their command; overdue targets are listed.
	stored, err := capabilities.GetAgentRequest(ctx, request.AgentOperationID)
	if err != nil || stored.AgentID != agentID || stored.HostID != request.HostID || stored.Attempts != 1 || stored.Sends != resource.MaxAgentSends {
		t.Fatalf("agent request = %+v, %v", stored, err)
	}
	if _, err := capabilities.GetAgentRequest(ctx, "op-unknown"); !errors.Is(err, resource.ErrAgentCommandNotFound) {
		t.Fatalf("unknown agent operation = %v", err)
	}
	if overdue, _ := capabilities.ListOverdueCapabilityTargets(ctx, now.Add(5*time.Minute), 10); len(overdue) != 0 {
		t.Fatalf("overdue before the due time: %+v", overdue)
	}
	if overdue, err := capabilities.ListOverdueCapabilityTargets(ctx, now.Add(11*time.Minute), 10); err != nil || len(overdue) != 1 {
		t.Fatalf("overdue after the due time: %+v, %v", overdue, err)
	}
}

// testDeliveryReplicas: every running replica uses one delivery engine.
func testDeliveryReplicas(t *testing.T, f *fixture) {
	ctx := context.Background()
	rows := f.stores.Operations.(resource.AgentDeliveryRepository)
	now := time.Now().UTC()
	live := now.Add(-time.Minute)
	register := func(replica, engine string, at, since time.Time) error {
		return rows.RegisterDeliveryReplica(ctx, replica, engine, at, since)
	}
	for _, replica := range []string{"cm-1", "cm-2", "cm-1"} {
		if err := register(replica, "database", now, live); err != nil {
			t.Fatalf("register %s: %v", replica, err)
		}
	}
	if err := register("cm-3", "nats", now, live); !errors.Is(err, resource.ErrDeliveryEngineMismatch) {
		t.Fatalf("another engine beside running replicas = %v", err)
	}
	if err := rows.RemoveDeliveryReplica(ctx, "cm-2"); err != nil {
		t.Fatal(err)
	}
	if err := register("cm-3", "nats", now, live); !errors.Is(err, resource.ErrDeliveryEngineMismatch) {
		t.Fatalf("another engine while one replica runs = %v", err)
	}
	// A replica that stopped heartbeating no longer blocks the change.
	later := now.Add(2 * time.Minute)
	if err := register("cm-3", "nats", later, later.Add(-time.Minute)); err != nil {
		t.Fatalf("register after the others stopped: %v", err)
	}
	if err := register("cm-1", "database", later, later.Add(-time.Minute)); !errors.Is(err, resource.ErrDeliveryEngineMismatch) {
		t.Fatalf("the old engine beside the new one = %v", err)
	}
	if err := rows.RemoveDeliveryReplica(ctx, "cm-3"); err != nil {
		t.Fatal(err)
	}
}

// AUDIT G-13C-01: RequestHostRecheck queues one reconcile event for the Host
// without changing the Host, and ignores a Host that no longer exists.
func testHostRecheck(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID
	owner := f.member(t, "recheck-owner", domain.RoleOwner)
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(ws, "recheck", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(ws, 0, "recheck-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	events := func() int {
		t.Helper()
		var n int
		if err := f.raw(t).QueryRowContext(ctx, f.pick(`SELECT count(*) FROM outbox_events e JOIN outbox_deliveries d ON d.event_id = e.event_id
			WHERE e.subject_id = ? AND d.consumer_group = 'control-manager'`, `SELECT count(*) FROM outbox_events e JOIN outbox_deliveries d ON d.event_id = e.event_id
			WHERE e.subject_id = $1 AND d.consumer_group = 'control-manager'`), string(host.Metadata.ID)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	rechecker, ok := f.stores.ResourceHosts.(interface {
		RequestHostRecheck(context.Context, domain.WorkspaceID, resource.ID, string) error
	})
	if !ok {
		t.Fatal("the Host store does not implement RequestHostRecheck")
	}
	before := events()
	if err := rechecker.RequestHostRecheck(ctx, ws, host.Metadata.ID, "host-key-rejected"); err != nil {
		t.Fatal(err)
	}
	if got := events(); got != before+1 {
		t.Fatalf("a recheck queued %d events, want 1", got-before)
	}
	after, err := f.stores.ResourceHosts.GetHost(ctx, ws, host.Metadata.ID)
	if err != nil || after.Metadata.Revision != host.Metadata.Revision || after.Metadata.Generation != host.Metadata.Generation {
		t.Fatalf("the Host changed: %+v, %v", after, err)
	}
	missing, _ := resource.NewResourceID()
	if err := rechecker.RequestHostRecheck(ctx, ws, missing, "host-key-rejected"); err != nil {
		t.Fatalf("recheck of a missing Host = %v, want nil", err)
	}
}

// ADR-069 section 2: a result is stored only under the binding its command was
// issued under; a rebind racing the result never lets stale output through.
func testBindingEpoch(t *testing.T, f *fixture, capabilities resource.CapabilityRepository, base resource.AgentCommand,
	agent resource.Agent, host *resource.Host, enrol func(*resource.Host, byte, string) resource.Agent) {
	t.Helper()
	ctx := context.Background()
	bound, err := f.stores.Agents.HostAgent(ctx, base.WorkspaceID, string(host.Metadata.ID))
	if err != nil || bound.ID != agent.ID || bound.BindingEpoch == 0 {
		t.Fatalf("binding = %+v, %v", bound, err)
	}
	command := base
	command.HostID, command.AgentID, command.BindingEpoch = host.Metadata.ID, agent.ID, bound.BindingEpoch
	current := func(c resource.AgentCommand, want bool) {
		t.Helper()
		if got, err := capabilities.BindingCurrent(ctx, c); err != nil || got != want {
			t.Fatalf("BindingCurrent = %v, %v; want %v", got, err, want)
		}
	}
	current(command, true)
	other := command
	other.BindingEpoch++
	current(other, false)
	other.BindingEpoch = 0
	current(other, true)

	// A new Operation per attempt: dispatch under the current binding, then
	// race a re-enrolment against the result.
	op, err := f.stores.Operations.GetOperation(ctx, base.WorkspaceID, base.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		bound, err := f.stores.Agents.HostAgent(ctx, base.WorkspaceID, string(host.Metadata.ID))
		if err != nil {
			t.Fatal(err)
		}
		next, err := resource.NewOperation(base.WorkspaceID, op.CreatedBy, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{op.Spec.Targets[1]}, Task: op.Spec.Task}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.CreateOperation(ctx, next); err != nil {
			t.Fatal(err)
		}
		revision := next.Revision
		if err := next.Start(time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.UpdateOperation(ctx, next, revision); err != nil {
			t.Fatal(err)
		}
		c := command
		c.OperationID, c.AgentID, c.BindingEpoch = next.ID, bound.ID, bound.BindingEpoch
		c.CommandID, c.AgentOperationID = fmt.Sprintf("cmd-epoch-%d", i), fmt.Sprintf("op-epoch-%d", i)
		if err := capabilities.DispatchCapabilityTarget(ctx, c); err != nil {
			t.Fatal(err)
		}
		if stored, err := capabilities.GetAgentRequest(ctx, c.AgentOperationID); err != nil || stored.BindingEpoch != c.BindingEpoch {
			t.Fatalf("stored epoch = %+v, %v", stored, err)
		}
		done := make(chan struct{})
		go func() { defer close(done); enrol(host, 4, fmt.Sprintf("req-race-%d", i)) }()
		stale, err := capabilities.StoreAgentResult(ctx, resource.StoreAgentResultCommand{
			Command: c,
			State:   resource.TargetSucceeded,
			Result:  &resource.TargetResult{Output: "out"},
		})
		<-done
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.stores.Operations.GetOperation(ctx, base.WorkspaceID, next.ID)
		if err != nil {
			t.Fatal(err)
		}
		target := got.Status.Targets[0]
		if stale && (target.State != resource.TargetInterrupted || target.Result == nil || target.Result.Output != "" ||
			target.Result.ErrorClass != resource.ErrorClassStaleAssignment) {
			t.Fatalf("stale target = %+v", target)
		}
		if !stale && target.State != resource.TargetSucceeded {
			t.Fatalf("current target = %+v", target)
		}
		current(c, false) // the re-enrolment is committed now
		if _, err := capabilities.StoreAgentResult(ctx, resource.StoreAgentResultCommand{
			Command: c,
			State:   resource.TargetFailed,
		}); !errors.Is(err, resource.ErrOperationFinished) {
			t.Fatalf("second result = %v", err)
		}
	}
}
