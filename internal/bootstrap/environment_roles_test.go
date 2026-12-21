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
