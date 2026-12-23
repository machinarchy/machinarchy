package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// F7: logout needs no sign-in, so it must itself refuse a page of another
// origin: such a request neither revokes the session nor clears the cookie.
func TestLogoutIsRefusedFromAnotherOrigin(t *testing.T) {
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	token, _ := s.login("session-owner-secret-phrase")
	logout := func(cookie, authorization string, headers ...string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "http://api.example.com/api/auth/logout", nil)
		if cookie != "" {
			request.AddCookie(&http.Cookie{Name: "auth_token", Value: cookie})
		}
		if authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			request.Header.Set(headers[i], headers[i+1])
		}
		recorder := httptest.NewRecorder()
		s.client.handler.ServeHTTP(recorder, request)
		return recorder
	}

	for name, refused := range map[string]*httptest.ResponseRecorder{
		// SameSite=Lax keeps the cookie back, but the answer could clear it.
		"cross-site form":   logout("", "", "Origin", "https://evil.test", "Sec-Fetch-Site", "cross-site"),
		"sibling subdomain": logout(token, "", "Origin", "http://evil.example.com", "Sec-Fetch-Site", "same-site"),
		"opaque origin":     logout(token, "", "Origin", "null"),
		"cookie, no origin": logout(token, ""),
		"no bearer value":   logout(token, "Bearer ", "Origin", "https://evil.test"),
	} {
		if refused.Code != http.StatusForbidden || refused.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: %d, Set-Cookie %q", name, refused.Code, refused.Header().Get("Set-Cookie"))
		}
	}
	if got := s.me(token); got != http.StatusOK {
		t.Fatalf("a refused logout ended the session: %d", got)
	}

	own := logout(token, "", "Origin", "http://api.example.com")
	if own.Code != http.StatusOK || own.Header().Get("Set-Cookie") == "" {
		t.Fatalf("the web UI's logout = %d, Set-Cookie %q", own.Code, own.Header().Get("Set-Cookie"))
	}
	if got := s.me(token); got != http.StatusUnauthorized {
		t.Fatalf("after logout = %d, want 401", got)
	}

	// The CLI: a bearer token and no origin, in any case of the scheme.
	token, _ = s.login("session-owner-secret-phrase")
	if got := logout("", "bearer "+token).Code; got != http.StatusOK {
		t.Fatalf("bearer logout = %d", got)
	}
	if got := s.me(token); got != http.StatusUnauthorized {
		t.Fatalf("after bearer logout = %d, want 401", got)
	}
}
