package bootstrap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// acceptFrom redeems an onboarding token from a fixed client address.
func (s *sessionServer) acceptFrom(remote, token, username string) *httptest.ResponseRecorder {
	s.t.Helper()
	body, _ := json.Marshal(map[string]string{"token": token, "username": username, "password": "quiet-orchard-lantern-47"})
	request := httptest.NewRequest(http.MethodPost, "/api/auth/invitations/accept", bytes.NewReader(body))
	request.RemoteAddr = remote
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.client.handler.ServeHTTP(recorder, request)
	return recorder
}

// H3 (144.2): refused onboarding tokens count per client network. Past the
// limit that network waits; other networks, and sign-in from the same one, do
// not.
func TestRefusedOnboardingTokensAreThrottledPerNetwork(t *testing.T) {
	const limit = 6
	s := startSessionServerWith(t, newDBPath(t), func(cfg *bootconfig.Config) {
		cfg.LoginThrottle = domain.LoginThrottlePolicy{FreeFailures: 3, BaseDelay: time.Second, MaxDelay: time.Minute,
			IPMaxFailures: limit, AccountMaxFailures: 100, Window: 10 * time.Minute}
	})
	owner, _ := s.login("session-owner-secret-phrase")
	var link struct{ Token string }
	s.client.mustJSON(http.MethodPost, "/api/v1/members", owner, map[string]string{"username": "bob", "role": "reader"}, http.StatusCreated, &link)

	// Two addresses of one IPv6 /64 are one network.
	junk := []string{"[2001:db8::1]:5000", "[2001:db8::2]:5000"}
	for i := range limit {
		if got := s.acceptFrom(junk[i%2], fmt.Sprintf("no-such-token-%d", i), "bob"); got.Code != http.StatusNotFound {
			t.Fatalf("unknown token %d = %d %s, want 404", i, got.Code, got.Body)
		}
	}
	// The answer no longer depends on the token.
	for name, token := range map[string]string{"unknown": "no-such-token", "valid": link.Token} {
		refused := s.acceptFrom(junk[0], token, "bob")
		if refused.Code != http.StatusTooManyRequests || refused.Header().Get("Retry-After") == "" {
			t.Fatalf("%s token past the limit = %d, Retry-After %q", name, refused.Code, refused.Header().Get("Retry-After"))
		}
	}
	if got := s.loginFrom(junk[0], "admin", "session-owner-secret-phrase").Code; got != http.StatusOK {
		t.Errorf("sign-in from the waiting network = %d, want 200", got)
	}
	const other = "203.0.113.9:5000"
	if got := s.acceptFrom(other, link.Token, "bob"); got.Code != http.StatusCreated {
		t.Fatalf("valid activation token from another network = %d %s", got.Code, got.Body)
	}
	used, unknown := s.acceptFrom(other, link.Token, "bob"), s.acceptFrom(other, "no-such-token", "bob")
	if used.Code != http.StatusNotFound || used.Code != unknown.Code {
		t.Errorf("used token = %d, unknown token = %d, want 404 for both", used.Code, unknown.Code)
	}
}
