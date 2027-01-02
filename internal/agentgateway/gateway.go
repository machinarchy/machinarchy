package agentgateway

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

// Config configures the gateway.
type Config struct {
	// Delivery says which queued command to send an agent next (ADR-082).
	Delivery delivery.Delivery
	// Commands is the store of the command rows.
	Commands resource.AgentDeliveryRepository
	// Registrar registers agents, and knows join tokens; nil: the store, which
	// knows only tokens for one host.
	Registrar Registrar
	// Secrets binds the secret values of a command and answers the agent's
	// request for them (ADR-079 §3). Without it no value is delivered.
	Secrets CommandSecrets
	// Signer signs everything the gateway sends: a local Ed25519 key or a
	// key held by a KMS provider (Phase 16 / K-phases). Agents pin its public
	// key.
	Signer crypto.Signer
	// EnrollmentToken is an optional shared token accepted from any host, for
	// development only (configuration refuses it in production). Hosts
	// normally enrol with owner-issued, single-use tokens (TokenStore).
	EnrollmentToken string
	LeaseTTL        time.Duration
	Heartbeat       time.Duration
	CommandLifetime time.Duration
	ConnectTimeout  time.Duration
	Logger          *slog.Logger
	Registerer      prometheus.Registerer
}

// Registrar registers an agent as resource.AgentStore does.
type Registrar interface {
	RegisterAgent(ctx context.Context, agent resource.Agent, requestID string, enrollment resource.Enrollment) (resource.Agent, error)
}

// Defaults applied by New when a field is zero.
const (
	DefaultLeaseTTL        = time.Minute
	DefaultHeartbeat       = 15 * time.Second
	DefaultCommandLifetime = 5 * time.Minute
)

// ErrUnavailable reports that commands cannot be delivered.
var ErrUnavailable = delivery.ErrUnavailable

// Gateway serves registration, lease renewal and results, and delivers
// commands to agents.
type Gateway struct {
	cfg     Config
	store   resource.AgentStore
	logger  *slog.Logger
	metrics *gatewayMetrics

	replica string
	now     func() time.Time // issues agent leases and decides their expiry

	results atomic.Pointer[ResultHandler]
	pauses  pauses
	panics  *telemetry.JobPanics // of watch

	clockNotes clockNotes
}

// ResultHandler persists an agent's result (ADR-057). The gateway queues
// result.ack for a terminal result only after it returns nil, so a result
// that could not be stored is republished by the agent and none is lost.
type ResultHandler func(ctx context.Context, result agentv1.Result) error

// SetResultHandler installs the handler; without one, results are dropped
// unacknowledged.
func (g *Gateway) SetResultHandler(handler ResultHandler) { g.results.Store(&handler) }

type gatewayMetrics struct {
	registrations *prometheus.CounterVec
	renewals      *prometheus.CounterVec
	results       *prometheus.CounterVec
	secrets       *prometheus.CounterVec
	commands      *prometheus.CounterVec
	clientCerts   *prometheus.CounterVec
	delivery      deliveryMetrics
}

// snapshotSigner is a Signer whose key can change (agentkeys.Manager):
// Snapshot fixes the key for one message.
type snapshotSigner interface {
	Snapshot() crypto.Signer
}

// signer returns the key to seal one message with.
func (g *Gateway) signer() crypto.Signer {
	if s, ok := g.cfg.Signer.(snapshotSigner); ok {
		return s.Snapshot()
	}
	return g.cfg.Signer
}

// New validates cfg and creates a Gateway; Start connects it.
func New(store resource.AgentStore, cfg Config) (*Gateway, error) {
	if store == nil || cfg.Delivery == nil || cfg.Commands == nil || cfg.Signer == nil {
		return nil, errors.New("agent gateway requires a store, a command store, a delivery engine and an Ed25519 signer")
	}
	if public, ok := cfg.Signer.Public().(ed25519.PublicKey); !ok || len(public) != ed25519.PublicKeySize {
		return nil, errors.New("the agent gateway signer must hold an Ed25519 key")
	}
	if cfg.EnrollmentToken != "" && (len(cfg.EnrollmentToken) < agentv1.MinEnrollmentToken || len(cfg.EnrollmentToken) > agentv1.MaxEnrollmentToken) {
		return nil, fmt.Errorf("the shared agent enrollment token must be %d to %d characters", agentv1.MinEnrollmentToken, agentv1.MaxEnrollmentToken)
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = DefaultLeaseTTL
	}
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = DefaultHeartbeat
	}
	if cfg.Heartbeat < agentv1.MinHeartbeatInterval || cfg.Heartbeat > agentv1.MaxHeartbeatInterval || cfg.Heartbeat*2 > cfg.LeaseTTL {
		return nil, errors.New("agent heartbeat must be within protocol bounds and at most half the lease TTL")
	}
	if cfg.CommandLifetime <= 0 || cfg.CommandLifetime > agentv1.MaxCommandLifetime {
		cfg.CommandLifetime = DefaultCommandLifetime
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	replica, err := randomID("cm-")
	if err != nil {
		return nil, err
	}
	g := &Gateway{cfg: cfg, store: store, replica: replica, now: time.Now, logger: cfg.Logger.With("component", "agent-gateway"),
		metrics: newMetrics(cfg.Registerer, cfg.Delivery.Name())}
	g.panics = telemetry.NewJobPanics(cfg.Registerer, g.logger, "agent-gateway")
	return g, nil
}

