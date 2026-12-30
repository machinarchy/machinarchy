package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestSignUpDisabled(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", nil)
	recorder := httptest.NewRecorder()
	ctx := e.NewContext(req, recorder)

	handler := NewHandler(nil, false, false, time.Hour)
	if err := handler.SignUp(ctx); err != nil {
		t.Fatalf("SignUp() error = %v", err)
	}

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

type fakeAuth struct {
	domain.SecondFactorService
	signUp    func(domain.AuthSignUpRequest) (*domain.AuthTokenResponse, error)
	login     func(domain.AuthLoginRequest) (*domain.AuthTokenResponse, error)
	verify    func(string) (*domain.UserResponse, error)
	signedUps int
	loggedOut []string
}

func (f *fakeAuth) SignUp(_ context.Context, r domain.AuthSignUpRequest) (*domain.AuthTokenResponse, error) {
	f.signedUps++
	return f.signUp(r)
}
func (f *fakeAuth) Login(_ context.Context, r domain.AuthLoginRequest) (*domain.AuthTokenResponse, error) {
	return f.login(r)
}
func (f *fakeAuth) VerifySession(_ context.Context, u string) (*domain.UserResponse, error) {
	return f.verify(u)
}
func (f *fakeAuth) Logout(_ context.Context, token string) error {
	f.loggedOut = append(f.loggedOut, token)
	return nil
}
func (f *fakeAuth) ListSessions(context.Context, domain.Principal) ([]domain.Session, error) {
	return nil, nil
}
func (f *fakeAuth) RevokeSession(context.Context, domain.Principal, string) error { return nil }
func (f *fakeAuth) RevokeAllSessions(context.Context, domain.Principal) (int, error) {
	return 0, nil
}
func (f *fakeAuth) ChangePassword(context.Context, domain.Principal, string, string, bool) (domain.PasswordChange, error) {
	return domain.PasswordChange{}, nil
}

func serve(h *Handler, method, path, body string, username string) *httptest.ResponseRecorder {
	e := echo.New()
	RegisterRoutes(e.Group("/api"), h)
	e.GET("/api/v1/me", h.GetMe, func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if username != "" {
				middleware.SetPrincipal(c, domain.Principal{UserID: 1, WorkspaceID: 1, Username: username})
			}
			return next(c)
		}
	})
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)
	return recorder
}

func sessionCookie(t *testing.T, recorder *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == "auth_token" || cookie.Name == "__Host-auth_token" {
			return cookie
		}
	}
	return nil
}

func TestLoginSetsAHardenedSessionCookie(t *testing.T) {
	auth := &fakeAuth{login: func(r domain.AuthLoginRequest) (*domain.AuthTokenResponse, error) {
		if r.Password != "right-password" {
			return nil, domain.ErrInvalidCredentials
		}
		return &domain.AuthTokenResponse{Token: "session-token", User: domain.UserResponse{ID: 1, Username: r.Username}}, nil
	}}
	for _, secure := range []bool{true, false} {
		recorder := serve(NewHandler(auth, secure, false, time.Hour), http.MethodPost, "/api/auth/login", `{"username":"alice","password":"right-password"}`, "")
		cookie := sessionCookie(t, recorder)
		switch {
		case recorder.Code != http.StatusOK || cookie == nil:
			t.Fatalf("secure=%v: login = %d, cookie %v", secure, recorder.Code, cookie)
		case cookie.Value != "session-token" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/":
			t.Fatalf("secure=%v: cookie = %+v", secure, cookie)
		case cookie.Name != map[bool]string{true: "__Host-auth_token", false: "auth_token"}[secure] || cookie.Domain != "":
			t.Fatalf("secure=%v: cookie name %q, domain %q", secure, cookie.Name, cookie.Domain)
		case cookie.Secure != secure:
			t.Fatalf("cookie Secure = %v, want %v (it follows production mode)", cookie.Secure, secure)
		}
	}

	handler := NewHandler(auth, true, false, time.Hour)
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"wrong password": {`{"username":"alice","password":"wrong"}`, http.StatusUnauthorized},
		"no password":    {`{"username":"alice"}`, http.StatusBadRequest},
		"no identity":    {`{"password":"right-password"}`, http.StatusBadRequest},
		"not JSON":       {`{`, http.StatusBadRequest},
	} {
		recorder := serve(handler, http.MethodPost, "/api/auth/login", tc.body, "")
		if recorder.Code != tc.want || sessionCookie(t, recorder) != nil {
			t.Errorf("%s: %d (cookie %v), want %d and no cookie", name, recorder.Code, sessionCookie(t, recorder), tc.want)
		}
	}
	failing := &fakeAuth{login: func(domain.AuthLoginRequest) (*domain.AuthTokenResponse, error) { return nil, errors.New("db down") }}
	if recorder := serve(NewHandler(failing, true, false, time.Hour), http.MethodPost, "/api/auth/login", `{"username":"a","password":"p"}`, ""); recorder.Code != http.StatusInternalServerError ||
		strings.Contains(recorder.Body.String(), "db down") {
		t.Fatalf("store failure = %d %s (it must not leak the cause)", recorder.Code, recorder.Body)
	}
}

