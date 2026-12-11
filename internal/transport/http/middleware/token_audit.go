package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
	"github.com/prometheus/client_golang/prometheus"
)

type rejectedKey struct {
	workspace   domain.WorkspaceID
	user, token int
	reason      string
}

type anonymousKey struct{ reason, network string }

// TokenAuditor records credentials that authentication refused with 401
// (24.1). Every rejection is counted in a metric. A rejection tied to a
// workspace (a validly signed session that ended, or a stored API token) gets
// an auth.token_rejected event, at most one per API token (or per user, for
// sessions) and reason per window. Anything else has no audit chain: it is logged once per reason and
// client network per window, and not at all once the table is full. No path
// records the token. A failure here never changes the response. The tables are
// per process. A nil auditor records nothing.
type TokenAuditor struct {
	store  domain.TokenRejectionStore
	logger *slog.Logger
	now    func() time.Time
	count  *prometheus.CounterVec

	attributed *windowDedupe[rejectedKey]
	anonymous  *windowDedupe[anonymousKey]
}

// NewTokenAuditor builds the auditor. store, registerer and logger may be nil.
func NewTokenAuditor(store domain.TokenRejectionStore, registerer prometheus.Registerer, logger *slog.Logger) *TokenAuditor {
	if logger == nil {
		logger = slog.Default()
	}
	a := &TokenAuditor{store: store, logger: logger, now: time.Now,
		attributed: newWindowDedupe[rejectedKey](DefaultDenialWindow, DefaultDenialKeys, false),
		anonymous:  newWindowDedupe[anonymousKey](DefaultDenialWindow, DefaultDenialKeys, true),
		count: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "auth_token_rejected_total",
			Help: "Requests refused with 401 for a presented credential."}, []string{"reason"})}
	telemetry.MustRegister(registerer, a.count)
	return a
}

// invalid records a rejection that cannot be tied to a workspace.
func (a *TokenAuditor) invalid(c echo.Context, reason string) {
	if a == nil {
		return
	}
	a.count.WithLabelValues(reason).Inc()
	a.logAnonymous(c, reason)
}

// sessionEnded records a validly signed token whose session is not active.
func (a *TokenAuditor) sessionEnded(c echo.Context, claims *domain.JWTCustomClaims) {
	if a == nil {
		return
	}
	a.count.WithLabelValues(domain.TokenRejectedSessionEnded).Inc()
	// Parse has already checked the session ID's shape.
	a.record(c, domain.RejectedToken{WorkspaceID: claims.WorkspaceID, UserID: claims.UserID,
		Session: claims.SessionID[:8], Reason: domain.TokenRejectedSessionEnded})
}

// apiToken records a refused API token, looking up who it belonged to.
func (a *TokenAuditor) apiToken(c echo.Context, token string) {
	if a == nil {
		return
	}
	var rejected *domain.RejectedToken
	if a.store != nil {
		hash := sha256.Sum256([]byte(token))
		found, err := a.store.IdentifyRejectedAPIToken(c.Request().Context(), hex.EncodeToString(hash[:]))
		if err != nil && !errors.Is(err, domain.ErrAPITokenNotFound) {
			a.logger.Error("identify rejected API token", "error", err)
		} else if err == nil {
			rejected = found
		}
	}
	if rejected == nil {
		a.invalid(c, domain.TokenRejectedAPIUnknown)
		return
	}
	a.count.WithLabelValues(rejected.Reason).Inc()
	a.record(c, *rejected)
}

func (a *TokenAuditor) logAnonymous(c echo.Context, reason string) {
	network := domain.ClientKey(c.RealIP())
	if suppressed, write := a.anonymous.admit(anonymousKey{reason, network}, a.now()); write {
		a.logger.Warn("rejected authentication token", "reason", reason, "network", network, "suppressed", suppressed)
	}
}

func (a *TokenAuditor) record(c echo.Context, rejected domain.RejectedToken) {
	if a.store == nil || rejected.WorkspaceID <= 0 {
		a.logAnonymous(c, rejected.Reason)
		return
	}
	// Sessions share one key per user (APITokenID 0), so ending many sessions
	// does not multiply events.
	suppressed, write := a.attributed.admit(rejectedKey{rejected.WorkspaceID, rejected.UserID, rejected.APITokenID,
		rejected.Reason}, a.now())
	if !write {
		return
	}
	rejected.Suppressed, rejected.Network = suppressed, domain.ClientKey(c.RealIP())
	// The caller is not authenticated, so the event has no actor: the owner of
	// the credential is its target, not whoever presented it.
	ctx := domain.WithAuditActor(context.WithoutCancel(c.Request().Context()), domain.AuditActor{
		RequestID: c.Response().Header().Get(echo.HeaderXRequestID), Source: "api"})
	ctx, cancel := context.WithTimeout(ctx, denialWriteTimeout)
	defer cancel()
	if err := a.store.RecordTokenRejection(ctx, rejected); err != nil {
		a.logger.Error("record token rejection audit", "error", err, "reason", rejected.Reason)
	}
}