func newMetrics(registerer prometheus.Registerer, engine string) *gatewayMetrics {
	m := &gatewayMetrics{
		registrations: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
			Name: "registrations_total", Help: "Agent registration requests by outcome."}, []string{"outcome"}),
		renewals: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
			Name: "lease_renewals_total", Help: "Agent lease renewals by outcome."}, []string{"outcome"}),
		results: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
			Name: "results_total", Help: "Verified agent results by status."}, []string{"status"}),
		secrets: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
			Name: "secret_requests_total", Help: "Agent requests for secret values by outcome."}, []string{"outcome"}),
		commands: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
			Name: "commands_total", Help: "Commands sent to agent streams by type and outcome."}, []string{"type", "outcome"}),
		clientCerts: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
			Name: "client_certificates_total", Help: "Verified agent calls by method and client certificate outcome."}, []string{"method", "outcome"}),
		delivery: newDeliveryMetrics(engine),
	}
	if registerer != nil {
		collectors := []prometheus.Collector{m.registrations, m.renewals, m.results, m.secrets, m.commands, m.clientCerts}
		for _, c := range append(collectors, m.delivery.collectors()...) {
			if err := registerer.Register(c); err != nil {
				var already prometheus.AlreadyRegisteredError
				if !errors.As(err, &already) {
					panic(err) // programming error: conflicting metric definitions
				}
			}
		}
	}
	return m
}

// seal signs body for an agent; nil means the message could not be sealed.
func (g *Gateway) seal(kind agentv1.Kind, body agentv1.Body) []byte {
	payload, err := agentv1.SealWith(g.signer(), kind, body)
	if err != nil {
		g.logger.Error("seal agent reply", "kind", kind, "error", err)
		return nil
	}
	return payload
}

func (g *Gateway) newLease(now time.Time) (*agentv1.Lease, error) {
	id, err := randomID("lease-")
	if err != nil {
		return nil, err
	}
	return &agentv1.Lease{LeaseID: id, ExpiresAt: now.Add(g.cfg.LeaseTTL).UTC(), HeartbeatIntervalMillis: g.cfg.Heartbeat.Milliseconds()}, nil
}

func randomID(prefix string) (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}

