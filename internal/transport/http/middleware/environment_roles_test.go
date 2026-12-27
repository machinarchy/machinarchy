package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

type environmentRoleStub struct {
	roles map[int]domain.Role
	err   error
	calls int
}

func (s *environmentRoleStub) SetMemberEnvironmentRole(context.Context, domain.WorkspaceID, int, int, domain.Role) error {
	return nil
}
func (s *environmentRoleStub) ClearMemberEnvironmentRole(context.Context, domain.WorkspaceID, int, int) error {
	return nil
}
func (s *environmentRoleStub) MemberEnvironmentRoles(context.Context, domain.WorkspaceID, int) (map[int]domain.Role, error) {
	s.calls++
	return s.roles, s.err
}

// run sends one request through the middleware as principal and returns what
// the handler saw.
func runEnvironmentRoles(t *testing.T, store domain.MemberEnvironmentRoleStore, principal domain.Principal) (int, domain.Principal) {
	t.Helper()
	e := echo.New()
	var seen domain.Principal
	handler := func(c echo.Context) error {
		seen, _ = middleware.Principal(c)
		return c.NoContent(http.StatusNoContent)
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	recorder := httptest.NewRecorder()
	c := e.NewContext(request, recorder)
	middleware.SetPrincipal(c, principal)
	if err := middleware.EnvironmentRoles(store)(handler)(c); err != nil {
		t.Fatal(err)
	}
	return recorder.Code, seen
}

func TestEnvironmentRolesMiddleware(t *testing.T) {
	member := domain.Principal{UserID: 4, WorkspaceID: 1, Role: domain.RoleReader}
	store := &environmentRoleStub{roles: map[int]domain.Role{2: domain.RoleOperator}}

	if code, seen := runEnvironmentRoles(t, store, member); code != http.StatusNoContent || seen.EnvironmentRoles[2] != domain.RoleOperator {
		t.Fatalf("member = %d %+v, want the environment roles", code, seen.EnvironmentRoles)
	}
	// An owner holds every role and an API token carries none: neither costs a query.
	store.calls = 0
	owner, token := member, member
	owner.Role, token.APITokenID = domain.RoleOwner, 3
	for name, p := range map[string]domain.Principal{"owner": owner, "token": token} {
		if _, seen := runEnvironmentRoles(t, store, p); len(seen.EnvironmentRoles) != 0 {
			t.Errorf("%s got environment roles %v", name, seen.EnvironmentRoles)
		}
	}
	if store.calls != 0 {
		t.Errorf("owner and token caused %d lookups", store.calls)
	}
	// A failed lookup refuses the request: it never falls back to fewer roles.
	failing := &environmentRoleStub{err: errors.New("down")}
	if code, _ := runEnvironmentRoles(t, failing, member); code != http.StatusInternalServerError {
		t.Errorf("failed lookup = %d, want 500", code)
	}
}

func TestScopedTokenRoutes(t *testing.T) {
	scoped := domain.Principal{UserID: 4, WorkspaceID: 1, Role: domain.RoleOperator, APITokenID: 3, TokenEnvironments: map[int]domain.Role{1: domain.RoleOperator}}
	open := domain.Principal{UserID: 4, WorkspaceID: 1, Role: domain.RoleOperator, APITokenID: 3}
	session := domain.Principal{UserID: 4, WorkspaceID: 1, Role: domain.RoleOwner}
	importer, scopedImporter, unknown := open, scoped, open
	importer.TokenOnly, scopedImporter.TokenOnly, unknown.TokenOnly = "import", "import", "something newer"
	cases := []struct {
		principal     domain.Principal
		method, route string
		want          int
	}{
		{scoped, http.MethodGet, "/api/v1/managed/hosts", http.StatusNoContent},
		{scoped, http.MethodGet, "/api/v1/managed/hosts/:id", http.StatusNoContent},
		{scoped, http.MethodGet, "/api/v1/environments", http.StatusNoContent},
		{scoped, http.MethodPost, "/api/v1/managed/operations", http.StatusNoContent},
		{scoped, http.MethodPost, "/api/v1/managed/operations/preview", http.StatusNoContent},
		{scoped, http.MethodGet, "/api/v1/managed/operations", http.StatusNoContent},
		{scoped, http.MethodGet, "/api/v1/managed/operations/:id", http.StatusNoContent},
		{scoped, http.MethodGet, "/api/v1/managed/operations/:id/targets/:hostId/output", http.StatusNoContent},
		// Everything that does not filter by environment yet stays closed.
		{scoped, http.MethodGet, "/api/v1/managed/operations/:id/export", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/managed/operations/:id/events", http.StatusForbidden},
		{scoped, http.MethodPost, "/api/v1/managed/operations/:id/cancel", http.StatusForbidden},
		{scoped, http.MethodPost, "/api/v1/managed/operations/:id/approve", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/managed/config-assignments", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/managed/hosts/events", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/managed/hosts/:id/drift", http.StatusForbidden},
		{scoped, http.MethodPost, "/api/v1/managed/hosts", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/managed/groups", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/audit", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/unknown-route", http.StatusForbidden},
		// What a token may do that can only import. With environments it needs both.
		{scoped, http.MethodPost, "/api/v1/managed/imports", http.StatusNoContent},
		{scoped, http.MethodPost, "/api/v1/managed/imports/:id/rollback", http.StatusForbidden},
		{scoped, http.MethodGet, "/api/v1/managed/export", http.StatusForbidden},
		{importer, http.MethodPost, "/api/v1/managed/imports", http.StatusNoContent},
		{importer, http.MethodGet, "/api/v1/managed/imports/:id/numbers/:number", http.StatusNoContent},
		{importer, http.MethodDelete, "/api/v1/managed/imports", http.StatusForbidden},
		{importer, http.MethodPost, "/api/v1/managed/imports/:id/rollback", http.StatusForbidden},
		{importer, http.MethodGet, "/api/v1/managed/hosts", http.StatusForbidden},
		{importer, http.MethodPost, "/api/v1/managed/operations", http.StatusForbidden},
		{importer, http.MethodGet, "/api/v1/unknown-route", http.StatusForbidden},
		{scopedImporter, http.MethodPost, "/api/v1/managed/imports", http.StatusNoContent},
		{scopedImporter, http.MethodGet, "/api/v1/managed/hosts", http.StatusForbidden},
		{unknown, http.MethodGet, "/api/v1/managed/hosts", http.StatusForbidden},
		{unknown, http.MethodPost, "/api/v1/managed/imports", http.StatusForbidden},
		// A token without an allow-list, and a person, are not limited.
		{open, http.MethodGet, "/api/v1/managed/groups", http.StatusNoContent},
		{session, http.MethodGet, "/api/v1/managed/groups", http.StatusNoContent},
	}
	for _, tc := range cases {
		e := echo.New()
		handler := func(c echo.Context) error { return c.NoContent(http.StatusNoContent) }
		request := httptest.NewRequest(tc.method, "/", nil)
		recorder := httptest.NewRecorder()
		c := e.NewContext(request, recorder)
		c.SetPath(tc.route)
		middleware.SetPrincipal(c, tc.principal)
		if err := middleware.ScopedTokenRoutes()(handler)(c); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != tc.want {
			t.Errorf("%s %s as %+v = %d, want %d", tc.method, tc.route, tc.principal.TokenEnvironments, recorder.Code, tc.want)
		}
	}
}
