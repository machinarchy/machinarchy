package grpc

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/tap"
)

// What one caller can make the service hold, before it has proven who it is
// (threat model, "Agent gateway").
const (
	DefaultUnaryTimeout             = 30 * time.Second
	DefaultMaxPending               = 2048
	DefaultMaxPendingPerAddress     = 512 // agents behind one address come back together
	DefaultMaxReading               = 128
	DefaultMaxReadingPerAddress     = 32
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

	// Calls without a proven caller that a connection may make beside the limit
	// of its address: a burst, then one per connectionCallEvery.
	connectionCallBurst = 10
	connectionCallEvery = 10 * time.Second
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

	mu      sync.Mutex
	total   int
	keys    map[string]int
	waiting []*waiter // in order of arrival
}

type waiter struct {
	key   string
	ready chan struct{} // closed once the waiter has its place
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
	return q.take(key), true, false
}

// take counts one place for key. q.mu is held.
func (q *quota) take(key string) (release func()) {
	q.total++
	q.keys[key]++
	return sync.OnceFunc(func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.free(key)
	})
}

// free gives the place of key to the first waiter that may have it. q.mu is held.
func (q *quota) free(key string) {
	q.total--
	if q.keys[key]--; q.keys[key] == 0 {
		delete(q.keys, key)
	}
	for i, w := range q.waiting {
		if q.total < q.max && q.keys[w.key] < q.maxPerKey {
			q.waiting = slices.Delete(q.waiting, i, i+1)
			q.total++
			q.keys[w.key]++
			close(w.ready)
			return
		}
	}
}

// wait takes one place for key as acquire does, and waits for it until ctx
// ends. The callers bound how many wait.
func (q *quota) wait(ctx context.Context, key string) (release func(), err error) {
	q.mu.Lock()
	if q.keys[key] < q.maxPerKey && q.total < q.max {
		defer q.mu.Unlock()
		return q.take(key), nil
	}
	w := &waiter{key: key, ready: make(chan struct{})}
	q.waiting = append(q.waiting, w)
	q.mu.Unlock()
	select {
	case <-w.ready:
		return sync.OnceFunc(func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			q.free(key)
		}), nil
	case <-ctx.Done():
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.Index(q.waiting, w); i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
	} else { // the place came at the same moment
		q.free(key)
	}
	return nil, ctx.Err()
}

// call is what the service keeps of a call until its caller is known.
type call struct {
	release func() // frees the pending place
	read    func() // frees the reading place; set before the message is read
	proven  atomic.Bool
}

type callKey struct{}

// proven frees the places of a call whose caller has proven who it is.
// The call then does not count against its connection and address.
func proven(ctx context.Context) {
	if c, ok := ctx.Value(callKey{}).(*call); ok {
		c.proven.Store(true)
		c.release()
		if c.read != nil {
			c.read()
		}
	}
}

// receiveFirst reads the message that says who the caller is, once the call
// has a reading place. It keeps the place until the caller is known or the
// call ends, because the message is held until then.
func (s *Server) receiveFirst(stream grpc.ServerStream, in *frame) error {
	ctx := stream.Context()
	release, err := s.reading.wait(ctx, clientKey(ctx))
	if err != nil {
		return status.FromContextError(err).Err()
	}
	context.AfterFunc(ctx, release)
	if c, ok := ctx.Value(callKey{}).(*call); ok {
		c.read = release
	}
	return s.receive(stream, in)
}

// callerLimits are the limits a call counts against when it ends and nobody
// has proven who made it.
type callerLimits struct {
	connection, address *rate.Limiter
}

// spent reports that neither the connection nor the address has a call left.
// Either is enough: agents that share the address of a noisy caller have
// connections of their own, and a new connection costs that caller a handshake.
func (l callerLimits) spent() bool {
	return l.connection.Tokens() < 1 && l.address.Tokens() < 1
}

func (l callerLimits) charge() {
	l.connection.Allow()
	l.address.Allow()
}

func (s *Server) callerLimits(ctx context.Context) callerLimits {
	address := s.limiters.get(clientKey(ctx))
	if p, ok := peer.FromContext(ctx); ok {
		if a, ok := p.Addr.(connectionAddr); ok {
			return callerLimits{connection: a.calls, address: address}
		}
	}
	return callerLimits{connection: address, address: address}
}

// tap runs before a call is accepted and before its message is read, so a
// refused call holds nothing. It must not block.
func (s *Server) tap(ctx context.Context, info *tap.Info) (context.Context, error) {
	key, limits := clientKey(ctx), s.callerLimits(ctx)
	if limits.spent() {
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
	c := &call{release: release}
	ctx = context.WithValue(ctx, callKey{}, c)
	// ctx ends when the call does, however it ends.
	ended := func() {
		if !c.proven.Load() {
			limits.charge()
		}
		release()
	}
	if info.FullMethodName != "/"+ServiceName+"/Commands" {
		timed, cancel := context.WithTimeout(ctx, s.cfg.UnaryTimeout)
		context.AfterFunc(timed, func() { cancel(); ended() })
		return timed, nil
	}
	context.AfterFunc(ctx, ended)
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
			return &limitedConn{Conn: conn, release: release, addr: connectionAddr{Addr: conn.RemoteAddr(),
				calls: rate.NewLimiter(rate.Every(connectionCallEvery), connectionCallBurst)}}, nil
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
	addr    connectionAddr
}

// connectionAddr is a client address that carries the limit of its connection,
// because the address is all of a connection that gRPC shows to tap.
type connectionAddr struct {
	net.Addr
	calls *rate.Limiter
}

func (c *limitedConn) RemoteAddr() net.Addr { return c.addr }

func (c *limitedConn) Close() error {
	defer c.release()
	return c.Conn.Close()
}
