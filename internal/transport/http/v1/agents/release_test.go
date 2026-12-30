package agents

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

func TestListNamesTheNewerReleaseTheServerCarries(t *testing.T) {
	revoked := time.Now()
	for name, c := range map[string]struct {
		carried, reported, want string
		revoked                 *time.Time
	}{
		"older patch":         {carried: "0.15.1", reported: "v0.15.0", want: "0.15.1"},
		"older minor":         {carried: "0.15.0", reported: "0.14.9", want: "0.15.0"},
		"older major":         {carried: "1.0.0", reported: "v0.15.0", want: "1.0.0"},
		"numbers, not text":   {carried: "0.10.0", reported: "v0.9.0", want: "0.10.0"},
		"the same":            {carried: "0.15.0", reported: "v0.15.0"},
		"newer than carried":  {carried: "0.14.0", reported: "v0.15.0"},
		"development build":   {carried: "0.15.0", reported: "dev"},
		"build after a tag":   {carried: "0.15.0", reported: "v0.14.0-3-gabc"},
		"nothing reported":    {carried: "0.15.0", reported: ""},
		"server carries none": {carried: "", reported: "v0.1.0"},
		"a revoked agent":     {carried: "0.15.0", reported: "v0.14.0", revoked: &revoked},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{agents: []resource.Agent{{ID: "a1", AgentVersion: c.reported, RevokedAt: c.revoked}}}
			e := echo.New()
			inject := func(next echo.HandlerFunc) echo.HandlerFunc {
				return func(context echo.Context) error {
					middleware.SetPrincipal(context, domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner})
					return next(context)
				}
			}
			RegisterRoutes(e.Group("/api/v1", inject), NewHandler(store, nil, nil).WithAgentRelease(c.carried))
			response := call(e, http.MethodGet, "/api/v1/agents", "")
			var listed struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || len(listed.Items) != 1 {
				t.Fatalf("list = %d %s", response.Code, response.Body)
			}
			got, said := listed.Items[0]["availableVersion"]
			if c.want == "" && said || c.want != "" && got != c.want {
				t.Fatalf("availableVersion = %v, want %q", got, c.want)
			}
		})
	}
}
