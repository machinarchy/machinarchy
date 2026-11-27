package middleware

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/telemetry"
	"github.com/prometheus/client_golang/prometheus"
)

// Denial targets besides permission names.
const (
	DeniedOwnerOnly    = "owner_only"
	DeniedHumanSession = "human_session_required"

	deniedKey = "authz_denied"
	// DefaultDenialWindow is how long identical denials collapse into one event.
	DefaultDenialWindow = 15 * time.Minute
	// DefaultDenialKeys bounds the in-process dedupe table.
	DefaultDenialKeys  = 4096
	denialWriteTimeout = 5 * time.Second
)

// markDenied tells DenialAuditor which rule refused the request.
func markDenied(c echo.Context, target string) { c.Set(deniedKey, target) }

type denialKey struct {
	workspace, user, token int
	target, route, method  string
}

type denialState struct {
	until      time.Time
	suppressed int
}

// DenialAuditor records authz.denied events for authenticated principals
// (ADR-040). Every denial is counted in a metric; the audit trail gets the
// first denial per workspace, actor, rule, and route, then at most one more per
// window carrying the suppressed count, so a 403 loop cannot grow the hash
// chain. The table is per process; with several replicas each records its own
// first denial. A failed audit write is logged and never changes the response.
type DenialAuditor struct {
	store  domain.AuthzDenialStore
	logger *slog.Logger
	now    func() time.Time
	window time.Duration
	max    int
	count  *prometheus.CounterVec

	mu   sync.Mutex
	seen map[denialKey]*denialState
}

// NewDenialAuditor builds the auditor. registerer and logger may be nil.
func NewDenialAuditor(store domain.AuthzDenialStore, registerer prometheus.Registerer, logger *slog.Logger) *DenialAuditor {
	if logger == nil {
		logger = slog.Default()
	}
	a := &DenialAuditor{store: store, logger: logger, now: time.Now, window: DefaultDenialWindow, max: DefaultDenialKeys,
		seen: map[denialKey]*denialState{},
		count: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "authz_denied_total",
			Help: "Requests refused by a permission, owner, or human-session rule."}, []string{"target"})}
	telemetry.MustRegister(registerer, a.count)
	return a
}

// Middleware runs after authentication and AuditActor.
func (a *DenialAuditor) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			err := next(c)
			if target, ok := c.Get(deniedKey).(string); ok && target != "" {
				a.record(c, target)
			}
			return err
		}
	}
}

func (a *DenialAuditor) record(c echo.Context, target string) {
	a.count.WithLabelValues(target).Inc()
	principal, ok := Principal(c)
	if !ok || a.store == nil || principal.WorkspaceID <= 0 {
		return
	}
	via := "session"
	if principal.APITokenID != 0 {
		via = "api_token"
	}
	attempt := domain.DeniedAttempt{WorkspaceID: principal.WorkspaceID, Target: target, Method: c.Request().Method,
		Route: c.Path(), Role: principal.Role, Via: via}
	suppressed, write := a.admit(denialKey{principal.WorkspaceID, principal.UserID, principal.APITokenID, target, attempt.Route, attempt.Method})
	if !write {
		return
	}
	attempt.Suppressed = suppressed
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request().Context()), denialWriteTimeout)
	defer cancel()
	if err := a.store.RecordAuthzDenial(ctx, attempt); err != nil {
		a.logger.Error("record authz denial audit", "error", err, "target", target)
	}
}

// admit reports whether to write an event now, and how many identical
// denials were dropped since the last one.
func (a *DenialAuditor) admit(key denialKey) (int, bool) {
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if state, ok := a.seen[key]; ok && now.Before(state.until) {
		state.suppressed++
		return 0, false
	} else if ok {
		suppressed := state.suppressed
		state.until, state.suppressed = now.Add(a.window), 0
		return suppressed, true
	}
	if len(a.seen) >= a.max {
		for k, v := range a.seen {
			if !now.Before(v.until) {
				delete(a.seen, k)
			}
		}
		for k := range a.seen {
			if len(a.seen) < a.max {
				break
			}
			delete(a.seen, k)
		}
	}
	a.seen[key] = &denialState{until: now.Add(a.window)}
	return 0, true
}