// handleRegister returns nil data to send no answer, and ErrNotAuthorized
// when the client certificate is refused (before the token is looked at).
func (g *Gateway) handleRegister(ctx context.Context, data []byte, cert ClientCert, registered func(string)) ([]byte, error) {
	request, err := agentv1.OpenRegisterRequest(data)
	if err != nil {
		g.metrics.registrations.WithLabelValues("invalid").Inc()
		return nil, nil // an unauthenticated message gets no answer
	}
	if err := g.checkClientCert("register", cert, ed25519.PublicKey(request.AgentPublicKey)); err != nil {
		g.metrics.registrations.WithLabelValues("invalid").Inc()
		return nil, err
	}
	response := &agentv1.RegisterResponse{ProtocolVersion: agentv1.ProtocolVersion, RequestID: request.RequestID}
	// Per-host tokens are checked and consumed by the store, atomically with
	// the registration; the shared development token is checked here.
	enrollment := resource.Enrollment{Hostname: request.Hostname, TokenHash: resource.HashEnrollmentToken(request.EnrollmentToken)}
	if g.cfg.EnrollmentToken != "" && subtle.ConstantTimeCompare([]byte(request.EnrollmentToken), []byte(g.cfg.EnrollmentToken)) == 1 {
		enrollment = resource.Enrollment{Shared: true, Hostname: request.Hostname}
	}
	now := g.now().UTC()
	lease, err := g.newLease(now)
	if err == nil {
		var id string
		if id, err = randomID("agent-"); err == nil {
			storeCtx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
			defer cancel()
			registrar := g.cfg.Registrar
			if registrar == nil {
				registrar = g.store
			}
			var agent resource.Agent
			agent, err = registrar.RegisterAgent(storeCtx, resource.Agent{ID: id, Hostname: request.Hostname,
				AgentVersion: request.AgentVersion, OS: request.OS, Architecture: request.Architecture,
				Capabilities: request.Capabilities, PublicKey: ed25519.PublicKey(request.AgentPublicKey),
				LeaseID: lease.LeaseID, LeaseExpiresAt: lease.ExpiresAt, RegisteredAt: now, LastSeenAt: now,
				ClientCert: cert.Presented, Address: cert.Address}, request.RequestID, enrollment)
			if err == nil && agent.ID != id && !agent.Repeated {
				// A known key re-enrolled: record the lease it is about to get.
				// A request sent again records none, whoever sends it: the lease
				// of an agent that goes on stays, and an agent that retries gets
				// its own with its first renewal.
				err = g.store.RenewAgentLease(storeCtx, resource.RenewAgentLeaseCommand{
					AgentID:    agent.ID,
					RequestID:  request.RequestID,
					LeaseID:    lease.LeaseID,
					ExpiresAt:  lease.ExpiresAt,
					Now:        now,
					ClientCert: cert.Presented,
					Address:    cert.Address,
				})
			}
			if err == nil {
				err = g.provision(ctx, agent.ID)
				// HostID is the managed Host resource the agent is bound to: the
				// controller signs catalogs and commands with it and the agent
				// checks them against it. An agent with no binding has no managed
				// Host, so nothing is ever signed for it; its own ID only fills
				// the identifier the protocol requires.
				response.AgentID, response.HostID = agent.ID, agent.ID
				if agent.BoundHostID != "" {
					response.HostID = agent.BoundHostID
				}
			}
		}
	}
	// Both refusals look the same to the agent, so a client cannot tell a
	// bad token from a revoked identity; the log and metric tell them apart.
	refuse := func(outcome, message string) []byte {
		g.metrics.registrations.WithLabelValues(outcome).Inc()
		g.logger.Warn(message, "hostname", request.Hostname)
		response.AgentID, response.HostID = "", ""
		response.Error = &agentv1.Error{Code: agentv1.ErrorEnrollmentRejected}
		return g.seal(agentv1.KindRegisterResponse, response)
	}
	if errors.Is(err, resource.ErrEnrollmentRejected) {
		return refuse("rejected", "agent enrollment rejected"), nil
	}
	if errors.Is(err, resource.ErrAgentRevoked) {
		return refuse("revoked", "revoked agent tried to enrol again"), nil
	}
	if err != nil {
		g.metrics.registrations.WithLabelValues("error").Inc()
		g.logger.Error("agent registration failed", "hostname", request.Hostname, "error", err)
		response.AgentID, response.HostID = "", ""
		response.Error = &agentv1.Error{Code: agentv1.ErrorUnavailable, Retryable: true}
		return g.seal(agentv1.KindRegisterResponse, response), nil
	}
	if registered != nil {
		registered(response.AgentID)
	}
	response.Lease = lease
	g.metrics.registrations.WithLabelValues("registered").Inc()
	g.logger.Info("agent registered", "agent_id", response.AgentID, "hostname", request.Hostname, "version", request.AgentVersion)
	return g.seal(agentv1.KindRegisterResponse, response), nil
}

// provision prepares delivery for the agent (M-6).
func (g *Gateway) provision(ctx context.Context, agentID string) error {
	ctx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
	defer cancel()
	return g.cfg.Delivery.Provision(ctx, agentID)
}

// openSigned opens a message signed by the agent it names and returns that
// agent. ErrNotAuthorized reports a message that does not check out or a
// revoked agent, unless revoked are accepted; ErrUnavailable a store that did
// not answer, which says nothing about the agent.
func (g *Gateway) openSigned(ctx context.Context, kind agentv1.Kind, data []byte, limit int, out agentv1.AgentSigned, acceptRevoked bool) (*resource.Agent, error) {
	var agent *resource.Agent
	var lookupErr error
	err := agentv1.OpenFromAgent(kind, data, limit, func(agentID string) (ed25519.PublicKey, bool) {
		agent, lookupErr = g.lookupAgent(ctx, agentID)
		if lookupErr != nil || (agent.RevokedAt != nil && !acceptRevoked) {
			return nil, false
		}
		return agent.PublicKey, true
	}, out)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if err != nil {
		return nil, ErrNotAuthorized
	}
	return agent, nil
}

