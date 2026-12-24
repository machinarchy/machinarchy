package v1_test

import (
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/docs"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	agentstore "github.com/machinarchy/machinarchy/internal/store/agents"
	v1 "github.com/machinarchy/machinarchy/internal/transport/http/v1"
)

// readSpec decodes the served API description into target.
func readSpec(t *testing.T, target any) {
	t.Helper()
	recorder := httptest.NewRecorder()
	docs.SpecHandler().ServeHTTP(recorder, httptest.NewRequest("GET", "/openapi.json", nil))
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatal(err)
	}
}

// noInvitations mounts the invitation routes; nothing calls it.
type noInvitations struct{ domain.InvitationService }

// apiRoute is a registered route and its path as the API description has it.
type apiRoute struct {
	*echo.Route
	specPath string
}

func apiRoutes() []apiRoute {
	e := echo.New()
	v1.RegisterRoutes(e.Group("/api"), v1.Repositories{
		Configuration: &runtimeconfig.Service{}, Secrets: &secrets.Service{}, ManagedResources: &service.ManagedResourceService{},
		Agents: &agentstore.Store{}, Invitations: noInvitations{},
	}, nil, false, false, nil, nil, nil)
	param := regexp.MustCompile(`:([A-Za-z]+)`)
	var routes []apiRoute
	for _, route := range e.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") || route.Method == "echo_route_not_found" || strings.HasSuffix(route.Path, "/*") {
			continue
		}
		routes = append(routes, apiRoute{Route: route, specPath: strings.TrimSuffix(param.ReplaceAllString(route.Path, "{$1}"), "/")})
	}
	return routes
}

// TestOpenAPISpecCoversEveryRoute keeps docs/api/swagger.json in step with the
// router (AUDIT L-12): every registered API route and method must be
// documented. Regenerate with `make api-docs` after adding a route.
func TestOpenAPISpecCoversEveryRoute(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	readSpec(t, &spec)
	var missing []string
	for _, route := range apiRoutes() {
		if _, ok := spec.Paths[route.specPath][strings.ToLower(route.Method)]; !ok {
			missing = append(missing, route.Method+" "+route.specPath)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("docs/api/swagger.json is missing %d routes; run make api-docs:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
}
