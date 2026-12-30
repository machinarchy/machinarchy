package agentgateway

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// memStore is an in-memory Store and TokenStore with the same rules as the
// SQL store (internal/store/agents).
type memStore struct {
	mu       sync.Mutex
	agents   map[string]*resource.Agent
	requests map[string]string // agent ID -> registration request ID
	tokens   map[string]*resource.EnrollmentToken
	renewed  map[string]bool // agent ID and request ID of the renewals taken
	// clockWrites counts the calls of RecordAgentClock, one write each.
	clockWrites int
	// forgetClockNotes keeps the row as if no write had reached it yet.
	forgetClockNotes bool
}

func newMemStore() *memStore {
	return &memStore{agents: map[string]*resource.Agent{}, requests: map[string]string{}, tokens: map[string]*resource.EnrollmentToken{}, renewed: map[string]bool{}}
}

func (s *memStore) RegisterAgent(_ context.Context, agent resource.Agent, requestID string, enrollment resource.Enrollment) (resource.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.agents {
		if !existing.PublicKey.Equal(agent.PublicKey) {
			continue
		}
		switch {
		case existing.RevokedAt != nil:
			return resource.Agent{}, resource.ErrAgentRevoked
		case s.requests[existing.ID] == requestID:
			repeated := *existing
			repeated.Repeated = true
			return repeated, nil
		}
		hostID, err := s.consume(enrollment, existing.ID, agent.RegisteredAt)
		if err != nil {
			return resource.Agent{}, err
		}
		reply := *existing
		reply.BoundHostID = hostID
		return reply, nil
	}
	hostID, err := s.consume(enrollment, agent.ID, agent.RegisteredAt)
	if err != nil {
		return resource.Agent{}, err
	}
	s.requests[agent.ID] = requestID
	copied := agent
	s.agents[agent.ID] = &copied
	agent.BoundHostID = hostID
	return agent, nil
}

func (s *memStore) consume(enrollment resource.Enrollment, agentID string, now time.Time) (string, error) {
	if enrollment.Shared {
		return "", nil
	}
	for _, token := range s.tokens {
		if token.Hash == enrollment.TokenHash && token.Usable(now) && token.Matches(enrollment.Hostname) {
			used := now
			token.UsedAt, token.UsedByAgent = &used, agentID
			return token.HostID, nil
		}
	}
	return "", resource.ErrEnrollmentRejected
}

func (s *memStore) CreateEnrollmentToken(_ context.Context, token resource.EnrollmentToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := token
	s.tokens[token.ID] = &copied
	return nil
}

func (s *memStore) ListEnrollmentTokens(context.Context, string, int) ([]resource.EnrollmentToken, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []resource.EnrollmentToken
	for _, token := range s.tokens {
		list = append(list, *token)
	}
	return list, "", nil
}

func (s *memStore) RevokeEnrollmentToken(_ context.Context, id string, _ int, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, ok := s.tokens[id]
	if !ok || token.UsedAt != nil || token.RevokedAt != nil {
		return resource.ErrEnrollmentTokenNotFound
	}
	token.RevokedAt = &now
	return nil
}

func (s *memStore) GetAgent(_ context.Context, id string) (*resource.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	agent, ok := s.agents[id]
	if !ok {
		return nil, resource.ErrAgentNotFound
	}
	copied := *agent
	return &copied, nil
}

// passedOverLease is what a memStore takes for a lease that was passed over.
const passedOverLease = "lease-passed-over"

func (s *memStore) TakeStreamOpen(_ context.Context, id, requestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.renewed[id+" "+requestID] {
		return resource.ErrRenewalRepeated
	}
	s.renewed[id+" "+requestID] = true
	return nil
}

func (s *memStore) RenewAgentLease(_ context.Context, cmd resource.RenewAgentLeaseCommand) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	agent, ok := s.agents[cmd.AgentID]
	switch {
	case !ok:
		return resource.ErrAgentNotFound
	case agent.RevokedAt != nil:
		return resource.ErrAgentRevoked
	}
	if key := cmd.AgentID + " " + cmd.RequestID; cmd.RequestID != "" {
		if s.renewed[key] {
			return resource.ErrRenewalRepeated
		}
		s.renewed[key] = true
	}
	if cmd.NamedLeaseID == passedOverLease && cmd.OnMark != nil {
		cmd.OnMark("198.51.100.1", "203.0.113.9")
	}
	agent.LeaseID, agent.LeaseExpiresAt, agent.LastSeenAt = cmd.LeaseID, cmd.ExpiresAt, cmd.Now
	if cmd.AgentVersion != "" {
		agent.AgentVersion = cmd.AgentVersion
	}
	return nil
}