func TestSessionCookieLivesAsLongAsTheSession(t *testing.T) {
	auth := &fakeAuth{login: func(domain.AuthLoginRequest) (*domain.AuthTokenResponse, error) {
		return &domain.AuthTokenResponse{Token: "session-token"}, nil
	}}
	for _, ttl := range []time.Duration{5 * time.Minute, 168 * time.Hour} {
		before := time.Now()
		recorder := serve(NewHandler(auth, true, false, ttl), http.MethodPost, "/api/auth/login", `{"username":"a","password":"p"}`, "")
		cookie := sessionCookie(t, recorder)
		if cookie == nil || cookie.MaxAge != int(ttl.Seconds()) {
			t.Fatalf("ttl %v: cookie = %+v", ttl, cookie)
		}
		// Expires has whole-second precision.
		if cookie.Expires.Before(before.Add(ttl-time.Second)) || cookie.Expires.After(time.Now().Add(ttl)) {
			t.Fatalf("ttl %v: expires %v", ttl, cookie.Expires)
		}
	}
}

func TestSignUpFollowsTheLiveSetting(t *testing.T) {
	auth := &fakeAuth{signUp: func(r domain.AuthSignUpRequest) (*domain.AuthTokenResponse, error) {
		if r.Username == "taken" {
			return nil, domain.ErrUserAlreadyExists
		}
		return &domain.AuthTokenResponse{Token: "new-session"}, nil
	}}
	enabled := false
	handler := NewHandler(auth, true, true, time.Hour)               // static setting on...
	handler.SetSignupEnabledProvider(func() bool { return enabled }) // ...but runtime configuration decides
	body := `{"username":"bob","password":"long-enough-password"}`
	if recorder := serve(handler, http.MethodPost, "/api/auth/signup", body, ""); recorder.Code != http.StatusForbidden || auth.signedUps != 0 {
		t.Fatalf("signup while disabled at runtime = %d (%d calls)", recorder.Code, auth.signedUps)
	}
	enabled = true
	recorder := serve(handler, http.MethodPost, "/api/auth/signup", body, "")
	if cookie := sessionCookie(t, recorder); recorder.Code != http.StatusCreated || cookie == nil || !cookie.Secure || !cookie.HttpOnly {
		t.Fatalf("signup = %d, cookie %+v", recorder.Code, cookie)
	}
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"taken":          {`{"username":"taken","password":"long-enough-password"}`, http.StatusConflict},
		"short password": {`{"username":"bob","password":"short"}`, http.StatusBadRequest},
		"long password":  {`{"username":"bob","password":"` + strings.Repeat("p", 73) + `"}`, http.StatusBadRequest},
		"no username":    {`{"password":"long-enough-password"}`, http.StatusBadRequest},
	} {
		if recorder := serve(handler, http.MethodPost, "/api/auth/signup", tc.body, ""); recorder.Code != tc.want {
			t.Errorf("%s: %d, want %d", name, recorder.Code, tc.want)
		}
	}
}

func TestLogoutClearsTheCookie(t *testing.T) {
	recorder := serve(NewHandler(&fakeAuth{}, true, false, time.Hour), http.MethodPost, "/api/auth/logout", "", "")
	cookie := sessionCookie(t, recorder)
	if recorder.Code != http.StatusOK || cookie == nil || cookie.Value != "" || cookie.MaxAge >= 0 || !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("logout = %d, cookie %+v", recorder.Code, cookie)
	}
}