// lookupAgent reads an agent within ConnectTimeout. ErrNotAuthorized reports
// an unknown agent, ErrUnavailable a store that did not answer.
func (g *Gateway) lookupAgent(ctx context.Context, agentID string) (*resource.Agent, error) {
	storeCtx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
	defer cancel()
	agent, err := g.store.GetAgent(storeCtx, agentID)
	switch {
	case err == nil:
		return agent, nil
	case errors.Is(err, resource.ErrAgentNotFound):
		return nil, ErrNotAuthorized
	}
	if ctx.Err() == nil { // else the caller left
		g.logger.Warn("read agent failed; the agent is told to try again", "error", err)
	}
	return nil, ErrUnavailable
}

// outcomeOf is the metric label of a message that was not accepted.
func outcomeOf(err error) string {
	if errors.Is(err, ErrUnavailable) {
		return "error"
	}
	return "invalid"
}

// sharedRenewals is how many renewals fit into the time in which a lease that
// was passed over has to be named twice to prove two machines (ADR-134 §1): two
// minutes with the default heartbeat, and more when agents renew more rarely.
const sharedRenewals = 8

func (g *Gateway) handleRenew(ctx context.Context, data []byte, cert ClientCert, allow func(string) bool) ([]byte, error) {
	var request agentv1.RenewRequest
	// Revoked agents are accepted, so they learn they are revoked from a signed
	// answer rather than a timeout.
	agent, err := g.openSigned(ctx, agentv1.KindRenewRequest, data, agentv1.MaxControlMessageBytes, &request, true)
	if err != nil {
		g.metrics.renewals.WithLabelValues(outcomeOf(err)).Inc()
		if errors.Is(err, ErrUnavailable) {
			return nil, err
		}
		return nil, nil
	}
	if err := g.checkClientCert("renew", cert, agent.PublicKey); err != nil {
		g.metrics.renewals.WithLabelValues("invalid").Inc()
		return nil, err
	}
	// Judged before allow, so a replayed message does not use up the limit of
	// the agent it was taken from.
	if !withinClockSkew(request.SentAt) {
		g.metrics.renewals.WithLabelValues("clock").Inc()
		g.logger.Warn("agent lease renewal refused: replayed, or the host's clock is wrong", "agent_id", request.AgentID, "sent_at", request.SentAt)
		if agent.RevokedAt != nil {
			return nil, ErrNotAuthorized
		}
		now := g.now().UTC()
		g.recordClock(ctx, agent, request.SentAt.Sub(now), now)
		return nil, &ClockError{ServerTime: now}
	}
	if allow != nil && !allow(request.AgentID) {
		g.metrics.renewals.WithLabelValues("limited").Inc()
		return nil, ErrRateLimited
	}
	response := &agentv1.RenewResponse{ProtocolVersion: agentv1.ProtocolVersion, RequestID: request.RequestID, AgentID: request.AgentID}
	now := g.now().UTC()
	lease, err := g.newLease(now)
	if err == nil {
		storeCtx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
		defer cancel()
		err = g.store.RenewAgentLease(storeCtx, resource.RenewAgentLeaseCommand{
			AgentID:    request.AgentID,
			RequestID:  request.RequestID,
			LeaseID:    lease.LeaseID,
			ExpiresAt:  lease.ExpiresAt,
			Now:        now,
			ClientCert: cert.Presented,

			AgentVersion: request.AgentVersion,
			NamedLeaseID: request.LeaseID,
			Address:      cert.Address,
			SharedWindow: sharedRenewals * g.cfg.Heartbeat,
			OnMark: func(address, otherAddress string) {
				g.logger.Warn("agent renewed with a passed-over lease: a late request, or a second machine holds its key",
					"agent_id", request.AgentID, "address", address, "other_address", otherAddress)
			},
		})
	}
	switch {
	case err == nil:
		response.Lease = lease
		g.metrics.renewals.WithLabelValues("renewed").Inc()
	case errors.Is(err, resource.ErrRenewalRepeated):
		// An agent never sends one again; if something between retried its
		// request, it renews with a new one and goes on.
		g.logger.Warn("agent lease renewal refused: it was taken before", "agent_id", request.AgentID, "address", cert.Address)
		response.Error = &agentv1.Error{Code: agentv1.ErrorUnavailable, Retryable: true}
		g.metrics.renewals.WithLabelValues("repeated").Inc()
	case errors.Is(err, resource.ErrAgentRevoked):
		response.Error = &agentv1.Error{Code: agentv1.ErrorLeaseRevoked}
		g.metrics.renewals.WithLabelValues("revoked").Inc()
	case errors.Is(err, resource.ErrAgentNotFound):
		response.Error = &agentv1.Error{Code: agentv1.ErrorUnknownAgent}
		g.metrics.renewals.WithLabelValues("unknown").Inc()
	default:
		g.logger.Error("agent lease renewal failed", "agent_id", request.AgentID, "error", err)
		response.Error = &agentv1.Error{Code: agentv1.ErrorUnavailable, Retryable: true}
		g.metrics.renewals.WithLabelValues("error").Inc()
	}
	return g.seal(agentv1.KindRenewResponse, response), nil
}

