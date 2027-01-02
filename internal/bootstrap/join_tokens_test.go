package bootstrap

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

type joinTokenAnswer struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	EnvironmentID int               `json:"environmentId"`
	Labels        map[string]string `json:"labels"`
	MaxHosts      int               `json:"maxHosts"`
	Hosts         int               `json:"hosts"`
	RevokedAt     *string           `json:"revokedAt"`
	Token         string            `json:"token"`
	Username      string            `json:"username"`
	PublicKey     string            `json:"publicKey"`
	Connector     string            `json:"connectorKind"`
}

type joinSetup struct {
	c       apiClient
	owner   string
	profile string // SSH entry with a generated key
	cfg     *bootconfig.Config
}

func ownerLogin(c apiClient, password string) string {
	c.t.Helper()
	var session struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": password}, http.StatusOK, &session)
	return session.Token
}

// generatedProfile makes an SSH access entry whose key the server generates.
func generatedProfile(c apiClient, owner, name string) string {
	c.t.Helper()
	var created struct {
		ID string `json:"id"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", owner, map[string]any{"name": name, "generateKey": true,
		"spec": map[string]any{"connectorKind": "ssh", "authenticationMethod": "private-key", "username": "deploy", "enabled": true}}, http.StatusCreated, &created)
	return created.ID
}

func newJoinSetup(t *testing.T, engine bootconfig.DatabaseEngine) joinSetup {
	t.Helper()
	const password = "join-owner-secret-phrase"
	c := newEngineServer(t, engine, "join", password)
	owner := ownerLogin(c, password)
	return joinSetup{c: c, owner: owner, profile: generatedProfile(c, owner, "deploy")}
}

func TestJoinTokens(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newJoinSetup(t, engine)
		c, owner := s.c, s.owner
		const path = "/api/v1/agents/join-tokens"
		request := func(change map[string]any) map[string]any {
			body := map[string]any{"name": "web", "accessProfileId": s.profile, "maxHosts": 20, "labels": map[string]string{"tier": "web"}}
			for key, value := range change {
				body[key] = value
			}
			return body
		}
		refused := func(want int, says string, body map[string]any) {
			t.Helper()
			status, data := c.call(http.MethodPost, path, owner, body)
			if status != want || !strings.Contains(string(data), says) {
				t.Errorf("create %v = %d %s, want %d saying %q", body, status, data, want, says)
			}
		}

		var empty struct {
			Items []joinTokenAnswer `json:"items"`
		}
		status, data := c.call(http.MethodGet, path, owner, nil)
		if status != http.StatusOK || !strings.Contains(string(data), `"items":[]`) {
			t.Fatalf("empty list = %d %s", status, data)
		}

		var made joinTokenAnswer
		c.mustJSON(http.MethodPost, path, owner, request(nil), http.StatusCreated, &made)
		if !strings.HasPrefix(made.Token, "maj_") || made.Username != "deploy" || !strings.HasPrefix(made.PublicKey, "ssh-") ||
			made.MaxHosts != 20 || made.Labels["tier"] != "web" || made.EnvironmentID == 0 {
			t.Fatalf("created = %+v", made)
		}
		status, data = c.call(http.MethodGet, path, owner, nil)
		if status != http.StatusOK || strings.Contains(string(data), made.Token) || strings.Contains(string(data), "maj_") {
			t.Fatalf("the list shows the secret: %d %s", status, data)
		}
		c.mustJSON(http.MethodGet, path, owner, nil, http.StatusOK, &empty)
		if len(empty.Items) != 1 || empty.Items[0].ID != made.ID || empty.Items[0].Hosts != 0 {
			t.Fatalf("list = %+v", empty.Items)
		}

		refused(http.StatusConflict, "already", request(nil))
		refused(http.StatusBadRequest, "name", request(map[string]any{"name": "a b"}))
		refused(http.StatusBadRequest, "maxHosts", request(map[string]any{"name": "n1", "maxHosts": 0}))
		refused(http.StatusBadRequest, "maxHosts", request(map[string]any{"name": "n2", "maxHosts": 201}))
		refused(http.StatusBadRequest, "90 days", request(map[string]any{"name": "n3", "ttlSeconds": 91 * 24 * 3600}))
		refused(http.StatusBadRequest, "facts.", request(map[string]any{"name": "n4", "labels": map[string]string{"facts.os": "x"}}))
		refused(http.StatusBadRequest, "environment", request(map[string]any{"name": "n5", "environmentId": 99999}))
		refused(http.StatusBadRequest, "access entry", request(map[string]any{"name": "n6", "accessProfileId": "01900000-0000-7000-8000-000000000000"}))

		// An entry with a key the server does not know, and one with a password.
		var secret struct {
			ID string `json:"id"`
		}
		for name, entry := range map[string]struct{ purpose, value, method, says string }{
			"uploaded": {"ssh-credential", matrixKey(t), "private-key", "public key"},
			"password": {"ssh-credential", "a-long-host-password-1", "password", "private key"},
		} {
			c.mustJSON(http.MethodPost, "/api/v1/secrets", owner, map[string]string{"name": name, "purpose": entry.purpose, "value": entry.value}, http.StatusCreated, &secret)
			var profile struct {
				ID string `json:"id"`
			}
			c.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", owner, map[string]any{"name": name, "spec": map[string]any{
				"connectorKind": "ssh", "authenticationMethod": entry.method, "username": "deploy", "enabled": true,
				"credential": map[string]any{"id": secret.ID, "version": 1}}}, http.StatusCreated, &profile)
			refused(http.StatusBadRequest, entry.says, request(map[string]any{"name": name, "accessProfileId": profile.ID}))
		}
		var agentProfile struct {
			ID string `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", owner, map[string]any{"name": "agent",
			"spec": map[string]any{"connectorKind": "agent", "enabled": true}}, http.StatusCreated, &agentProfile)
		// An entry for agents needs no key; a disabled one lets nobody in.
		var forAgents joinTokenAnswer
		c.mustJSON(http.MethodPost, path, owner, request(map[string]any{"name": "n7", "accessProfileId": agentProfile.ID}), http.StatusCreated, &forAgents)
		if forAgents.Connector != "agent" || made.Connector != "ssh" || forAgents.Username != "" || forAgents.PublicKey != "" {
			t.Errorf("agent token = %+v, ssh token = %+v", forAgents, made)
		}
		c.mustJSON(http.MethodPut, "/api/v1/managed/access-profiles/"+agentProfile.ID, owner, map[string]any{"expectedRevision": 1,
			"spec": map[string]any{"connectorKind": "agent", "enabled": false}}, http.StatusCreated, nil)
		refused(http.StatusBadRequest, "disabled", request(map[string]any{"name": "n8", "accessProfileId": agentProfile.ID}))

		// A protected environment asks for its name.
		var prod struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]any{"name": "prod", "protected": true}, http.StatusCreated, &prod)
		refused(http.StatusConflict, "prod", request(map[string]any{"name": "live", "environmentId": prod.ID}))
		refused(http.StatusConflict, "prod", request(map[string]any{"name": "live", "environmentId": prod.ID, "confirmEnvironment": "staging"}))
		c.mustJSON(http.MethodPost, path, owner, request(map[string]any{"name": "live", "environmentId": prod.ID, "confirmEnvironment": "prod"}), http.StatusCreated, nil)

		c.mustJSON(http.MethodDelete, path+"/"+made.ID, owner, nil, http.StatusNoContent, nil)
		c.mustJSON(http.MethodDelete, path+"/"+made.ID, owner, nil, http.StatusNotFound, nil)
		c.mustJSON(http.MethodGet, path, owner, nil, http.StatusOK, &empty)
		var revoked bool
		for _, item := range empty.Items {
			revoked = revoked || item.ID == made.ID && item.RevokedAt != nil
		}
		if !revoked {
			t.Errorf("the revoked token is not listed as revoked: %+v", empty.Items)
		}
		c.mustJSON(http.MethodPost, path, owner, request(nil), http.StatusCreated, nil) // the name is free again

		status, data = c.call(http.MethodGet, "/api/v1/audit/events?limit=100", owner, nil)
		if status != http.StatusOK || !strings.Contains(string(data), "join_token.created") || !strings.Contains(string(data), "join_token.revoked") ||
			strings.Contains(string(data), "maj_") {
			t.Errorf("audit = %d %s", status, data)
		}
	})
}
