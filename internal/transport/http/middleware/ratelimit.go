package middleware

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"

	"github.com/labstack/echo/v4"
	"golang.org/x/time/rate"
)

type clientTracker struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Config sizes each client's token bucket (AUDIT S-10). Limits are kept in
// memory, so each replica enforces them separately.
type Config struct {
	RequestsPerSec float64
	Burst          int
	// SecureCookie selects the name of the session cookie, as in JWTAuth.
	SecureCookie bool
	// Network says which client addresses share a bucket; nil means
	// domain.ClientKey.
	Network func(ip string) string
}

// Validate checks configuration parameters for logical errors or out-of-bounds values
func (c *Config) Validate() error {
	if c.RequestsPerSec <= 0 {
		return errors.New("rate limit RequestsPerSec must be greater than 0")
	}
	if c.Burst <= 0 {
		return errors.New("rate limit Burst must be greater than 0")
	}
	return nil
}

// RateLimiter enforces request rate limits for incoming HTTP traffic.
type RateLimiter struct {
	shards   [clientShardCount]clientShard
	known    credentials
	seed     uint64
	config   Config
	quit     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

type clientShard struct {
	mu      sync.Mutex
	clients map[string]*clientTracker
}

const (
	maxTrackedClients  = 10000 // Bound client state to prevent memory bloat.
	clientShardCount   = 64    // Reduce lock contention across independent client IPs.
	maxClientsPerShard = (maxTrackedClients + clientShardCount - 1) / clientShardCount
	idleClientTTL      = 10 * time.Minute // Forget clients idle this long; their bucket is full again anyway.
)

// NewRateLimiter creates an encapsulated RateLimiter instance and validates config.
func NewRateLimiter(cfg Config) (*RateLimiter, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if cfg.Network == nil {
		cfg.Network = domain.ClientKey
	}
	var seedBytes [8]byte
	if _, err := rand.Read(seedBytes[:]); err != nil {
		return nil, fmt.Errorf("initialize rate limiter shard hash: %w", err)
	}
	rl := &RateLimiter{
		config: cfg,
		seed:   binary.LittleEndian.Uint64(seedBytes[:]),
		quit:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	for i := range rl.shards {
		rl.shards[i].clients = make(map[string]*clientTracker)
	}

	rl.startCleanupWorker()
	return rl, nil
}

// startCleanupWorker runs a background ticker to prune old inactive IP entries, stoppable via quit channel.
func (rl *RateLimiter) startCleanupWorker() {
	ticker := time.NewTicker(5 * time.Minute)
	go func() {
		defer close(rl.done)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				now := time.Now()
				for i := range rl.shards {
					shard := &rl.shards[i]
					shard.mu.Lock()
					for ip, tracker := range shard.clients {
						if now.Sub(tracker.lastSeen) > idleClientTTL {
							delete(shard.clients, ip)
						}
					}
					shard.mu.Unlock()
				}
				rl.known.prune(now)
			case <-rl.quit:
				return
			}
		}
	}()
}

// Stop gracefully shuts down the background cleanup goroutine.
func (rl *RateLimiter) Stop() {
	rl.stopOnce.Do(func() {
		close(rl.quit)
	})
	<-rl.done
}

// Middleware returns the Echo middleware function using this RateLimiter
// instance. Each signed-in user, each API token and, for all other requests,
// each client network (Config.Network of the client address) has one token bucket. A request without a token is refused with 429 and
// a Retry-After of when the next token arrives; there is no escalating ban, so
// a client that slows down is served again at once.
//
// It runs before the credential is checked, so that guesses beyond the limit
// cost no database query. A credential therefore counts for the network until
// a request with it was accepted, and again after one was not.
func (rl *RateLimiter) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			network := rl.config.Network(clientIP(c))
			key, signedIn := network, false
			credential, _ := tokenFromRequest(c, SessionCookieName(rl.config.SecureCookie))
			hash := sha256.Sum256([]byte(credential))
			if credential != "" {
				if owner, ok := rl.known.keyOf(hash, time.Now()); ok {
					key, signedIn = owner, true
				}
			}
			if wait := rl.take(key); wait > 0 {
				c.Response().Header().Set("Retry-After", strconv.FormatInt(int64(math.Ceil(wait.Seconds())), 10))
				return httperr.Status(c, http.StatusTooManyRequests, "Rate limit exceeded; retry after the time in Retry-After.")
			}
			err := next(c)
			if principal, ok := Principal(c); ok && credential != "" {
				rl.known.remember(hash, principalKeyOf(principal), time.Now())
			} else if signedIn {
				rl.known.forget(hash)
				rl.take(network)
			}
			return err
		}
	}
}

