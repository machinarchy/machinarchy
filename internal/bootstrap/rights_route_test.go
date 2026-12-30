package bootstrap

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// GET /api/v1/rights (ADR-131 §4): owners see everybody and every token,
// everybody else sees their own line.
func TestRightsRoute(t *testing.T) {
	t.Parallel()
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "rightsroute", "rightsroute-owner-secret-phrase")
		var session struct {
			Token string `json:"token"`
		}
		login := func(name, password string) string {
			c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": name, "password": password}, http.StatusOK, &session)
			return session.Token
		}
		owner := login("admin", "rightsroute-owner-secret-phrase")
		var staging, production struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": "staging"}, http.StatusCreated, &staging)
		c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": "production"}, http.StatusCreated, &production)
		var created struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		}
		c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "dev", "email": "dev@example.test",
			"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &created)
		c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", created.User.ID, staging.ID), owner,
			map[string]string{"role": "operator"}, http.StatusOK, nil)
		dev := login("dev", "quiet-orchard-lantern-47")
		issue := func(body map[string]any) string {
			var token struct {
				Token string `json:"token"`
			}
			c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, body, http.StatusCreated, &token)
			return token.Token
		}
		ci := issue(map[string]any{"name": "ci", "role": "operator", "environments": []map[string]string{{"environment": "staging", "role": "operator"}}})
		issue(map[string]any{"name": "sync", "role": "operator", "only": "import"})
		plain := issue(map[string]any{"name": "laptop", "role": "reader"})

		type answer struct {
			Items []domain.RightsSubject `json:"items"`
			Next  string                 `json:"nextCursor"`
			May   []struct {
				Text  string `json:"text"`
				Needs string `json:"needs"`
				Where string `json:"where"`
			} `json:"may"`
		}
		get := func(token, query string) answer {
			var got answer
			c.mustJSON(http.MethodGet, "/api/v1/rights"+query, token, nil, http.StatusOK, &got)
			return got
		}
		// name → "environment:role:from" for each environment
		said := func(a answer) map[string]string {
			out := map[string]string{}
			for _, s := range a.Items {
				var in []string
				for _, e := range s.Environments {
					in = append(in, e.Environment+":"+string(e.Role)+":"+e.From)
				}
				out[s.Name] = strings.TrimSpace(fmt.Sprintf("%s %s %s %s", s.Kind, s.Role, s.Only, strings.Join(in, ",")))
			}
			return out
		}
		check := func(name string, got answer, want map[string]string) {
			t.Helper()
			have := said(got)
			if fmt.Sprint(have) != fmt.Sprint(want) {
				t.Errorf("%s:\n got %v\nwant %v", name, have, want)
			}
		}

		all := get(owner, "")
		check("an owner", all, map[string]string{
			"admin":  "member owner  default:owner:workspace,staging:owner:workspace,production:owner:workspace",
			"dev":    "member reader  default:reader:workspace,staging:operator:environment,production:reader:workspace",
			"ci":     "token operator  staging:operator:token",
			"sync":   "token operator import default:operator:workspace,staging:operator:workspace,production:operator:workspace",
			"laptop": "token reader  default:reader:workspace,staging:reader:workspace,production:reader:workspace",
		})
		if len(all.May) < 10 || !slices.ContainsFunc(all.May, func(m struct {
			Text  string `json:"text"`
			Needs string `json:"needs"`
			Where string `json:"where"`
		}) bool {
			return m.Needs == "owner"
		}) {
			t.Errorf("may = %+v", all.May)
		}
		own := map[string]string{"dev": "member reader  default:reader:workspace,staging:operator:environment,production:reader:workspace"}
		check("a member", get(dev, ""), own)
		check("a member, asking for themselves", get(dev, "?who=dev"), own)
		check("a member, one environment", get(dev, "?environment=staging"), map[string]string{"dev": "member reader  staging:operator:environment"})
		check("a token", get(plain, ""), map[string]string{"laptop": "token reader  default:reader:workspace,staging:reader:workspace,production:reader:workspace"})
		check("an owner, one environment", get(owner, "?environment=production"), map[string]string{
			"admin": "member owner  production:owner:workspace", "dev": "member reader  production:reader:workspace",
			"sync": "token operator import production:operator:workspace", "laptop": "token reader  production:reader:workspace",
		})
		check("an owner, one person", get(owner, "?who=ci"), map[string]string{"ci": "token operator  staging:operator:token"})

		first := get(owner, "?limit=2")
		rest := get(owner, "?limit=100&cursor="+first.Next)
		if len(first.Items) != 2 || first.Next == "" || len(rest.Items) != 3 || rest.Next != "" {
			t.Errorf("pages: %d %q then %d %q", len(first.Items), first.Next, len(rest.Items), rest.Next)
		}

		for name, refused := range map[string]struct {
			token, query string
			status       int
			want         string
		}{
			"a member asks for the owner":          {dev, "?who=admin", http.StatusForbidden, "only an owner sees the rights of others"},
			"a token asks for a member":            {plain, "?who=dev", http.StatusForbidden, "only an owner sees the rights of others"},
			"a token limited to some environments": {ci, "", http.StatusForbidden, "cannot use this route"},
			"an unknown environment":               {owner, "?environment=qa", http.StatusBadRequest, "no environment is named"},
			"no limit":                             {owner, "?limit=0", http.StatusBadRequest, "limit"},
			"a made-up cursor":                     {owner, "?cursor=x", http.StatusBadRequest, "cursor"},
		} {
			status, body := c.call(http.MethodGet, "/api/v1/rights"+refused.query, refused.token, nil)
			if status != refused.status || !strings.Contains(string(body), refused.want) {
				t.Errorf("%s: %d %s", name, status, body)
			}
		}
		if status, body := c.call(http.MethodGet, "/api/v1/rights", "", nil); status != http.StatusUnauthorized {
			t.Errorf("without a sign-in: %d %s", status, body)
		}
	})
}
