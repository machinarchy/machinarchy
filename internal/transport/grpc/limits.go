package grpc

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/tap"
)

// What one caller can make the service hold, before it has proven who it is
// (threat model, "Agent gateway").
const (
	DefaultUnaryTimeout             = 30 * time.Second
	DefaultMaxPending               = 256
	DefaultMaxPendingPerAddress     = 64
	DefaultMaxConnections           = 10000
	DefaultMaxConnectionsPerAddress = 1000

	// An agent has one Commands stream and a few unary calls at a time.
	maxStreamsPerConnection = 16
	maxHeaderBytes          = 8 << 10
	// windowBytes fixes the flow-control windows: with the library's dynamic
	// ones a stream may buffer megabytes beyond its message.
	windowBytes       = 64 << 10
	handshakeTimeout  = 20 * time.Second
	maxConnectionIdle = 5 * time.Minute // an agent always has its stream open
	keepaliveTimeout  = 20 * time.Second
)

// Reasons of a refusal, the only label of the refusal counter.
const (
	refusedRate               = "rate"
	refusedPending            = "pending"
	refusedAddressPending     = "address_pending"
	refusedConnections        = "connections"
	refusedAddressConnections = "address_connections"
)

func newRefusals(registerer prometheus.Registerer) *prometheus.CounterVec {
	return registerCounter(registerer, "grpc_refused_total", "Agent gRPC calls and connections refused by a limit.", "reason")
}

// registerCounter returns the counter registered under name, or a new one.
func registerCounter(registerer prometheus.Registerer, name, help, label string) *prometheus.CounterVec {
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_gateway",
		Name: name, Help: help}, []string{label})
	if registerer == nil {
		return counter
	}
	var registered prometheus.AlreadyRegisteredError
	if err := registerer.Register(counter); errors.As(err, &registered) {
		return registered.ExistingCollector.(*prometheus.CounterVec)
	}
	return counter
}

// quota counts what is held, in total and per client address.
type quota struct {
	max, maxPerKey int

	mu    sync.Mutex
	total int
	keys  map[string]int
}

func newQuota(total, perKey int) *quota {
	return &quota{max: total, maxPerKey: perKey, keys: map[string]int{}}
}

// acquire takes one place for key. release frees it, once. Without a place,
// full and perKey say which bound was reached.
func (q *quota) acquire(key string) (release func(), ok, perKey bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.keys[key] >= q.maxPerKey {
		return nil, false, true
	}
	if q.total >= q.max {
		return nil, false, false
	}
	q.total++
	q.keys[key]++
	return sync.OnceFunc(func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.total--
		if q.keys[key]--; q.keys[key] == 0 {
			delete(q.keys, key)
		}
	}), true, false
}

// releaseKey carries the release of a call's pending place in its context.
type releaseKey struct{}

// proven frees the pending place of a call whose caller has proven who it is.
func proven(ctx context.Context) {
	if release, ok := ctx.Value(releaseKey{}).(func()); ok {
		release()
	}
}

// tap runs before a call is accepted and before its message is read, so a
// refused call holds nothing. It must not block.
func (s *Server) tap(ctx context.Context, info *tap.Info) (context.Context, error) {
	key := clientKey(ctx)
	if !s.limiters.get(key).Allow() {
		return nil, s.refuse(refusedRate, "too many requests")
	}
	release, ok, perKey := s.pending.acquire(key)
	if !ok {
		reason := refusedPending
		if perKey {
			reason = refusedAddressPending
		}
		return nil, s.refuse(reason, "too many unfinished requests")
	}
	ctx = context.WithValue(ctx, releaseKey{}, release)
	// ctx ends when the call does, which frees the place in every case.
	if info.FullMethodName != "/"+ServiceName+"/Commands" {
		timed, cancel := context.WithTimeout(ctx, s.cfg.UnaryTimeout)
		context.AfterFunc(timed, func() { cancel(); release() })
		return timed, nil
	}
	context.AfterFunc(ctx, release)
	return ctx, nil
}

func (s *Server) refuse(reason, message string) error {
	s.refusals.WithLabelValues(reason).Inc()
	return status.Error(codes.ResourceExhausted, message)
}

// limitedListener closes a connection over a bound as soon as it is accepted,
// before TLS or HTTP/2 spend anything on it.
type limitedListener struct {
	net.Listener
	server *Server
}

func (l limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		release, ok, perKey := l.server.connections.acquire(addressKey(conn.RemoteAddr()))
		if ok {
			setUserTimeout(conn, keepaliveTimeout)
			return &limitedConn{Conn: conn, release: release}, nil
		}
		reason := refusedConnections
		if perKey {
			reason = refusedAddressConnections
		}
		l.server.refusals.WithLabelValues(reason).Inc()
		_ = conn.Close()
	}
}

type limitedConn struct {
	net.Conn
	release func()
}

func (c *limitedConn) Close() error {
	defer c.release()
	return c.Conn.Close()
}
