package managedresource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// The limits of config_policies.go, repeated so that a change of one is noticed.
const (
	policyTestsPerUser = 2
	policyTestsInTotal = 4
)

// slowPolicies runs a test until it is told to finish or its request ends.
type slowPolicies struct {
	configPolicyService
	started chan struct{}
	finish  chan struct{}
}

func (s *slowPolicies) TestConfigPolicy(ctx context.Context, _ domain.Principal, document []byte) (*service.ConfigPolicyTestResult, error) {
	switch string(document) {
	case "refused":
		return nil, domain.ErrInvalidInput
	case "panic":
		panic("test")
	}
	s.started <- struct{}{}
	select {
	case <-s.finish:
		return &service.ConfigPolicyTestResult{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type policyTestFixture struct {
	t        *testing.T
	handler  *Handler
	policies *slowPolicies
}

func newPolicyTestFixture(t *testing.T) *policyTestFixture {
	policies := &slowPolicies{started: make(chan struct{}, 100), finish: make(chan struct{})}
	return &policyTestFixture{t: t, handler: &Handler{policies: policies}, policies: policies}
}

func (f *policyTestFixture) request(ctx context.Context, user, apiToken int, document string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"document":"`+document+`"}`)).WithContext(ctx)
	request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	recorder := httptest.NewRecorder()
	c := echo.New().NewContext(request, recorder)
	middleware.SetPrincipal(c, domain.Principal{UserID: user, WorkspaceID: 1, APITokenID: apiToken, Role: domain.RoleReader})
	if err := f.handler.TestConfigPolicy(c); err != nil {
		f.t.Errorf("handler = %v", err)
	}
	return recorder
}

// start begins a test and returns once it runs, with a function that cancels
// its request and waits for the end.
func (f *policyTestFixture) start(user, apiToken int) (stop func()) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan *httptest.ResponseRecorder, 1)
	go func() { ended <- f.request(ctx, user, apiToken, "slow") }()
	f.t.Cleanup(cancel)
	select {
	case <-f.policies.started:
	case answer := <-ended:
		f.t.Fatalf("test of user %d = %d %s", user, answer.Code, answer.Body)
	case <-time.After(10 * time.Second):
		f.t.Fatal("the test neither started nor ended")
	}
	return func() {
		cancel()
		<-ended
	}
}

func (f *policyTestFixture) expectRefused(user, apiToken int, what string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	answer := f.request(ctx, user, apiToken, "slow")
	if answer.Code != http.StatusTooManyRequests || answer.Header().Get("Retry-After") == "" ||
		!strings.Contains(answer.Body.String(), "too_many_requests") {
		f.t.Fatalf("%s = %d %q %s, want 429 with Retry-After", what, answer.Code, answer.Header(), answer.Body)
	}
}

func TestConfigPolicyTestsAreLimitedPerUser(t *testing.T) {
	f := newPolicyTestFixture(t)
	var stop func()
	for i := range policyTestsPerUser {
		stop = f.start(1, i) // a session, then an API token of the same user
	}
	f.expectRefused(1, 0, "one test too many")
	f.expectRefused(1, 9, "one test too many with another token")
	f.start(2, 0)

	// A client that leaves makes room for exactly one.
	stop()
	f.start(1, 0)
	f.expectRefused(1, 0, "a second test after one ended")
}

func TestConfigPolicyTestsAreLimitedInTotal(t *testing.T) {
	f := newPolicyTestFixture(t)
	var stop func()
	for i := range policyTestsInTotal {
		stop = f.start(1+i/policyTestsPerUser, 0)
	}
	f.expectRefused(1000, 0, "a new user's test on a full server")
	stop()
	f.start(1000, 0)
}

// A test that ended, whatever the way, holds no place.
func TestAnEndedConfigPolicyTestHoldsNoPlace(t *testing.T) {
	f := newPolicyTestFixture(t)
	for range policyTestsInTotal + 1 {
		if answer := f.request(context.Background(), 1, 0, "refused"); answer.Code != http.StatusBadRequest {
			t.Fatalf("a refused document = %d %s", answer.Code, answer.Body)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic was swallowed")
				}
			}()
			f.request(context.Background(), 1, 0, "panic")
		}()
	}
	close(f.policies.finish)
	if answer := f.request(context.Background(), 1, 0, "slow"); answer.Code != http.StatusOK {
		t.Fatalf("a test after others ended = %d %s", answer.Code, answer.Body)
	}
}
