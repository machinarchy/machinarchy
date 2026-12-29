// Package server is the agent-facing gRPC service of the agent gateway
// (ADR-059). Agents reach the controller only through it: they never see the
// delivery engine and hold no broker credential.
//
// Message bodies are the signed agentv1 envelopes, carried as opaque bytes
// (see codec.go), so authenticity does not depend on the transport. Methods:
//
//	Register   unary   signed registration (single-use enrolment token)
//	Renew      unary   signed lease renewal
//	SendResult unary   signed result, requires a live lease
//	Secrets    unary   signed request for the secret values of one command;
//	                   needs a live lease and the client certificate
//	Commands   stream  the agent opens it with a signed, lease-bound request
//	                   and then receives signed commands, acknowledging each
//
// The authenticated identity of a Commands stream is the agent ID proven by
// the opening request; it is never taken from later messages.
package grpc

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/agentgateway"
)

// ServiceName is the gRPC service name agents call.
const ServiceName = "machinarchy.agent.v1.AgentGateway"

// Defaults applied by New when a field is zero.
const (
	DefaultMaxStreams     = 10000
	DefaultOpenTimeout    = 10 * time.Second
	DefaultAckTimeout     = 30 * time.Second
	DefaultPollInterval   = 2 * time.Second
	DefaultCallsPerSecond = 20
	DefaultCallBurst      = 40
	maxAckBytes           = 128
)

// discardedAck is what an agent sends for a command it cannot authenticate, or
// whose ID is empty or too long to send back: it settles the command sent.
const discardedAck = "discarded"

// Config tunes the service. Zero values use the defaults above.
type Config struct {
	Gateway *agentgateway.Gateway
	Logger  *slog.Logger
	// TLS, when set, makes the service terminate TLS itself and ask clients
	// for a certificate (ADR-069). Without it the listener given to Serve is
	// used as it is, and no call has a certificate.
	TLS *tls.Config
	// RequireClientCert refuses calls without the agent's certificate.
	RequireClientCert bool
	// MaxStreams bounds concurrently open Commands streams.
	MaxStreams int
	// OpenTimeout bounds the wait for a stream's opening request.
	OpenTimeout time.Duration
	// AckTimeout is how long a delivered command may stay unacknowledged
	// before it is redelivered.
	AckTimeout time.Duration
	// PollInterval is how often an idle stream re-checks the lease.
	PollInterval time.Duration
	// CallsPerSecond and CallBurst limit the calls of each kind per agent, and
	// per client address those whose caller has not proven who it is.
	CallsPerSecond float64
	CallBurst      int
	// UnaryTimeout ends a unary call, also while its message still arrives.
	UnaryTimeout time.Duration
	// MaxPending and MaxPendingPerAddress bound the calls not yet finished
	// whose caller has not proven an identity. One over a bound is refused.
	MaxPending           int
	MaxPendingPerAddress int
	// MaxReading and MaxReadingPerAddress bound those of them whose message is
	// read or held. One over a bound waits.
	MaxReading           int
	MaxReadingPerAddress int
	// MaxConnections and MaxConnectionsPerAddress bound the connections
	// accepted by Serve.
	MaxConnections           int
	MaxConnectionsPerAddress int
	// Registerer receives the refusal and panic counters; nil registers nothing.
	Registerer prometheus.Registerer
}

// Server serves the agent gateway over gRPC.
type Server struct {
	cfg    Config
	logger *slog.Logger
	grpc   *grpc.Server

	limiters    *limiterCache
	pending     *quota // calls of callers that have not proven who they are
	reading     *quota // those of them whose message is read or held
	connections *quota
	refusals    *prometheus.CounterVec
	panics      *prometheus.CounterVec

	mu        sync.Mutex
	streams   map[string]*streamRef // agent ID -> its current stream
	openCount int
}

