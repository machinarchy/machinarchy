package middleware_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

type rejectionRecorder struct {
	known *domain.RejectedToken
	got   []domain.RejectedToken
	actor domain.AuditActor
	fail  error
}

func (r *rejectionRecorder) IdentifyRejectedAPIToken(context.Context, string) (*domain.RejectedToken, error) {
	if r.fail != nil {
		return nil, r.fail
	}
	if r.known == nil {
		return nil, domain.ErrAPITokenNotFound
	}
	copied := *r.known
	return &copied, nil
}

func (r *rejectionRecorder) RecordTokenRejection(ctx context.Context, rejected domain.RejectedToken) error {
	r.actor, _ = domain.AuditActorFrom(ctx)
	r.got = append(r.got, rejected)
	return r.fail
}

// deadTokens refuses every API token.
type deadTokens struct{ accessStoreStub }

func (*deadTokens) ResolveAPIToken(context.Context, string) (*domain.Principal, error) {
	return nil, domain.ErrAPITokenNotFound
}

type rejectionFixture struct {
	e       *echo.Echo
	auditor *middleware.TokenAuditor
	logs    *bytes.Buffer
	reg     *prometheus.Registry
}

func newRejectionFixture(t *testing.T, store domain.TokenRejectionStore) rejectionFixture {
	t.Helper()
	f := rejectionFixture{e: echo.New(), logs: &bytes.Buffer{}, reg: prometheus.NewRegistry()}
	f.auditor = middleware.NewTokenAuditor(store, f.reg, slog.New(slog.NewTextHandler(f.logs, nil)))
	f.e.IPExtractor = echo.ExtractIPDirect()
	f.e.GET("/x", func(c echo.Context) error { return c.NoContent(http.StatusOK) },
		middleware.JWTAuth(keyring(t), 24*time.Hour, false, &deadTokens{}, sessionStoreStub{}, f.auditor))
	return f
}

func (f rejectionFixture) get(token, remote string) (int, string) {
	request := httptest.NewRequest(http.MethodGet, "/x", nil)
	if remote != "" {
		request.RemoteAddr = remote
	}
	if token != "" {
		request.Header.Set(echo.HeaderAuthorization, "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	f.e.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

func (f rejectionFixture) count(t *testing.T, reason string) float64 {
	t.Helper()
	families, err := f.reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() == "machinarchy_auth_token_rejected_total" {
			for _, metric := range family.GetMetric() {
				if metric.GetLabel()[0].GetValue() == reason {
					return metric.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func endedSessionToken(t *testing.T) string {
	t.Helper()
	now := time.Now()
	return sign(t, jwt.SigningMethodHS256, jwtSecret, domain.JWTCustomClaims{
		UserID: 7, WorkspaceID: 11, Username: "alice", SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "machinarchy",
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))},
	})
}

func TestTokenAuditorAuditsEndedSessionOncePerWindow(t *testing.T) {
	store := &rejectionRecorder{}
	f := newRejectionFixture(t, store)
	now := time.Unix(1000, 0)
	middleware.SetTokenClock(f.auditor, func() time.Time { return now })
	token := endedSessionToken(t)

	for i := 0; i < 5; i++ {
		if code, _ := f.get(token, ""); code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", code)
		}
	}
	if len(store.got) != 1 {
		t.Fatalf("events = %d, want 1 (flood bound)", len(store.got))
	}
	got := store.got[0]
	if got.Reason != domain.TokenRejectedSessionEnded || got.WorkspaceID != 11 || got.UserID != 7 ||
		got.Session != sessionID[:8] || got.Network == "" {
		t.Errorf("event = %+v", got)
	}
	if store.actor.UserID != 0 || store.actor.Source != "api" {
		t.Errorf("actor = %+v, want no user: the presenter is not authenticated", store.actor)
	}
	if n := f.count(t, domain.TokenRejectedSessionEnded); n != 5 {
		t.Errorf("metric = %v, want 5", n)
	}
	now = now.Add(middleware.DefaultDenialWindow + time.Second)
	f.get(token, "")
	if len(store.got) != 2 || store.got[1].Suppressed != 4 {
		t.Errorf("events = %+v, want a second event carrying suppressed=4", store.got)
	}
	if strings.Contains(f.logs.String(), token) {
		t.Error("the token was logged")
	}
}

func TestTokenAuditorAPITokens(t *testing.T) {
	const raw = "mch_pat_dead-secret"
	store := &rejectionRecorder{known: &domain.RejectedToken{WorkspaceID: 11, UserID: 7, APITokenID: 42, Reason: domain.TokenRejectedAPIRevoked}}
	f := newRejectionFixture(t, store)
	for i := 0; i < 3; i++ {
		f.get(raw, "")
	}
	if len(store.got) != 1 || store.got[0].APITokenID != 42 || store.got[0].Reason != domain.TokenRejectedAPIRevoked {
		t.Fatalf("events = %+v, want one api_token_revoked", store.got)
	}

	unknown := &rejectionRecorder{}
	f = newRejectionFixture(t, unknown)
	for i := 0; i < 3; i++ {
		f.get(raw, "")
	}
	if len(unknown.got) != 0 || strings.Count(f.logs.String(), domain.TokenRejectedAPIUnknown) != 1 {
		t.Errorf("unknown token: events = %+v, logs = %q", unknown.got, f.logs)
	}
	if strings.Contains(f.logs.String(), "dead-secret") {
		t.Error("the token was logged")
	}
}

func TestTokenAuditorBoundsAnonymousRejections(t *testing.T) {
	store := &rejectionRecorder{}
	f := newRejectionFixture(t, store)
	for i := 0; i < 50; i++ {
		f.get(fmt.Sprintf("garbage-%d", i), "")
	}
	if n := strings.Count(f.logs.String(), "\n"); n != 1 {
		t.Fatalf("log lines = %d, want 1", n)
	}
	// Many source networks cannot grow the log past the table size.
	for i := 0; i < middleware.DefaultDenialKeys+100; i++ {
		f.get("garbage", fmt.Sprintf("10.%d.%d.1:1234", i/256, i%256))
	}
	if n := strings.Count(f.logs.String(), "\n"); n != middleware.DefaultDenialKeys {
		t.Errorf("log lines = %d, want %d", n, middleware.DefaultDenialKeys)
	}
	if len(store.got) != 0 || strings.Contains(f.logs.String(), "garbage") {
		t.Errorf("events = %+v; no event and no token for an unattributable rejection", store.got)
	}
	// No credential at all is not a rejected token.
	before := f.count(t, domain.TokenRejectedInvalid)
	f.get("", "")
	if after := f.count(t, domain.TokenRejectedInvalid); after != before {
		t.Errorf("a request without a token was counted")
	}
}

func TestTokenAuditorNeverChangesTheResponse(t *testing.T) {
	plain := newRejectionFixture(t, nil)
	failing := newRejectionFixture(t, &rejectionRecorder{fail: errors.New("db down")})
	for _, token := range []string{endedSessionToken(t), "mch_pat_x", "garbage"} {
		wantCode, wantBody := plain.get(token, "")
		code, body := failing.get(token, "")
		if wantCode != http.StatusUnauthorized || code != wantCode || body != wantBody {
			t.Errorf("response = %d %q, want %d %q", code, body, wantCode, wantBody)
		}
	}
}
