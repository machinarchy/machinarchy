package bootstrap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// People see their own rights (ADR-131 §3): /me has the roles in single
// environments, and a refusal says what is missing and who can help.
func TestPeopleSeeTheirOwnRights(t *testing.T) {
	t.Parallel()
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "selfrights", "selfrights-owner-secret-phrase")
		var session struct {
			Token string `json:"token"`
		}
		login := func(name, password string) string {
			c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": name, "password": password}, http.StatusOK, &session)
			return session.Token
		}
		owner := login("admin", "selfrights-owner-secret-phrase")
		var staging, production struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": "staging"}, http.StatusCreated, &staging)
		c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": "production"}, http.StatusCreated, &production)
		signup := func(name string) (string, int) {
			var created struct {
				User struct {
					ID int `json:"id"`
				} `json:"user"`
			}
			c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": name, "email": name + "@example.test",
				"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &created)
			return login(name, "quiet-orchard-lantern-47"), created.User.ID
		}
		reader, _ := signup("plainreader")
		member, memberID := signup("stagingop")
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", memberID, staging.ID), owner,
			map[string]string{"role": "operator"}, http.StatusOK, nil)

		var me struct {
			Role             domain.Role                    `json:"role"`
			EnvironmentRoles []domain.MemberEnvironmentRole `json:"environmentRoles"`
		}
		c.mustJSON(http.MethodGet, "/api/v1/me", member, nil, http.StatusOK, &me)
		want := domain.MemberEnvironmentRole{EnvironmentID: staging.ID, Environment: "staging", Role: domain.RoleOperator}
		if me.Role != domain.RoleReader || len(me.EnvironmentRoles) != 1 || me.EnvironmentRoles[0] != want {
			t.Errorf("me = %+v", me)
		}
		me.EnvironmentRoles = nil
		c.mustJSON(http.MethodGet, "/api/v1/me", reader, nil, http.StatusOK, &me)
		if len(me.EnvironmentRoles) != 0 {
			t.Errorf("a plain reader's me = %+v", me)
		}

		for name, refusal := range map[string]struct {
			token, method, path string
			body                any
			want                string
		}{
			"a reader runs": {reader, http.MethodPost, "/api/v1/managed/operations", map[string]any{},
				"permission denied. This needs the operator role. You are a reader. An owner can change that."},
			"a reader writes an environment": {reader, http.MethodPost, "/api/v1/environments", map[string]string{"name": "x"},
				"permission denied. This needs the operator role. You are a reader. An owner can change that."},
			"a member makes a group": {member, http.MethodPost, "/api/v1/managed/groups", map[string]any{"name": "g", "selector": "a=b"},
				"permission denied. This needs the operator role in the whole workspace. You are a reader, and operator in staging. An owner can change that."},
			"a member lists members": {member, http.MethodGet, "/api/v1/members", nil,
				"permission denied. This needs the owner role. You are a reader, and operator in staging. An owner can change that."},
			"a member adds a host to production": {member, http.MethodPost, "/api/v1/managed/hosts",
				map[string]any{"name": "web-2", "environmentId": production.ID, "spec": map[string]any{"presence": "Managed"}},
				"permission denied in environment: production. This needs the operator role there. You are a reader, and operator in staging. An owner can change that."},
		} {
			status, body := c.call(refusal.method, refusal.path, refusal.token, refusal.body)
			var answer struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(body, &answer); err != nil {
				t.Fatalf("%s: %s", name, body)
			}
			if status != http.StatusForbidden || answer.Code != "permission_denied" || answer.Error != refusal.want {
				t.Errorf("%s: %d %s %q, want %q", name, status, answer.Code, answer.Error, refusal.want)
			}
		}
	})
}
