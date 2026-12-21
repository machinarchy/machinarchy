package bootstrap

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// A member's environment role is enforced by the running server: the role
// reaches the principal through the session, and a refusal names the
// environment (ADR-111 §4, §7).
func TestEnvironmentRolesEnforcedOverHTTP(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "envroles", "envroles-owner-secret-phrase")
		var session struct {
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "envroles-owner-secret-phrase"}, http.StatusOK, &session)
		ownerToken := session.Token
		var staging struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/environments", ownerToken, map[string]string{"name": "staging"}, http.StatusCreated, &staging)
		var production struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/environments", ownerToken, map[string]string{"name": "production"}, http.StatusCreated, &production)

		var created struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		}
		c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "stagingop", "email": "stagingop@example.test",
			"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &created)
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", created.User.ID, staging.ID), ownerToken,
			map[string]string{"role": "operator"}, http.StatusOK, nil)
		// The session is made after the role, but the role is read per request.
		c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "stagingop", "password": "quiet-orchard-lantern-47"}, http.StatusOK, &session)
		member := session.Token

		host := func(token string, environmentID int, name string, want int) []byte {
			t.Helper()
			body := map[string]any{"name": name, "spec": map[string]any{"presence": "Managed"}}
			if environmentID != 0 {
				body["environmentId"] = environmentID
			}
			status, data := c.call(http.MethodPost, "/api/v1/managed/hosts", token, body)
			if status != want {
				t.Fatalf("create %s = %d %s, want %d", name, status, data, want)
			}
			return data
		}
		host(member, staging.ID, "web-staging", http.StatusCreated)
		if data := host(member, production.ID, "web-production", http.StatusForbidden); !strings.Contains(string(data), "production") {
			t.Fatalf("refusal %s must name the environment", data)
		}
		host(member, 0, "web-default", http.StatusForbidden)

		// Lowering the role to nothing takes effect on the next request.
		c.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", created.User.ID, staging.ID), ownerToken, nil, http.StatusOK, nil)
		host(member, staging.ID, "web-staging-2", http.StatusForbidden)

		// A role set again applies at once.
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", created.User.ID, staging.ID), ownerToken,
			map[string]string{"role": "operator"}, http.StatusOK, nil)
		host(member, staging.ID, "web-staging-3", http.StatusCreated)
	})
}

// A token limited to one environment is enforced by the running server: it sees
// only that environment, and every route that does not filter by environment is
// closed to it (ADR-111 §5).
func TestScopedTokenEnforcedOverHTTP(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "scopedtoken", "scopedtoken-owner-secret-phrase")
		var session struct {
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "scopedtoken-owner-secret-phrase"}, http.StatusOK, &session)
		owner := session.Token
		ids := map[string]int{}
		for _, name := range []string{"staging", "production"} {
			var environment struct {
				ID int `json:"id"`
			}
			c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": name}, http.StatusCreated, &environment)
			ids[name] = environment.ID
			c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", owner,
				map[string]any{"name": "web-" + name, "environmentId": environment.ID, "spec": map[string]any{"presence": "Managed"}}, http.StatusCreated, nil)
		}
		hostID := func(name string) string {
			var page struct {
				Items []struct {
					Metadata struct {
						ID, Name string
					} `json:"metadata"`
				} `json:"items"`
			}
			c.mustJSON(http.MethodGet, "/api/v1/managed/hosts", owner, nil, http.StatusOK, &page)
			for _, item := range page.Items {
				if item.Metadata.Name == name {
					return item.Metadata.ID
				}
			}
			t.Fatalf("host %s not listed", name)
			return ""
		}
		productionHost := hostID("web-production")

		// Unknown environments and roles above the token's are refused.
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]any{"name": "bad", "role": "reader",
			"environments": []map[string]string{{"environment": "nowhere"}}}, http.StatusBadRequest, nil)
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]any{"name": "bad", "role": "reader",
			"environments": []map[string]string{{"environment": "staging", "role": "operator"}}}, http.StatusBadRequest, nil)

		var issued struct {
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]any{"name": "ci-staging", "role": "operator",
			"environments": []map[string]string{{"environment": "staging"}}}, http.StatusCreated, &issued)
		token := issued.Token

		var listed []struct {
			ID   int `json:"id"`
			Name string
		}
		c.mustJSON(http.MethodGet, "/api/v1/environments", token, nil, http.StatusOK, &listed)
		if len(listed) != 1 || listed[0].ID != ids["staging"] {
			t.Fatalf("environments for the token = %+v, want only staging", listed)
		}
		var page struct {
			Items []struct {
				Metadata struct{ Name string } `json:"metadata"`
			} `json:"items"`
		}
		c.mustJSON(http.MethodGet, "/api/v1/managed/hosts", token, nil, http.StatusOK, &page)
		if len(page.Items) != 1 || page.Items[0].Metadata.Name != "web-staging" {
			t.Fatalf("hosts for the token = %+v, want only web-staging", page.Items)
		}
		if status, data := c.call(http.MethodGet, "/api/v1/managed/hosts/"+productionHost, token, nil); status != http.StatusNotFound {
			t.Fatalf("a production host for the token = %d %s, want 404", status, data)
		}
		// Routes that know nothing of environments stay closed.
		for _, path := range []string{"/api/v1/managed/groups", "/api/v1/managed/config-assignments", "/api/v1/managed/hosts/events"} {
			if status, data := c.call(http.MethodGet, path, token, nil); status != http.StatusForbidden {
				t.Errorf("GET %s for the token = %d %s, want 403", path, status, data)
			}
		}
		// Runs: the three read routes are open to the token (the service filters them,
		// see TestScopedTokenReadsRuns; command execution is off in this server, so no
		// run exists here), and the rest of the run routes stay closed.
		var runs struct {
			Items []struct{ ID string } `json:"items"`
		}
		c.mustJSON(http.MethodGet, "/api/v1/managed/operations", token, nil, http.StatusOK, &runs)
		if len(runs.Items) != 0 {
			t.Fatalf("runs for the token = %+v, want none", runs.Items)
		}
		if status, data := c.call(http.MethodGet, "/api/v1/managed/operations/"+productionHost, token, nil); status != http.StatusNotFound {
			t.Errorf("GET a missing run for the token = %d %s, want 404", status, data)
		}
		for _, path := range []string{"/api/v1/managed/operations/" + productionHost + "/export", "/api/v1/managed/operations/" + productionHost + "/events"} {
			if status, data := c.call(http.MethodGet, path, token, nil); status != http.StatusForbidden {
				t.Errorf("GET %s for the token = %d %s, want 403", path, status, data)
			}
		}
		// The owner is unaffected, and the scope is listed.
		c.mustJSON(http.MethodGet, "/api/v1/managed/groups", owner, nil, http.StatusOK, nil)
		var tokens []struct {
			Name         string
			Environments []struct{ Environment, Role string } `json:"environments"`
		}
		c.mustJSON(http.MethodGet, "/api/v1/tokens", owner, nil, http.StatusOK, &tokens)
		if len(tokens) != 1 || len(tokens[0].Environments) != 1 || tokens[0].Environments[0].Environment != "staging" || tokens[0].Environments[0].Role != "operator" {
			t.Fatalf("token list = %+v", tokens)
		}
	})
}
