package bootstrap

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

const plainConfiguration = `apiVersion: machinarchy.io/config/v1
items:
  - id: motd
    type: file
    spec: {path: /etc/motd, content: hello, mode: "0644"}
`

// An operator of one environment writes configurations, which belong to the
// workspace (ADR-131). The route is called, because the handler asks for a
// right of its own before the service does.
func TestAnEnvironmentOperatorWritesConfigurationsOverHTTP(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "envconfig", "envconfig-owner-secret-phrase")
		var session struct {
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "envconfig-owner-secret-phrase"}, http.StatusOK, &session)
		owner := session.Token
		var staging struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": "staging"}, http.StatusCreated, &staging)
		signIn := func(name string) (int, string) {
			var created struct {
				User struct {
					ID int `json:"id"`
				} `json:"user"`
			}
			c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": name, "email": name + "@example.test",
				"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &created)
			c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": name, "password": "quiet-orchard-lantern-47"}, http.StatusOK, &session)
			return created.User.ID, session.Token
		}
		operatorID, operator := signIn("stagingop")
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", operatorID, staging.ID), owner,
			map[string]string{"role": "operator"}, http.StatusOK, nil)
		_, reader := signIn("justreads")
		var issued struct {
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]any{"name": "ci-staging", "role": "operator",
			"environments": []map[string]string{{"environment": "staging"}}}, http.StatusCreated, &issued)

		check := map[string]any{"document": plainConfiguration}
		var created struct {
			ID string `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/managed/configurations/validate", operator, check, http.StatusOK, nil)
		c.mustJSON(http.MethodPost, "/api/v1/managed/configurations", operator,
			map[string]any{"name": "motd", "document": plainConfiguration}, http.StatusCreated, &created)
		revisions := "/api/v1/managed/configurations/" + created.ID + "/revisions"
		publish := map[string]any{"expectedRevision": 1, "document": plainConfiguration + "  - id: issue\n    type: file\n    spec: {path: /etc/issue, content: hi, mode: \"0644\"}\n"}
		c.mustJSON(http.MethodPost, revisions, operator, publish, http.StatusCreated, nil)

		for who, token := range map[string]string{"a reader": reader, "a token limited to staging": issued.Token} {
			for route, body := range map[string]any{
				"/api/v1/managed/configurations/validate": check,
				"/api/v1/managed/configurations":          map[string]any{"name": "other", "document": plainConfiguration},
				revisions:                                 publish,
			} {
				if status, data := c.call(http.MethodPost, route, token, body); status != http.StatusForbidden {
					t.Errorf("%s: POST %s = %d %s, want 403", who, route, status, data)
				}
			}
		}
		// A reference to a secret still needs an owner.
		secret := map[string]any{"document": `apiVersion: machinarchy.io/config/v1
items:
  - id: key
    type: file
    spec: {path: /etc/key, contentFrom: {secret: {id: 018f0000-0000-7000-8000-000000000000, version: 1}}}
`}
		if status, data := c.call(http.MethodPost, "/api/v1/managed/configurations/validate", operator, secret); status != http.StatusForbidden {
			t.Errorf("a secret reference = %d %s, want 403", status, data)
		}
	})
}