func (s *memStore) ListAgents(context.Context, string, int) ([]resource.Agent, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []resource.Agent
	for _, agent := range s.agents {
		list = append(list, *agent)
	}
	return list, "", nil
}

func (s *memStore) RecordAgentClock(_ context.Context, id string, off time.Duration, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clockWrites++
	if agent, ok := s.agents[id]; ok && !s.forgetClockNotes {
		agent.ClockOff, agent.ClockOffAt = off, &now
	}
	return nil
}

func (s *memStore) HostAgent(context.Context, domain.WorkspaceID, string) (*resource.Agent, error) {
	return nil, resource.ErrHostNotBound
}

func (s *memStore) RevokeAgent(_ context.Context, id string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	agent, ok := s.agents[id]
	if !ok {
		return resource.ErrAgentNotFound
	}
	agent.RevokedAt = &now
	return nil
}

const enrollmentToken = "enrollment-token-0123456789abcdef0123"

func key(seed byte) ed25519.PrivateKey { return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32)) }

// idleDelivery is an engine with nothing to deliver.
type idleDelivery struct{}

func (idleDelivery) Name() string                            { return delivery.Database }
func (idleDelivery) Serve(ctx context.Context) error         { <-ctx.Done(); return nil }
func (idleDelivery) Provision(context.Context, string) error { return nil }
func (idleDelivery) Ready() bool                             { return true }
func (idleDelivery) Next(context.Context, string, time.Duration) (delivery.Item, bool, error) {
	return delivery.Item{}, false, nil
}

// ackRows records the acknowledgements the gateway queues. Delivery over real
// rows is covered by delivery_test.go.
type ackRows struct {
	resource.AgentDeliveryRepository
	mu   sync.Mutex
	acks []resource.AgentCommand
}

func (r *ackRows) AddResultAck(_ context.Context, ack resource.AgentCommand) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.acks = append(r.acks, ack)
	return nil
}

func (r *ackRows) queued() []resource.AgentCommand {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]resource.AgentCommand(nil), r.acks...)
}

func (r *ackRows) RegisterDeliveryReplica(context.Context, string, string, time.Time, time.Time) error {
	return nil
}
func (r *ackRows) RemoveDeliveryReplica(context.Context, string) error { return nil }
func (r *ackRows) AgentQueueStats(context.Context, time.Time) (resource.AgentQueueStats, resource.AgentQueueStats, error) {
	return resource.AgentQueueStats{}, resource.AgentQueueStats{}, nil
}

type fixture struct {
	t       *testing.T
	gateway *Gateway
	store   *memStore
	rows    *ackRows
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, rows := newMemStore(), &ackRows{}
	gateway, err := New(store, Config{Delivery: idleDelivery{}, Commands: rows, Signer: key(1), EnrollmentToken: enrollmentToken,
		LeaseTTL: 20 * time.Second, Heartbeat: 5 * time.Second, Registerer: prometheus.NewRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- gateway.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("gateway stopped with %v", err)
		}
	})
	return &fixture{t: t, gateway: gateway, store: store, rows: rows}
}

