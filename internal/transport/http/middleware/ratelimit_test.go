package middleware

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func limitedServer(t *testing.T, cfg Config) *echo.Echo {
	t.Helper()
	limiter, err := NewRateLimiter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limiter.Stop)
	e := echo.New()
	e.IPExtractor = echo.ExtractIPDirect()
	e.GET("/", func(c echo.Context) error { return c.NoContent(http.StatusOK) }, limiter.Middleware())
	return e
}

func hit(e *echo.Echo, remote string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = remote
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)
	return recorder
}

// S-10: a token bucket per client network. Past the burst a request gets 429
// with the wait for the next token, refused requests cost nothing, and there
// is no escalating ban.
func TestRateLimiterIsATokenBucketPerClientNetwork(t *testing.T) {
	e := limitedServer(t, Config{RequestsPerSec: 0.5, Burst: 3}) // one token every 2 s
	for i := range 3 {
		if got := hit(e, "192.0.2.1:1000").Code; got != http.StatusOK {
			t.Fatalf("request %d within the burst = %d", i+1, got)
		}
	}
	for range 5 { // hammering does not extend the wait
		refused := hit(e, "192.0.2.1:1000")
		if refused.Code != http.StatusTooManyRequests || refused.Header().Get("Retry-After") != "2" {
			t.Fatalf("past the burst = %d, Retry-After %q, want 429 and 2", refused.Code, refused.Header().Get("Retry-After"))
		}
	}
	if got := hit(e, "192.0.2.2:1000").Code; got != http.StatusOK {
		t.Fatalf("another client = %d", got)
	}

	// IPv6 clients share their /64: rotating the interface ID does not
	// buy new buckets.
	for i, remote := range []string{"[2001:db8:1:2::1]:1", "[2001:db8:1:2::2]:1", "[2001:db8:1:2:aaaa::3]:1"} {
		if got := hit(e, remote).Code; got != http.StatusOK {
			t.Fatalf("IPv6 request %d = %d", i+1, got)
		}
	}
	if got := hit(e, "[2001:db8:1:2:ffff::9]:1").Code; got != http.StatusTooManyRequests {
		t.Fatalf("a 4th address in the same /64 = %d, want 429", got)
	}
	if got := hit(e, "[2001:db8:1:3::1]:1").Code; got != http.StatusOK {
		t.Fatalf("another /64 = %d", got)
	}
}

func TestRateLimiterConfigValidation(t *testing.T) {
	for _, cfg := range []Config{{RequestsPerSec: 0, Burst: 1}, {RequestsPerSec: 1, Burst: 0}} {
		if _, err := NewRateLimiter(cfg); err == nil {
			t.Errorf("%+v accepted", cfg)
		}
	}
}

// signedInServer limits requests and signs in the bearers of tokens. It
// counts the credentials that were checked.
func signedInServer(t *testing.T, cfg Config, tokens map[string]domain.Principal) (*echo.Echo, *int) {
	t.Helper()
	limiter, err := NewRateLimiter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limiter.Stop)
	checked := 0
	e := echo.New()
	e.IPExtractor = echo.ExtractIPDirect()
	e.GET("/", func(c echo.Context) error {
		checked++
		principal, ok := tokens[BearerToken(c)]
		if !ok {
			return unauthorized(c)
		}
		SetPrincipal(c, principal)
		return c.NoContent(http.StatusOK)
	}, limiter.Middleware())
	return e, &checked
}