func clientIP(c echo.Context) string {
	if ip := c.RealIP(); ip != "" {
		return ip
	}
	if host, _, err := net.SplitHostPort(c.Request().RemoteAddr); err == nil {
		return host
	}
	return c.Request().RemoteAddr
}

// principalKeyOf names the bucket of a caller; it cannot be a client network.
func principalKeyOf(principal domain.Principal) string {
	if principal.APITokenID != 0 {
		return fmt.Sprintf("token:%d", principal.APITokenID)
	}
	return fmt.Sprintf("user:%d:%d", principal.WorkspaceID, principal.UserID)
}

// take uses one token of key's bucket. When there is none it uses nothing and
// returns the wait for the next.
func (rl *RateLimiter) take(key string) time.Duration {
	shard := rl.shardFor(key)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	now := time.Now()
	tracker, exists := shard.clients[key]
	if !exists {
		// Bound memory: past capacity, forget the longest-idle client.
		if len(shard.clients) >= maxClientsPerShard {
			var oldestKey string
			var oldestTime time.Time
			for existing, t := range shard.clients {
				if oldestKey == "" || t.lastSeen.Before(oldestTime) {
					oldestTime = t.lastSeen
					oldestKey = existing
				}
			}
			delete(shard.clients, oldestKey)
		}
		tracker = &clientTracker{limiter: rate.NewLimiter(rate.Limit(rl.config.RequestsPerSec), rl.config.Burst)}
		shard.clients[key] = tracker
	}
	tracker.lastSeen = now
	reservation := tracker.limiter.ReserveN(now, 1)
	wait := reservation.DelayFrom(now)
	if wait > 0 {
		reservation.CancelAt(now) // a refused request costs no token
	}
	return wait
}

// credentials remembers whose bucket an accepted credential uses, by its hash.
// It decides nothing else: every request is still authenticated.
type credentials struct {
	mu     sync.Mutex
	byHash map[[sha256.Size]byte]*knownCredential
}

type knownCredential struct {
	key      string
	lastSeen time.Time
}

func (k *credentials) keyOf(hash [sha256.Size]byte, now time.Time) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	known, ok := k.byHash[hash]
	if !ok {
		return "", false
	}
	known.lastSeen = now
	return known.key, true
}

func (k *credentials) remember(hash [sha256.Size]byte, key string, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.byHash == nil {
		k.byHash = map[[sha256.Size]byte]*knownCredential{}
	}
	if _, ok := k.byHash[hash]; !ok && len(k.byHash) >= maxTrackedClients {
		var oldest [sha256.Size]byte
		var oldestTime time.Time
		for existing, known := range k.byHash {
			if oldestTime.IsZero() || known.lastSeen.Before(oldestTime) {
				oldest, oldestTime = existing, known.lastSeen
			}
		}
		delete(k.byHash, oldest)
	}
	k.byHash[hash] = &knownCredential{key: key, lastSeen: now}
}

func (k *credentials) forget(hash [sha256.Size]byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.byHash, hash)
}

func (k *credentials) prune(now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for hash, known := range k.byHash {
		if now.Sub(known.lastSeen) > idleClientTTL {
			delete(k.byHash, hash)
		}
	}
}

func (rl *RateLimiter) shardFor(key string) *clientShard {
	const offset = uint64(14695981039346656037)
	const prime = uint64(1099511628211)
	hash := rl.seed ^ offset
	for i := 0; i < len(key); i++ {
		hash ^= uint64(key[i])
		hash *= prime
	}
	return &rl.shards[hash%clientShardCount]
}