func TestGetMe(t *testing.T) {
	auth := &fakeAuth{verify: func(username string) (*domain.UserResponse, error) {
		switch username {
		case "alice":
			return &domain.UserResponse{ID: 1, Username: "alice"}, nil
		case "gone":
			return nil, domain.ErrUserNotFound
		}
		return nil, errors.New("db down")
	}}
	handler := NewHandler(auth, true, false, time.Hour)
	if recorder := serve(handler, http.MethodGet, "/api/v1/me", "", "alice"); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"alice"`) {
		t.Fatalf("me = %d %s", recorder.Code, recorder.Body)
	}
	for name, tc := range map[string]struct {
		username string
		want     int
	}{
		"no session":      {"", http.StatusUnauthorized},
		"deleted account": {"gone", http.StatusUnauthorized},
		"store failure":   {"broken", http.StatusInternalServerError},
	} {
		if recorder := serve(handler, http.MethodGet, "/api/v1/me", "", tc.username); recorder.Code != tc.want {
			t.Errorf("%s: %d, want %d", name, recorder.Code, tc.want)
		}
	}
}

// S-08: logout hands the session token to the service, which revokes the
// session on the server; an API token is never treated as a session.
func TestLogoutRevokesTheSessionOfTheTokenSent(t *testing.T) {
	auth := &fakeAuth{}
	h := NewHandler(auth, false, false, time.Hour)
	e := echo.New()
	RegisterRoutes(e.Group("/api"), h)
	for _, tc := range []struct {
		name, bearer, cookie, want string
	}{
		{"bearer", "session.jwt.value", "", "session.jwt.value"},
		{"cookie", "", "cookie.jwt.value", "cookie.jwt.value"},
		{"bearer wins", "bearer.jwt", "cookie.jwt", "bearer.jwt"},
		{"API token ignored", "mch_pat_secret", "", ""},
		{"nothing", "", "", ""},
	} {
		auth.loggedOut = nil
		request := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		if tc.bearer != "" {
			request.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		if tc.cookie != "" {
			request.AddCookie(&http.Cookie{Name: "auth_token", Value: tc.cookie})
		}
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK || len(auth.loggedOut) != 1 || auth.loggedOut[0] != tc.want {
			t.Errorf("%s: status %d, service got %q, want %q", tc.name, recorder.Code, auth.loggedOut, tc.want)
		}
	}
}

type fakeTokens struct{ tokens []domain.APIToken }

func (f fakeTokens) GetAPIToken(_ context.Context, id, _ int, _ domain.WorkspaceID) (*domain.APIToken, error) {
	for _, token := range f.tokens {
		if token.ID == id {
			return &token, nil
		}
	}
	return nil, domain.ErrAPITokenNotFound
}

func serveMe(h *Handler, principal *domain.Principal) *httptest.ResponseRecorder {
	e := echo.New()
	e.GET("/api/v1/me", h.GetMe, func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if principal != nil {
				middleware.SetPrincipal(c, *principal)
			}
			return next(c)
		}
	})
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	return recorder
}

// C-03: /me tells a session from a token, gives the role, and for a token its
// name and expiry; the token's secret and hash are never in the answer.
func TestGetMeReportsRoleAndTokenDetails(t *testing.T) {
	expires := time.Date(2031, 5, 6, 7, 8, 0, 0, time.UTC)
	auth := &fakeAuth{verify: func(string) (*domain.UserResponse, error) { return &domain.UserResponse{ID: 1, Username: "alice"}, nil }}
	handler := NewHandler(auth, true, false, time.Hour)
	handler.SetTokenLookup(fakeTokens{tokens: []domain.APIToken{
		{ID: 3, Name: "other", Role: domain.RoleReader},
		{ID: 7, Name: "ci-deploy", Role: domain.RoleOperator, TokenHash: "deadbeef-hash", ExpiresAt: &expires},
	}})

	session := serveMe(handler, &domain.Principal{UserID: 1, WorkspaceID: 1, Username: "alice", Role: domain.RoleOwner, SessionID: "s1"})
	if session.Code != http.StatusOK || !strings.Contains(session.Body.String(), `"role":"owner"`) || !strings.Contains(session.Body.String(), `"authMethod":"session"`) ||
		strings.Contains(session.Body.String(), "tokenName") || strings.Contains(session.Body.String(), "expiresAt") {
		t.Fatalf("session me = %d %s", session.Code, session.Body)
	}
	token := serveMe(handler, &domain.Principal{UserID: 1, WorkspaceID: 1, Username: "alice", Role: domain.RoleOperator, APITokenID: 7})
	for _, want := range []string{`"role":"operator"`, `"authMethod":"api_token"`, `"tokenId":7`, `"tokenName":"ci-deploy"`, `"expiresAt":"2031-05-06T07:08:00Z"`} {
		if !strings.Contains(token.Body.String(), want) {
			t.Fatalf("token me lacks %s: %s", want, token.Body)
		}
	}
	if strings.Contains(token.Body.String(), "deadbeef") || strings.Contains(token.Body.String(), "other") {
		t.Fatalf("token me leaks: %s", token.Body)
	}
	// Without a lookup the token is still identified, without name or expiry.
	bare := serveMe(NewHandler(auth, true, false, time.Hour), &domain.Principal{UserID: 1, WorkspaceID: 1, Username: "alice", Role: domain.RoleOperator, APITokenID: 7})
	if !strings.Contains(bare.Body.String(), `"authMethod":"api_token"`) || strings.Contains(bare.Body.String(), "tokenName") {
		t.Fatalf("bare token me = %s", bare.Body)
	}
}

// The scheme of the Authorization header is case-insensitive, as it is for
// authentication: a session that signs in this way must also end this way.
func TestLogoutReadsTheBearerSchemeInAnyCase(t *testing.T) {
	auth := &fakeAuth{}
	e := echo.New()
	RegisterRoutes(e.Group("/api"), NewHandler(auth, false, false, time.Hour))
	for _, scheme := range []string{"bearer", "BEARER", "Bearer"} {
		auth.loggedOut = nil
		request := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		request.Header.Set("Authorization", scheme+" session.jwt.value")
		e.ServeHTTP(httptest.NewRecorder(), request)
		if len(auth.loggedOut) != 1 || auth.loggedOut[0] != "session.jwt.value" {
			t.Errorf("%s: service got %q", scheme, auth.loggedOut)
		}
	}
}

func (*fakeAuth) TellPrepareConfirmed(context.Context, domain.Principal, string, []string) {}
