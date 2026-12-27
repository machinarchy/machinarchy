package environments

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

type fakeAccess struct {
	err   error
	asked []string
}

func (f *fakeAccess) CheckDefaultAccess(_ context.Context, _ domain.Principal, id string) error {
	f.asked = append(f.asked, id)
	return f.err
}

// The access entry is checked whenever a request names it, "" included, and
// nothing is stored when it is refused.
func TestDefaultAccessIsCheckedBeforeItIsStored(t *testing.T) {
	principal := domain.Principal{UserID: 1, WorkspaceID: 3, Role: domain.RoleOperator}
	send := func(access DefaultAccess, method, body string) (*httptest.ResponseRecorder, *fakeEnvironments) {
		store := &fakeEnvironments{}
		e := echo.New()
		handler := NewHandler(store)
		if access != nil {
			handler.WithDefaultAccess(access)
		}
		RegisterRoutes(e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				middleware.SetPrincipal(c, principal)
				return next(c)
			}
		}), handler)
		path := "/api/v1/environments"
		if method == http.MethodPut {
			path += "/5"
		}
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, request)
		return recorder, store
	}
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		for name, refused := range map[string]struct {
			access DefaultAccess
			status int
		}{
			"not an owner":     {&fakeAccess{err: service.ErrAccessProfileOwnerRequired}, http.StatusForbidden},
			"with a password":  {&fakeAccess{err: resource.ErrDefaultAccessNeedsKey}, http.StatusConflict},
			"no such entry":    {&fakeAccess{err: resource.ErrAccessProfileNotFound}, http.StatusNotFound},
			"nobody can check": {nil, http.StatusForbidden},
		} {
			for _, id := range []string{"p1", ""} {
				got, store := send(refused.access, method, `{"name":"x","accessProfileId":"`+id+`"}`)
				if got.Code != refused.status || len(store.workspaces) != 0 {
					t.Errorf("%s %s with %q = %d %s, stored %v", method, name, id, got.Code, got.Body, store.workspaces)
				}
			}
		}
		access := &fakeAccess{err: service.ErrAccessProfileOwnerRequired}
		if got, _ := send(access, method, `{"name":"x"}`); got.Code >= 300 || len(access.asked) != 0 {
			t.Errorf("%s without the entry = %d, asked %v", method, got.Code, access.asked)
		}
	}
	if _, store := send(&fakeAccess{}, http.MethodPut, `{"name":"x","accessProfileId":""}`); store.change == nil || store.change.AccessProfileID == nil || *store.change.AccessProfileID != "" {
		t.Errorf("change = %+v", store.change)
	}
}
