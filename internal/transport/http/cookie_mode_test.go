package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/platform/sessionkey"
	v1 "github.com/machinarchy/machinarchy/internal/transport/http/v1"
)

type cookieModeAuth struct{ domain.AuthService }

func (cookieModeAuth) Logout(context.Context, string) error { return nil }

// ADR-120 §4: a production server that only this computer can open uses the
// plain cookie. Its other production rules stay: a page of another name that
// points to this computer is still refused, and HSTS is still sent.
func TestSessionCookieOfAServerOnThisComputer(t *testing.T) {
	const local = "http://127.0.0.1:8080"
	for _, tc := range []struct {
		name, origins, host, origin string
		environment                 bootconfig.Environment
		status                      int
		cookie                      string
		secure                      bool
	}{
		{"this computer", local, "127.0.0.1:8080", local, bootconfig.Production, 200, "auth_token", false},
		{"this computer, other name", local, "rebound.example:8080", "http://rebound.example:8080", bootconfig.Production, 403, "", false},
		{"this computer, localhost not listed", local, "localhost:8080", "http://localhost:8080", bootconfig.Production, 403, "", false},
		{"public", "https://console.example.com", "console.example.com", "https://console.example.com", bootconfig.Production, 200, "__Host-auth_token", true},
		{"both", local + ",https://console.example.com", "127.0.0.1:8080", local, bootconfig.Production, 200, "__Host-auth_token", true},
		{"development", "", "dev.example:8080", "http://dev.example:8080", bootconfig.Development, 200, "auth_token", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origins, err := bootconfig.ParseCORSOrigins(tc.origins)
			if err != nil {
				t.Fatal(err)
			}
			keys, err := sessionkey.New(strings.Repeat("k3y-", 12), nil)
			if err != nil {
				t.Fatal(err)
			}
			server, err := NewServer(
				bootconfig.Config{Environment: tc.environment, HTTP: bootconfig.HTTPConfig{CORSAllowedOrigins: origins}},
				cookieModeAuth{},
				v1.Repositories{
					Users: struct{ domain.UserStore }{}, Environments: struct{ domain.EnvironmentStore }{},
					Access: struct{ domain.AccessStore }{}, Sessions: struct{ domain.SessionStore }{},
					Audit: struct{ domain.AuditStore }{}, SessionKeys: keys,
				},
				lifecycleTestDatabase{},
			)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(server.limiter.Stop)

			request := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
			request.Host = tc.host
			request.Header.Set("Origin", tc.origin)
			recorder := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(recorder, request)

			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tc.status, recorder.Body)
			}
			if hsts := recorder.Header().Get("Strict-Transport-Security") != ""; hsts != (tc.environment == bootconfig.Production) {
				t.Errorf("HSTS sent = %v", hsts)
			}
			cookies := recorder.Result().Cookies()
			if tc.cookie == "" {
				if len(cookies) != 0 {
					t.Errorf("a refused request got cookies: %v", cookies)
				}
				return
			}
			if len(cookies) != 1 || cookies[0].Name != tc.cookie || cookies[0].Secure != tc.secure ||
				!cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
				t.Errorf("cookies = %v, want %s with Secure %v, HttpOnly and SameSite=Lax", cookies, tc.cookie, tc.secure)
			}
		})
	}
}
