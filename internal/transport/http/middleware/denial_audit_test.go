package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

type denialRecorder struct {
	mu   sync.Mutex
	got  []domain.DeniedAttempt
	fail error
}

func (r *denialRecorder) RecordAuthzDenial(_ context.Context, a domain.DeniedAttempt) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, a)
	return r.fail
}

func denialServer(t *testing.T, store domain.AuthzDenialStore, principal *domain.Principal) (*echo.Echo, *middleware.DenialAuditor, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	auditor := middleware.NewDenialAuditor(store, reg, nil)
	e := echo.New()
	g := e.Group("", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if principal != nil {
				middleware.SetPrincipal(c, *principal)
			}
			return next(c)
		}
	}, auditor.Middleware())
	ok := func(c echo.Context) error { return c.NoContent(http.StatusOK) }
	g.GET("/inv", ok, middleware.RequirePermission(domain.PermissionInventoryWrite))
	g.GET("/own", ok, middleware.RequireOwner())
	g.GET("/human", ok, middleware.RequireHuman())
	g.GET("/open", ok)
	return e, auditor, reg
}

func call(e *echo.Echo, path string) int {
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

func TestDenialAuditorRecordsAndDedupes(t *testing.T) {
	store := &denialRecorder{}
	reader := &domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleReader, Username: "r", APITokenID: 9}
	e, _, reg := denialServer(t, store, reader)

	for i := 0; i < 5; i++ {
		if code := call(e, "/inv?secret=x"); code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", code)
		}
	}
	if len(store.got) != 1 {
		t.Fatalf("events = %d, want 1 (deduped)", len(store.got))
	}
	a := store.got[0]
	if a.Target != string(domain.PermissionInventoryWrite) || a.Route != "/inv" || a.Method != "GET" || a.Via != "api_token" || a.Role != domain.RoleReader || a.WorkspaceID != 1 {
		t.Errorf("attempt = %+v (route must be the pattern, without the query)", a)
	}
	// Other rules are separate keys.
	call(e, "/own")
	call(e, "/human")
	if len(store.got) != 3 || store.got[1].Target != middleware.DeniedOwnerOnly || store.got[2].Target != middleware.DeniedHumanSession {
		t.Errorf("events = %+v", store.got)
	}
	if n := counterValue(t, reg, string(domain.PermissionInventoryWrite)); n != 5 {
		t.Errorf("metric = %v, want 5 (every denial counts)", n)
	}
}

func counterValue(t *testing.T, reg *prometheus.Registry, target string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() == "machinarchy_authz_denied_total" {
			for _, m := range f.GetMetric() {
				if m.GetLabel()[0].GetValue() == target {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	t.Fatalf("no metric for %s", target)
	return 0
}

func TestDenialAuditorWindowAndSuppressedCount(t *testing.T) {
	store := &denialRecorder{}
	reader := &domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleReader}
	e, auditor, _ := denialServer(t, store, reader)
	now := time.Unix(1000, 0)
	middleware.SetDenialClock(auditor, func() time.Time { return now })

	call(e, "/inv")
	call(e, "/inv")
	call(e, "/inv")
	now = now.Add(middleware.DefaultDenialWindow + time.Second)
	call(e, "/inv")
	if len(store.got) != 2 || store.got[0].Suppressed != 0 || store.got[1].Suppressed != 2 {
		t.Fatalf("events = %+v, want a second event carrying suppressed=2", store.got)
	}
	// A different actor is not suppressed by the first.
	other := &domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleReader}
	e2, _, _ := denialServer(t, store, other)
	call(e2, "/inv")
	if len(store.got) != 3 {
		t.Errorf("events = %d, want 3", len(store.got))
	}
}

func TestDenialAuditorNeverChangesTheResponse(t *testing.T) {
	failing := &denialRecorder{fail: errors.New("db down")}
	reader := &domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleReader}
	e, _, _ := denialServer(t, failing, reader)
	if code := call(e, "/inv"); code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 even when the audit write fails", code)
	}
}

func TestDenialAuditorIgnoresAllowedUnauthenticatedAndNoStore(t *testing.T) {
	store := &denialRecorder{}
	owner := &domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	e, _, _ := denialServer(t, store, owner)
	if call(e, "/inv") != http.StatusOK || call(e, "/open") != http.StatusOK {
		t.Fatal("owner was refused")
	}
	anon, _, _ := denialServer(t, store, nil)
	if call(anon, "/inv") != http.StatusUnauthorized {
		t.Fatal("anonymous request was not 401")
	}
	reader := &domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleReader}
	noStore, _, _ := denialServer(t, nil, reader)
	if call(noStore, "/inv") != http.StatusForbidden {
		t.Fatal("nil store changed the response")
	}
	if len(store.got) != 0 {
		t.Errorf("events = %+v, want none", store.got)
	}
}