// New builds the service. Serve it with Serve.
func New(cfg Config) (*Server, error) {
	if cfg.Gateway == nil {
		return nil, errors.New("the agent gRPC service requires a gateway")
	}
	if cfg.RequireClientCert && cfg.TLS == nil {
		return nil, errors.New("requiring client certificates needs TLS")
	}
	if cfg.MaxStreams <= 0 {
		cfg.MaxStreams = DefaultMaxStreams
	}
	if cfg.OpenTimeout <= 0 {
		cfg.OpenTimeout = DefaultOpenTimeout
	}
	if cfg.AckTimeout <= 0 {
		cfg.AckTimeout = DefaultAckTimeout
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultPollInterval
	}
	if cfg.CallsPerSecond <= 0 {
		cfg.CallsPerSecond = DefaultCallsPerSecond
	}
	if cfg.CallBurst <= 0 {
		cfg.CallBurst = DefaultCallBurst
	}
	if cfg.UnaryTimeout <= 0 {
		cfg.UnaryTimeout = DefaultUnaryTimeout
	}
	if cfg.MaxPending <= 0 {
		cfg.MaxPending = DefaultMaxPending
	}
	if cfg.MaxPendingPerAddress <= 0 {
		cfg.MaxPendingPerAddress = DefaultMaxPendingPerAddress
	}
	if cfg.MaxReading <= 0 {
		cfg.MaxReading = DefaultMaxReading
	}
	if cfg.MaxReadingPerAddress <= 0 {
		cfg.MaxReadingPerAddress = DefaultMaxReadingPerAddress
	}
	if cfg.MaxConnections <= 0 {
		cfg.MaxConnections = DefaultMaxConnections
	}
	if cfg.MaxConnectionsPerAddress <= 0 {
		cfg.MaxConnectionsPerAddress = DefaultMaxConnectionsPerAddress
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	s := &Server{cfg: cfg, logger: cfg.Logger.With("component", "agent-grpc"),
		streams:     map[string]*streamRef{},
		pending:     newQuota(cfg.MaxPending, cfg.MaxPendingPerAddress),
		reading:     newQuota(cfg.MaxReading, cfg.MaxReadingPerAddress),
		connections: newQuota(cfg.MaxConnections, cfg.MaxConnectionsPerAddress),
		refusals:    newRefusals(cfg.Registerer),
		panics:      newPanics(cfg.Registerer),
		limiters:    newLimiterCache(maxLimiters, rate.Limit(cfg.CallsPerSecond), cfg.CallBurst)}
	options := []grpc.ServerOption{
		grpc.ForceServerCodecV2(codec{}),
		grpc.MaxRecvMsgSize(agentv1.MaxResultMessageBytes),
		grpc.MaxConcurrentStreams(maxStreamsPerConnection),
		grpc.MaxHeaderListSize(maxHeaderBytes),
		grpc.StaticStreamWindowSize(windowBytes),
		grpc.StaticConnWindowSize(windowBytes),
		grpc.ConnectionTimeout(handshakeTimeout),
		grpc.InTapHandle(s.tap),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: time.Minute, Timeout: keepaliveTimeout,
			MaxConnectionIdle: maxConnectionIdle}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 20 * time.Second, PermitWithoutStream: true}),
	}
	if cfg.TLS != nil {
		// The certificate is requested, not verified: the gateway compares its
		// key with the key of the agent that signed the message.
		config := cfg.TLS.Clone()
		config.MinVersion, config.ClientAuth = tls.VersionTLS13, tls.RequestClientCert
		options = append(options, grpc.Creds(credentials.NewTLS(config)))
	}
	s.grpc = grpc.NewServer(options...)
	s.grpc.RegisterService(&serviceDesc, s)
	return s, nil
}

// Serve accepts connections on l until Stop. With Config.TLS, l is a plain
// listener; otherwise the caller decides what it carries.
func (s *Server) Serve(l net.Listener) error {
	return s.grpc.Serve(limitedListener{Listener: l, server: s})
}

// Stop closes all connections and streams.
func (s *Server) Stop() { s.grpc.Stop() }

// GracefulStop stops accepting calls and waits for open ones.
func (s *Server) GracefulStop() { s.grpc.GracefulStop() }

func clientKey(ctx context.Context) string {
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		return addressKey(p.Addr)
	}
	return "ip:unknown"
}

func addressKey(addr net.Addr) string {
	if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		return "ip:" + host
	}
	return "ip:" + addr.String()
}

