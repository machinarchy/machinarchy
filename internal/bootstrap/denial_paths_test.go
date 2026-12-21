package bootstrap

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

type hostPage struct {
	Items []struct {
		Metadata struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"metadata"`
	} `json:"items"`
}

func (p hostPage) names() map[string]bool {
	out := map[string]bool{}
	for _, h := range p.Items {
		out[h.Metadata.Name] = true
	}
	return out
}

func login(c apiClient, user, password string) string {
	var s struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": user, "password": password}, http.StatusOK, &s)
	return s.Token
}

// tamperToken always changes the decoded signature. Editing the last base64url
// characters is not safe: the final character carries unused padding bits, so
// some edits decode to the same bytes and the token stays valid.
func tamperToken(token string) string {
	i := len(token) - 10
	repl := byte('A')
	if token[i] == repl {
		repl = 'B'
	}
	return token[:i] + string(repl) + token[i+1:]
}

// TestCredentialDenialPaths covers credentials that are present but invalid:
// each must be refused with 401 on a protected route, never reach a handler.
func TestCredentialDenialPaths(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "denial", "denial-owner-secret-phrase")
		owner := login(c, "admin", "denial-owner-secret-phrase")

		var created struct {
			ID    int    `json:"id"`
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]string{"name": "to-revoke", "role": "operator"}, http.StatusCreated, &created)
		if status, _ := c.call(http.MethodGet, "/api/v1/environments", created.Token, nil); status != http.StatusOK {
			t.Fatalf("fresh token = %d, want 200", status)
		}
		c.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", created.ID), owner, nil, http.StatusOK, nil)

		for name, token := range map[string]string{
			"revoked API token":   created.Token,
			"garbage token":       "not-a-token",
			"tampered session":    tamperToken(owner),
			"truncated session":   owner[:len(owner)/2],
			"wrong-length secret": "mch_" + "0123456789abcdef",
		} {
			for _, route := range []struct{ method, path string }{
				{http.MethodGet, "/api/v1/me"},
				{http.MethodGet, "/api/v1/environments"},
				{http.MethodGet, "/api/v1/managed/hosts"},
				{http.MethodPost, "/api/v1/environments"},
				{http.MethodGet, "/api/v1/audit/events"},
			} {
				if status, body := c.call(route.method, route.path, token, map[string]string{"name": "x"}); status != http.StatusUnauthorized {
					t.Errorf("%s: %s %s = %d %s, want 401", name, route.method, route.path, status, body)
				}
			}
		}
	})
}

// TestSharedInventoryAcrossAccounts: every account sees one workspace
// inventory (ADR 0003), writers' changes are visible to every other account
// and token, and a demoted account loses write access on its existing session.
func TestSharedInventoryAcrossAccounts(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "shared", "shared-owner-secret-phrase")
		owner := login(c, "admin", "shared-owner-secret-phrase")

		signup := func(name string) (string, int) {
			var s struct {
				Token string `json:"token"`
				User  struct {
					ID int `json:"id"`
				} `json:"user"`
			}
			c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": name, "email": name + "@example.test",
				"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &s)
			return s.Token, s.User.ID
		}
		readerToken, _ := signup("sharedreader")
		_, opID := signup("sharedoperator")
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/role", opID), owner, map[string]string{"role": "operator"}, http.StatusOK, nil)
		operator := login(c, "sharedoperator", "quiet-orchard-lantern-47")
		var apiTok struct {
			Token string `json:"token"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]string{"name": "shared-reader", "role": "reader"}, http.StatusCreated, &apiTok)

		create := func(token, name string, want int) {
			t.Helper()
			c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", token, map[string]any{"name": name,
				"spec": map[string]any{"presence": "Managed"}}, want, nil)
		}
		create(owner, "by-owner", http.StatusCreated)
		create(operator, "by-operator", http.StatusCreated)
		create(readerToken, "by-reader", http.StatusForbidden)
		create(apiTok.Token, "by-token", http.StatusForbidden)

		everyone := map[string]string{"owner": owner, "operator": operator, "reader": readerToken, "reader token": apiTok.Token}
		for who, token := range everyone {
			var page hostPage
			c.mustJSON(http.MethodGet, "/api/v1/managed/hosts", token, nil, http.StatusOK, &page)
			got := page.names()
			if len(got) != 2 || !got["by-owner"] || !got["by-operator"] {
				t.Errorf("%s sees %v, want exactly by-owner and by-operator", who, got)
			}
		}

		// A reader cannot delete or relabel another account's host.
		var page hostPage
		c.mustJSON(http.MethodGet, "/api/v1/managed/hosts", owner, nil, http.StatusOK, &page)
		id := page.Items[0].Metadata.ID
		for _, token := range []string{readerToken, apiTok.Token} {
			if status, _ := c.call(http.MethodPatch, "/api/v1/managed/hosts/"+id+"/labels", token, map[string]any{"labels": map[string]string{"x": "y"}}); status != http.StatusForbidden {
				t.Errorf("reader relabel = %d, want 403", status)
			}
			if status, _ := c.call(http.MethodDelete, "/api/v1/managed/hosts/"+id+"?revision=1", token, nil); status != http.StatusForbidden {
				t.Errorf("reader delete = %d, want 403", status)
			}
		}

		// Demotion applies to the existing session at once.
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/role", opID), owner, map[string]string{"role": "reader"}, http.StatusOK, nil)
		create(operator, "after-demotion", http.StatusForbidden)
		c.mustJSON(http.MethodGet, "/api/v1/managed/hosts", operator, nil, http.StatusOK, nil)
	})
}