func (f *fixture) register(agent ed25519.PrivateKey, token, requestID string) *agentv1.RegisterResponse {
	f.t.Helper()
	request := &agentv1.RegisterRequest{ProtocolVersion: agentv1.ProtocolVersion, RequestID: requestID, EnrollmentToken: token,
		AgentPublicKey: agent.Public().(ed25519.PublicKey), Hostname: "web-01", AgentVersion: "1.0.0", OS: "linux",
		Architecture: "amd64", Capabilities: []string{agentv1.CapabilityRuntimeInfo}, SentAt: time.Now().UTC()}
	raw, err := agentv1.Seal(agent, agentv1.KindRegisterRequest, request)
	if err != nil {
		f.t.Fatal(err)
	}
	reply, err := f.gateway.Register(context.Background(), raw, ClientCert{}, nil)
	if err != nil || reply == nil {
		f.t.Fatalf("registration got no answer: %v", err)
	}
	var response agentv1.RegisterResponse
	if err := agentv1.Open(key(1).Public().(ed25519.PublicKey), agentv1.KindRegisterResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil {
		f.t.Fatalf("controller reply does not verify: %v", err)
	}
	return &response
}

// renew returns nil when the gateway gives no answer.
func (f *fixture) renew(agent ed25519.PrivateKey, agentID string) *agentv1.RenewResponse {
	f.t.Helper()
	return f.renewAs(agent, agentID, "1.0.0")
}

// renewals numbers the renewals of the tests: an agent never repeats one.
var renewals atomic.Int64

// renewAs renews as an agent of the given version.
func (f *fixture) renewAs(agent ed25519.PrivateKey, agentID, version string) *agentv1.RenewResponse {
	f.t.Helper()
	raw, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: fmt.Sprintf("renew-%d", renewals.Add(1)), AgentID: agentID, LeaseID: "lease-x", AgentVersion: version, SentAt: time.Now().UTC()})
	if err != nil {
		f.t.Fatal(err)
	}
	reply, err := f.gateway.Renew(context.Background(), raw, ClientCert{}, nil)
	if err != nil || reply == nil {
		return nil
	}
	var response agentv1.RenewResponse
	if err := agentv1.Open(key(1).Public().(ed25519.PublicKey), agentv1.KindRenewResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil {
		f.t.Fatalf("controller reply does not verify: %v", err)
	}
	return &response
}