// clientCert reports the certificate TLS accepted on this connection.
func (s *Server) clientCert(ctx context.Context) agentgateway.ClientCert {
	cert := agentgateway.ClientCert{Required: s.cfg.RequireClientCert}
	p, ok := peer.FromContext(ctx)
	if !ok {
		return cert
	}
	if p.Addr != nil {
		if host, _, err := net.SplitHostPort(p.Addr.String()); err == nil {
			cert.Address = host
		}
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(info.State.PeerCertificates) == 0 {
		return cert
	}
	cert.Presented = true
	cert.Key, _ = info.State.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	return cert
}

// answer turns a gateway reply into a gRPC one.
func answer(out []byte, err error) (*frame, error) {
	if err != nil {
		return nil, errUnauthorized
	}
	return reply(out)
}

var (
	errInvalid      = status.Error(codes.InvalidArgument, "invalid request")
	errUnauthorized = status.Error(codes.Unauthenticated, "not authorized")
	errUnavailable  = status.Error(codes.Unavailable, "gateway unavailable")
)

// reply answers a request whose handler produced no answer ("nil means send
// nothing") with a generic error, never with detail.
func reply(out []byte) (*frame, error) {
	if out == nil {
		return nil, errInvalid
	}
	return &frame{data: out}, nil
}

func (s *Server) register(ctx context.Context, in *frame) (*frame, error) {
	// The registration is done, so an agent over its limit still gets its
	// answer, but the call then counts against its connection and address.
	registered := func(agentID string) { s.verified(ctx, "register:")(agentID) }
	return answer(s.cfg.Gateway.Register(ctx, in.data, s.clientCert(ctx), registered))
}

// ServerTimeKey is the trailer of a renewal refused for the agent's clock: the
// server's time, RFC 3339 in UTC.
const ServerTimeKey = "machinarchy-server-time"

func (s *Server) renew(ctx context.Context, in *frame) (*frame, error) {
	out, err := s.cfg.Gateway.Renew(ctx, in.data, s.clientCert(ctx), s.verified(ctx, "renew:"))
	if errors.Is(err, agentgateway.ErrRateLimited) {
		return nil, status.Error(codes.ResourceExhausted, "too many requests")
	}
	if errors.Is(err, agentgateway.ErrUnavailable) {
		return nil, errUnavailable
	}
	// Beside the refusal, in a trailer: an agent that does not know it reads
	// the refusal alone. The signed answers have no place for it, and agents
	// refuse fields they do not know.
	var clock *agentgateway.ClockError
	if errors.As(err, &clock) {
		if trailerErr := grpc.SetTrailer(ctx, metadata.Pairs(ServerTimeKey, clock.ServerTime.Format(time.RFC3339))); trailerErr != nil {
			return nil, trailerErr
		}
	}
	return answer(out, err)
}

func (s *Server) sendResult(ctx context.Context, in *frame) (*frame, error) {
	err := s.cfg.Gateway.ReceiveResult(ctx, in.data, s.clientCert(ctx), s.verified(ctx, "agent:"))
	switch {
	case err == nil:
		return &frame{}, nil
	case errors.Is(err, agentgateway.ErrRateLimited):
		return nil, status.Error(codes.ResourceExhausted, "too many results")
	case errors.Is(err, agentgateway.ErrNotAuthorized):
		return nil, errUnauthorized
	default:
		return nil, status.Error(codes.Unavailable, "result could not be stored")
	}
}

func (s *Server) secrets(ctx context.Context, in *frame) (*frame, error) {
	out, err := s.cfg.Gateway.Secrets(ctx, in.data, s.clientCert(ctx), s.verified(ctx, "secrets:"))
	switch {
	case err == nil:
		return reply(out)
	case errors.Is(err, agentgateway.ErrRateLimited):
		return nil, status.Error(codes.ResourceExhausted, "too many requests")
	case errors.Is(err, agentgateway.ErrNotAuthorized):
		return nil, errUnauthorized
	default:
		return nil, status.Error(codes.Unavailable, "secret values are not available")
	}
}

// verified is asked by the gateway once it has checked who the agent is: the
// agent's own rate limit applies, and a call within it gives back its pending
// place. A call over it counts against the connection and address, like one
// without an identity, so an enrolled agent cannot make the service check
// messages without end.
func (s *Server) verified(ctx context.Context, limit string) func(agentID string) bool {
	return func(agentID string) bool {
		if !s.limiters.get(limit + agentID).Allow() {
			return false
		}
		proven(ctx)
		return true
	}
}

// streamRef identifies one open stream so only its owner frees the slot.
type streamRef struct {
	cancel context.CancelFunc
	done   chan struct{} // closed once the stream's handler has settled its delivery and released
}

// admit reserves a stream slot for agentID and replaces the agent's previous
// stream (a reconnect must not be locked out by a half-open old one).
//
// prev is closed when the replaced stream has finished, so the new stream can
// wait until the old one has returned its unacknowledged command to the queue;
// otherwise the new stream could be handed the next command first.
func (s *Server) admit(agentID string, cancel context.CancelFunc) (release func(), prev <-chan struct{}, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, replacing := s.streams[agentID]
	if !replacing && s.openCount >= s.cfg.MaxStreams {
		return nil, nil, status.Error(codes.ResourceExhausted, "too many open streams")
	}
	if replacing {
		old.cancel()
		prev = old.done
	} else {
		s.openCount++
	}
	ref := &streamRef{cancel: cancel, done: make(chan struct{})}
	s.streams[agentID] = ref
	var once sync.Once
	return func() {
		once.Do(func() {
			defer close(ref.done)
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.streams[agentID] == ref {
				delete(s.streams, agentID)
				s.openCount--
			}
		})
	}, prev, nil
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *Server) commands(stream grpc.ServerStream) error {
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	// 1. The first message proves identity and lease.
	first := make(chan *frame, 1)
	go func() {
		var in frame
		if err := s.receiveFirst(stream, &in); err != nil {
			first <- nil
			return
		}
		first <- &in
	}()
	var open *frame
	select {
	case open = <-first:
	case <-time.After(s.cfg.OpenTimeout):
		return status.Error(codes.DeadlineExceeded, "stream was not opened in time")
	case <-ctx.Done():
		return ctx.Err()
	}
	if open == nil {
		return errInvalid
	}
	agentID, err := s.cfg.Gateway.AuthenticateStream(ctx, open.data, s.clientCert(ctx))
	if errors.Is(err, agentgateway.ErrUnavailable) {
		return errUnavailable
	}
	if err != nil {
		return errUnauthorized
	}
	if !s.verified(ctx, "commands:")(agentID) {
		return status.Error(codes.ResourceExhausted, "too many requests")
	}
	release, prev, err := s.admit(agentID, cancel)
	if err != nil {
		return err
	}
	defer release()
	if prev != nil { // keep queue order: let the replaced stream requeue its unacked command first
		select {
		case <-prev:
		case <-time.After(s.cfg.AckTimeout):
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		}
	}
	s.logger.Info("agent stream opened", "agent_id", agentID)
	defer s.logger.Info("agent stream closed", "agent_id", agentID)

	// 2. Acknowledgements arrive on the same stream.
	// An acknowledgement counts only when it names the command sent last, so
	// one that arrives late cannot settle the next command. discardedAck names
	// none and settles the command sent.
	// sentMu makes "is it for this command" and the signal one step, so none
	// slips in while the next command is being sent.
	var sentMu sync.Mutex
	sent := "" // the ID of the command sent last
	acks := make(chan struct{}, 1)
	go func() {
		defer cancel()
		for {
			var in frame
			if err := s.receive(stream, &in); err != nil {
				return
			}
			if len(in.data) == 0 || len(in.data) > maxAckBytes {
				return // a malformed acknowledgement ends the stream
			}
			sentMu.Lock()
			if sent != "" && (string(in.data) == sent || string(in.data) == discardedAck) {
				select {
				case acks <- struct{}{}:
				default:
				}
			}
			sentMu.Unlock()
		}
	}()

	// 3. Deliver one command at a time, in queue order, until it is acknowledged.
	unsettled := func() {} // returns the command in hand to the queue, also after a panic
	defer func() { unsettled() }()
	for {
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		if err := s.cfg.Gateway.CheckStream(ctx, agentID); errors.Is(err, agentgateway.ErrUnavailable) {
			return errUnavailable
		} else if err != nil {
			return status.Error(codes.PermissionDenied, "lease revoked or expired")
		}
		delivery, ok, err := s.cfg.Gateway.NextCommand(ctx, agentID, s.cfg.PollInterval)
		if err != nil {
			if ctx.Err() != nil {
				return status.FromContextError(ctx.Err()).Err()
			}
			return status.Error(codes.Unavailable, "command queue unavailable")
		}
		if !ok {
			continue
		}
		unsettled = delivery.Nack
		sentMu.Lock()
		sent = delivery.CommandID
		select { // drop a stale acknowledgement
		case <-acks:
		default:
		}
		sentMu.Unlock()
		if err := stream.SendMsg(&frame{data: delivery.Payload}); err != nil {
			return err // unsettled returns the command
		}
		if !s.waitAck(ctx, acks, agentID) {
			delivery.Nack()
			unsettled = func() {}
			continue
		}
		delivery.Ack()
		unsettled = func() {}
	}
}

// waitAck waits for the acknowledgement of the delivered command; false means
// it timed out or the stream ended. A revoked agent stops waiting at the next
// poll tick.
func (s *Server) waitAck(ctx context.Context, acks <-chan struct{}, agentID string) bool {
	deadline := time.NewTimer(s.cfg.AckTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(s.cfg.PollInterval)
	defer tick.Stop()
	for {
		select {
		case <-acks:
			return true
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		case <-tick.C:
			if s.cfg.Gateway.CheckStream(ctx, agentID) != nil {
				return false
			}
		}
	}
}
