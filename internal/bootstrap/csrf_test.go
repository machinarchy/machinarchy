package bootstrap

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// TestCookieWritesMustBeSameOrigin drives the wired server with the owner's
// session as the browser sends it: another origin cannot write with it, and
// the refusal is audited. The same session as a bearer token needs no Origin.
func TestCookieWritesMustBeSameOrigin(t *testing.T) {
	c := newEngineServer(t, bootconfig.SQLite, "csrf", "csrf-owner-secret-phrase")
	var session struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "csrf-owner-secret-phrase"}, http.StatusOK, &session)

	sent := 0
	withCookie := func(method, origin string) int {
		sent++
		request := httptest.NewRequest(method, "/api/v1/environments", strings.NewReader(fmt.Sprintf(`{"name":"csrf-%d"}`, sent)))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: "auth_token", Value: session.Token})
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		c.handler.ServeHTTP(response, request)
		return response.Code
	}

	if got := withCookie(http.MethodPost, "https://evil.test"); got != http.StatusForbidden {
		t.Fatalf("cross-site cookie POST = %d, want 403", got)
	}
	var events []domain.AuditEvent
	c.mustJSON(http.MethodGet, "/api/v1/audit/events?action=authz.denied", session.Token, nil, http.StatusOK, &events)
	if len(events) != 1 || events[0].TargetID != "cross_origin" || events[0].Details["route"] != "/api/v1/environments" {
		t.Fatalf("denial events = %+v, want one cross_origin", events)
	}
	if got := withCookie(http.MethodGet, "https://evil.test"); got != http.StatusOK {
		t.Fatalf("cookie GET = %d, want 200", got)
	}
	// httptest requests are for example.com.
	if got := withCookie(http.MethodPost, "http://example.com"); got != http.StatusCreated {
		t.Fatalf("same-origin cookie POST = %d, want 201", got)
	}
	// A development default of MACHINARCHY_CORS_ALLOWED_ORIGINS.
	if got := withCookie(http.MethodPost, bootconfig.DevelopmentCORSOrigins[0]); got != http.StatusCreated {
		t.Fatalf("cookie POST from a configured origin = %d, want 201", got)
	}
	c.mustJSON(http.MethodPost, "/api/v1/environments", session.Token, map[string]string{"name": "csrf-bearer"}, http.StatusCreated, nil)
}