func hitAs(e *echo.Echo, remote, token string) int {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = remote
	if token != "" {
		request.Header.Set(echo.HeaderAuthorization, "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)
	return recorder.Code
}

const office = "192.0.2.1:1000"

func TestSignedInRequestsAreLimitedPerUserOrToken(t *testing.T) {
	tokens := map[string]domain.Principal{
		"alice-laptop": {UserID: 1, WorkspaceID: 1, SessionID: "s1"}, "alice-phone": {UserID: 1, WorkspaceID: 1, SessionID: "s2"},
		"bob": {UserID: 2, WorkspaceID: 1, SessionID: "s3"}, "alice-ci": {UserID: 1, WorkspaceID: 1, APITokenID: 7},
	}
	e, _ := signedInServer(t, Config{RequestsPerSec: 0.001, Burst: 4}, tokens)
	for token := range tokens { // the first request of each still counts for the network, which is then used up
		if got := hitAs(e, office, token); got != http.StatusOK {
			t.Fatalf("first request of %s = %d", token, got)
		}
	}
	if got := hitAs(e, office, ""); got != http.StatusTooManyRequests {
		t.Fatalf("request without a credential = %d, want 429: the network is used up", got)
	}
	for i := range 4 { // both sessions of a user share its limit
		if got := hitAs(e, office, []string{"alice-laptop", "alice-phone"}[i%2]); got != http.StatusOK {
			t.Fatalf("request %d of alice = %d", i+1, got)
		}
	}
	if got := hitAs(e, "198.51.100.9:1000", "alice-laptop"); got != http.StatusTooManyRequests {
		t.Fatalf("alice past her limit, from another network = %d, want 429", got)
	}
	for _, token := range []string{"bob", "alice-ci"} {
		if got := hitAs(e, office, token); got != http.StatusOK {
			t.Fatalf("%s after alice used up her limit = %d", token, got)
		}
	}
}

// A guess costs the network a request, and past the limit it is not even
// checked, so the database is not asked either.
func TestWrongCredentialsCountForTheNetwork(t *testing.T) {
	e, checked := signedInServer(t, Config{RequestsPerSec: 0.001, Burst: 3}, nil)
	for i := range 3 {
		if got := hitAs(e, office, fmt.Sprintf("guess-%d", i)); got != http.StatusUnauthorized {
			t.Fatalf("guess %d = %d", i, got)
		}
	}
	for i := range 5 {
		if got := hitAs(e, office, fmt.Sprintf("more-%d", i)); got != http.StatusTooManyRequests {
			t.Fatalf("guess past the limit = %d, want 429", got)
		}
	}
	if *checked != 3 {
		t.Fatalf("%d credentials were checked, want 3", *checked)
	}
}

// A credential that worked before and no longer does falls back to the network.
func TestARevokedCredentialCountsForTheNetworkAgain(t *testing.T) {
	tokens := map[string]domain.Principal{"alice": {UserID: 1, WorkspaceID: 1, SessionID: "s1"}}
	e, checked := signedInServer(t, Config{RequestsPerSec: 0.001, Burst: 2}, tokens)
	if got := hitAs(e, office, "alice"); got != http.StatusOK {
		t.Fatalf("alice = %d", got)
	}
	delete(tokens, "alice")
	if got := hitAs(e, office, "alice"); got != http.StatusUnauthorized { // takes the last request of the network
		t.Fatalf("revoked = %d", got)
	}
	before := *checked
	if got := hitAs(e, office, "alice"); got != http.StatusTooManyRequests || *checked != before {
		t.Fatalf("revoked again = %d, checked %d times more; want 429 without a check", got, *checked-before)
	}
}

func TestRememberedCredentialsAreBounded(t *testing.T) {
	var known credentials
	now := time.Now()
	for i := range maxTrackedClients + 10 {
		known.remember(sha256.Sum256([]byte(strconv.Itoa(i))), "user:1:1", now.Add(time.Duration(i)))
	}
	if len(known.byHash) != maxTrackedClients {
		t.Fatalf("%d credentials remembered, want at most %d", len(known.byHash), maxTrackedClients)
	}
	if _, ok := known.keyOf(sha256.Sum256([]byte("0")), now); ok {
		t.Fatal("the credential used longest ago was kept")
	}
	known.prune(now.Add(2 * idleClientTTL))
	if len(known.byHash) != 0 {
		t.Fatalf("%d idle credentials kept", len(known.byHash))
	}
}