// An upgraded agent keeps its identity and renews: the server must learn the
// new version, because tasks are refused by it. An invalid or empty version never
// passes the protocol's validation; the store keeps its version for "".
func TestRenewalStoresTheAgentVersion(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	first := f.register(agent, enrollmentToken, "req-1")
	if first.Error != nil {
		t.Fatalf("registration = %+v", first)
	}
	version := func() string {
		got, err := f.store.GetAgent(context.Background(), first.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		return got.AgentVersion
	}
	if renewed := f.renewAs(agent, first.AgentID, "0.7.0"); renewed == nil || renewed.Error != nil {
		t.Fatalf("renewal = %+v", renewed)
	}
	if got := version(); got != "0.7.0" {
		t.Fatalf("version after a renewal = %q, want 0.7.0", got)
	}
}

func TestEnrollmentAndLeases(t *testing.T) {
	f := newFixture(t)
	agent := key(2)

	if rejected := f.register(agent, strings.Repeat("x", 40), "req-bad"); rejected.Error == nil || rejected.Error.Code != agentv1.ErrorEnrollmentRejected || rejected.AgentID != "" {
		t.Fatalf("wrong token = %+v, want enrollment_rejected", rejected)
	}
	first := f.register(agent, enrollmentToken, "req-1")
	if first.Error != nil || first.AgentID == "" || first.Lease == nil {
		t.Fatalf("registration = %+v", first)
	}
	if again := f.register(agent, enrollmentToken, "req-1"); again.AgentID != first.AgentID {
		t.Fatalf("retried registration gave %s, want %s", again.AgentID, first.AgentID)
	}

	if renewed := f.renew(agent, first.AgentID); renewed == nil || renewed.Error != nil || renewed.Lease == nil {
		t.Fatalf("renewal = %+v", renewed)
	}
	// A renewal signed by another key is not answered at all.
	if forged := f.renew(key(9), first.AgentID); forged != nil {
		t.Fatalf("forged renewal was answered: %+v", forged)
	}
	if err := f.gateway.Revoke(context.Background(), first.AgentID); err != nil {
		t.Fatal(err)
	}
	if revoked := f.renew(agent, first.AgentID); revoked == nil || revoked.Error == nil || revoked.Error.Code != agentv1.ErrorLeaseRevoked {
		t.Fatalf("renewal after revocation = %+v, want lease_revoked", revoked)
	}
	// A revoked agent that clears its identity and enrols again with the
	// shared token is rejected, not given a fresh identity.
	if again := f.register(agent, enrollmentToken, "req-after-revoke"); again.Error == nil || again.Error.Code != agentv1.ErrorEnrollmentRejected || again.AgentID != "" {
		t.Fatalf("re-enrolment of a revoked key = %+v, want enrollment_rejected", again)
	}
}

// The HostID an agent gets is the managed Host resource it is bound to: the
// controller signs catalogs and commands with that ID and the agent compares
// it with its own. An unbound agent has no Host and falls back to its agent ID.
func TestRegistrationReturnsTheBoundHostResourceID(t *testing.T) {
	f := newFixture(t)
	unbound := f.register(key(2), enrollmentToken, "req-unbound")
	if unbound.Error != nil || unbound.HostID != unbound.AgentID {
		t.Fatalf("unbound registration = %+v, want HostID = AgentID", unbound)
	}

	secret, token, err := resource.NewEnrollmentToken("web-01", time.Hour, 1, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	const hostResource = "11111111-2222-4333-8444-555555555555"
	token.HostID = hostResource
	if err := f.store.CreateEnrollmentToken(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	bound := f.register(key(3), secret, "req-bound")
	if bound.Error != nil || bound.AgentID == "" {
		t.Fatalf("bound registration = %+v", bound)
	}
	if bound.HostID != hostResource || bound.HostID == bound.AgentID {
		t.Fatalf("bound HostID = %q (agent %q), want the Host resource %q", bound.HostID, bound.AgentID, hostResource)
	}
}

// ADR-057: only a result signed by the agent it names reaches the handler; it
// is acknowledged only after the handler stored it.
func TestResultsMustComeFromTheSigningAgentAndAreAckedAfterStorage(t *testing.T) {
	f := newFixture(t)
	agent, intruder := key(2), key(3)
	victim := f.register(agent, enrollmentToken, "req-a").AgentID
	other := f.register(intruder, enrollmentToken, "req-b").AgentID

	var mu sync.Mutex
	var stored []agentv1.Result
	failNext := true
	f.gateway.SetResultHandler(func(_ context.Context, result agentv1.Result) error {
		mu.Lock()
		defer mu.Unlock()
		if failNext {
			failNext = false
			return errors.New("database unavailable")
		}
		stored = append(stored, result)
		return nil
	})
	send := func(signer ed25519.PrivateKey, agentID, output string) error {
		now := time.Now().UTC()
		raw, err := agentv1.Seal(signer, agentv1.KindResult, &agentv1.Result{ProtocolVersion: agentv1.ProtocolVersion,
			AgentID: agentID, OperationID: "op-0123456789", Capability: agentv1.CapabilityRuntimeInfo, Status: agentv1.StatusSucceeded,
			Output: json.RawMessage(output), AcceptedAt: now, StartedAt: &now, CompletedAt: &now})
		if err != nil {
			t.Fatal(err)
		}
		return f.gateway.ReceiveResult(context.Background(), raw, ClientCert{}, nil)
	}
	// Signed by another agent while claiming the victim's ID, and the reverse.
	for name, err := range map[string]error{
		"intruder as victim": send(intruder, victim, `{"forged":"wrong key"}`),
		"victim as intruder": send(agent, other, `{"forged":"wrong id"}`),
	} {
		if !errors.Is(err, ErrNotAuthorized) {
			t.Fatalf("%s = %v, want ErrNotAuthorized", name, err)
		}
	}
	if err := send(agent, victim, `{"genuine":1}`); err != nil { // the handler fails: no ack
		t.Fatal(err)
	}
	if acks := f.rows.queued(); len(acks) != 0 {
		t.Fatalf("%d acks after the handler failed, want 0 (the agent must resend)", len(acks))
	}
	if err := send(agent, victim, `{"genuine":2}`); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stored) != 1 || !strings.Contains(string(stored[0].Output), `"genuine":2`) {
		t.Fatalf("stored %+v, want only the genuine resent result", stored)
	}
	acks := f.rows.queued()
	if len(acks) != 1 || acks[0].AgentID != victim || acks[0].AgentOperationID != "op-0123456789" ||
		acks[0].Type != resource.AgentCommandResultAck || !acks[0].ExpiresAt.After(acks[0].CreatedAt) {
		t.Fatalf("acks = %+v, want one for the victim's result", acks)
	}
}

func TestNewValidatesConfiguration(t *testing.T) {
	valid := Config{Delivery: idleDelivery{}, Commands: &ackRows{}, Signer: key(1), EnrollmentToken: enrollmentToken}
	for name, mutate := range map[string]func(*Config){
		"no delivery":      func(c *Config) { c.Delivery = nil },
		"no command store": func(c *Config) { c.Commands = nil },
		"no key":           func(c *Config) { c.Signer = nil },
		"short token":      func(c *Config) { c.EnrollmentToken = "short" },
		"heartbeat > ttl/2": func(c *Config) {
			c.LeaseTTL, c.Heartbeat = 20*time.Second, 15*time.Second
		},
	} {
		cfg := valid
		mutate(&cfg)
		if _, err := New(newMemStore(), cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(newMemStore(), valid); err != nil {
		t.Fatalf("valid config: %v", err)
	}
}

// A message that somebody read and sends again changes nothing: not the lease,
// and it marks no second machine (161.10).
func TestARepeatedRenewalIsRefused(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	registered := f.register(agent, enrollmentToken, "req-1")
	id := registered.AgentID
	lease := func() string {
		got, err := f.store.GetAgent(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return got.LeaseID
	}
	raw, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "renew-once", AgentID: id, LeaseID: registered.Lease.LeaseID, AgentVersion: "1.0.0", SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	send := func() *agentv1.RenewResponse {
		reply, err := f.gateway.Renew(context.Background(), raw, ClientCert{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var response agentv1.RenewResponse
		if err := agentv1.Open(key(1).Public().(ed25519.PublicKey), agentv1.KindRenewResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil {
			t.Fatal(err)
		}
		return &response
	}
	first := send()
	if first.Error != nil || first.Lease == nil {
		t.Fatalf("renewal = %+v", first)
	}
	again := send()
	if again.Lease != nil || again.Error == nil || again.Error.Code != agentv1.ErrorUnavailable || !again.Error.Retryable {
		t.Fatalf("a repeat = %+v, want a retryable refusal without a lease", again)
	}
	if lease() != first.Lease.LeaseID {
		t.Fatalf("a repeat changed the lease to %q", lease())
	}
}

// A request to open a stream that was refused, for a lease replaced a moment
// before, is taken too: sent again it is no renewal.
func TestARefusedStreamOpenIsNoRenewalLater(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	registered := f.register(agent, enrollmentToken, "req-1")
	open, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "open-late", AgentID: registered.AgentID, LeaseID: registered.Lease.LeaseID, AgentVersion: "1.0.0", SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	renewed := f.renew(agent, registered.AgentID)
	if _, err := f.gateway.AuthenticateStream(context.Background(), open, ClientCert{}); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("an open with a replaced lease = %v", err)
	}
	if _, err := f.gateway.Renew(context.Background(), open, ClientCert{}, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.agent(registered.AgentID).LeaseID; got != renewed.Lease.LeaseID {
		t.Fatalf("a refused open sent as a renewal replaced lease %q with %q", renewed.Lease.LeaseID, got)
	}
}

// The request that opens a command stream has the shape of a renewal. It is
// taken once: read and sent again, it opens no second stream and is no renewal.
func TestAStreamOpenIsTakenOnce(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	registered := f.register(agent, enrollmentToken, "req-1")
	open, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "open-once", AgentID: registered.AgentID, LeaseID: registered.Lease.LeaseID, AgentVersion: "1.0.0", SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.gateway.AuthenticateStream(context.Background(), open, ClientCert{}); err != nil {
		t.Fatalf("open = %v", err)
	}
	if _, err := f.gateway.AuthenticateStream(context.Background(), open, ClientCert{}); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("the same open again = %v, want not authorized", err)
	}
	reply, err := f.gateway.Renew(context.Background(), open, ClientCert{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var response agentv1.RenewResponse
	if err := agentv1.Open(key(1).Public().(ed25519.PublicKey), agentv1.KindRenewResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil {
		t.Fatal(err)
	}
	if response.Lease != nil || f.agent(registered.AgentID).LeaseID != registered.Lease.LeaseID {
		t.Fatalf("a stream open sent as a renewal = %+v", response)
	}
}

// A registration sent again is answered, but it leaves the lease of an agent
// that goes on renewing alone (161.10).
func TestARepeatedRegistrationWritesNoLease(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	first := f.register(agent, enrollmentToken, "req-1")
	before, err := f.store.GetAgent(context.Background(), first.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	again := f.register(agent, enrollmentToken, "req-1")
	if again.Error != nil || again.AgentID != first.AgentID || again.Lease == nil {
		t.Fatalf("a retried registration = %+v", again)
	}
	after, err := f.store.GetAgent(context.Background(), first.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if after.LeaseID != before.LeaseID || !after.LeaseExpiresAt.Equal(before.LeaseExpiresAt) {
		t.Fatalf("a repeated registration replaced lease %q with %q", before.LeaseID, after.LeaseID)
	}
}