// recordClock keeps that an agent's clock is wrong. Somebody who holds one old
// message can send it for ever, so a transaction is started for an agent once a
// minute at most, and none while the row just read says that the store would
// write nothing: its lease is live, or another server noted it. It is a limit of
// its own: the agent's rate limit is not used, and the call counts against its
// connection and address like any that proves nothing.
func (g *Gateway) recordClock(ctx context.Context, agent *resource.Agent, off time.Duration, now time.Time) {
	if !agent.LeaseExpiresAt.Before(now) || agent.ClockOffAt != nil && now.Sub(*agent.ClockOffAt) < time.Minute {
		return
	}
	if !g.clockNotes.take(agent.ID, now) {
		return
	}
	storeCtx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
	defer cancel()
	if err := g.store.RecordAgentClock(storeCtx, agent.ID, off, now); err != nil {
		g.logger.Warn("could not keep that an agent's clock is wrong", "agent_id", agent.ID, "error", err)
	}
}

// clockNotes remembers when this server last noted a wrong clock of an agent.
// Only a message signed by an enrolled agent gets in, so it holds one entry for
// each at most.
type clockNotes struct {
	mu sync.Mutex
	at map[string]time.Time
}

// take reports whether a minute passed since the last note, and counts now.
func (n *clockNotes) take(agentID string, now time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if last, ok := n.at[agentID]; ok && now.Sub(last) < time.Minute {
		return false
	}
	if n.at == nil {
		n.at = map[string]time.Time{}
	}
	n.at[agentID] = now
	return true
}

// processResult stores a result ReceiveResult has verified.
func (g *Gateway) processResult(result agentv1.Result) {
	g.metrics.results.WithLabelValues(string(result.Status)).Inc()
	handler := g.results.Load()
	if handler == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.cfg.ConnectTimeout)
	defer cancel()
	if err := (*handler)(ctx, result); err != nil {
		// Not acknowledged: the agent republishes and the result is retried.
		g.logger.Warn("agent result not stored; it will be redelivered", "agent_id", result.AgentID,
			"operation_id", result.OperationID, "error", err)
		return
	}
	if result.Status.Terminal() {
		if err := g.queueResultAck(ctx, result.AgentID, result.OperationID); err != nil {
			g.logger.Warn("acknowledge agent result", "agent_id", result.AgentID, "operation_id", result.OperationID, "error", err)
		}
	}
}

// queueResultAck records the acknowledgement of a stored terminal result; it
// reaches the agent over whichever replica holds its stream.
func (g *Gateway) queueResultAck(ctx context.Context, agentID, agentOperationID string) error {
	now := time.Now().UTC()
	id, err := randomID("cmd-")
	if err != nil {
		return err
	}
	return g.cfg.Commands.AddResultAck(ctx, resource.AgentCommand{CommandID: id, AgentID: agentID, AgentOperationID: agentOperationID,
		Type: resource.AgentCommandResultAck, CreatedAt: now, ExpiresAt: now.Add(g.cfg.CommandLifetime)})
}

// CommandLifetime is how long an agent accepts a command after issue.
func (g *Gateway) CommandLifetime() time.Duration { return g.cfg.CommandLifetime }

// Revoke revokes an agent; its next renewal is refused.
func (g *Gateway) Revoke(ctx context.Context, agentID string) error {
	return g.store.RevokeAgent(ctx, agentID, time.Now().UTC())
}
