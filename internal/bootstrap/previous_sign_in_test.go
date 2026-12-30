package bootstrap

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// 135.3: a sign-in says when and from where the one before it was, and how many
// tries failed since then. Whoever is not signed in is told nothing.
func TestPreviousSignInEndToEnd(t *testing.T) {
	const password = "session-owner-secret-phrase"
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	previous := func(body []byte) *domain.PreviousSignIn {
		t.Helper()
		var answer struct {
			PreviousSignIn *domain.PreviousSignIn `json:"previousSignIn"`
		}
		if err := json.Unmarshal(body, &answer); err != nil {
			t.Fatal(err)
		}
		return answer.PreviousSignIn
	}

	first := s.loginFrom("203.0.113.7:5000", "admin", password)
	if first.Code != http.StatusOK || strings.Contains(first.Body.String(), "previousSignIn") {
		t.Fatalf("the first sign-in = %d %s, want nothing about an earlier one", first.Code, first.Body)
	}
	unknown := s.loginFrom("198.51.100.4:5000", "nobody", "wrong-password-123")
	for range 2 {
		refused := s.loginFrom("198.51.100.4:5000", "admin", "wrong-password-123")
		if refused.Code != http.StatusUnauthorized || !bytes.Equal(withoutRequestID(t, refused.Body.Bytes()), withoutRequestID(t, unknown.Body.Bytes())) {
			t.Fatalf("a refused sign-in differs from one of an unknown account: %d %s", refused.Code, refused.Body)
		}
	}
	// A wrong password typed while signed in is no try to sign in.
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if status, _ := s.client.call(http.MethodPost, "/api/v1/me/password", session.Token,
		map[string]string{"currentPassword": "wrong-password-123", "newPassword": "a-brand-new-password"}); status != http.StatusForbidden {
		t.Fatalf("a wrong current password = %d", status)
	}

	second := s.loginFrom("203.0.113.8:5000", "admin", password)
	got := previous(second.Body.Bytes())
	if second.Code != http.StatusOK || got == nil || got.ClientIP != "203.0.113.7" || got.FailedTries != 2 || got.At.IsZero() || got.Client == "" {
		t.Fatalf("the second sign-in = %d %+v", second.Code, got)
	}
	if got := previous(s.loginFrom("203.0.113.9:5000", "admin", password).Body.Bytes()); got == nil || got.ClientIP != "203.0.113.8" || got.FailedTries != 0 {
		t.Fatalf("the third sign-in = %+v", got)
	}
	// Another account hears about itself only.
	status, body := s.client.call(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "reader", "password": "quiet-orchard-lantern-47"})
	if status != http.StatusCreated || previous(body) != nil {
		t.Fatalf("a new account = %d %s", status, body)
	}
}

func withoutRequestID(t *testing.T, body []byte) []byte {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "requestId")
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The right password alone tells nothing where a code is needed, and a wrong
// code is a failed try.
func TestPreviousSignInWaitsForTheCode(t *testing.T) {
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	token, _ := s.login(ownerPassword)
	_, recovery := setUpFactor(t, s.client, token, ownerPassword)
	login := func(code string) (int, string) {
		t.Helper()
		status, body := s.client.call(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": ownerPassword, "code": code})
		return status, string(body)
	}
	for _, code := range []string{"", "ABCDE-FGHJK-MNPQR"} {
		if status, body := login(code); status != http.StatusUnauthorized || strings.Contains(body, "previousSignIn") || strings.Contains(body, "failedTries") {
			t.Fatalf("a sign-in with the code %q = %d %s", code, status, body)
		}
	}
	if status, body := login(recovery[0]); status != http.StatusOK || !strings.Contains(body, `"failedTries":1`) {
		t.Fatalf("the sign-in = %d %s, want one failed try: asking for the code is none", status, body)
	}
}
