package bootstrap

import (
	"net/http"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// A token admits servers on the word of its maker: it ends with the maker's
// ownership, and it does not speak for a protection that came later.
func TestJoinRechecksTheMakerAndTheEnvironment(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, db := joinServer(t, engine)
		web := s.token("web", nil)
		join := func(address, token, name string) joinAnswer {
			key, _ := hostKey(t)
			return s.join(address, "", map[string]any{"token": token, "name": name, "hostKeys": []string{key}})
		}
		set := func(statement string) {
			t.Helper()
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
		if got := join("203.0.113.21", web.Token, "one"); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}

		set(`UPDATE workspace_memberships SET role = 'operator'`)
		if got := join("203.0.113.22", web.Token, "two"); got.status != http.StatusUnauthorized {
			t.Errorf("the maker is no longer an owner: join = %d %s, want 401", got.status, got.body)
		}
		set(`DELETE FROM workspace_memberships`)
		if got := join("203.0.113.23", web.Token, "three"); got.status != http.StatusUnauthorized {
			t.Errorf("the maker is gone: join = %d %s, want 401", got.status, got.body)
		}
	})
}

func TestJoinDoesNotEnterAnEnvironmentProtectedLater(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, db := joinServer(t, engine)
		before := s.token("before", nil)
		join := func(address, token, name string) joinAnswer {
			key, _ := hostKey(t)
			return s.join(address, "", map[string]any{"token": token, "name": name, "hostKeys": []string{key}})
		}
		first := join("203.0.113.31", before.Token, "one")
		if first.status != http.StatusCreated {
			t.Fatalf("join = %d %s", first.status, first.body)
		}
		environment := s.hosts()["one"].Metadata.EnvironmentID
		if _, err := db.Exec(`UPDATE environments SET protected = TRUE`); err != nil {
			t.Fatal(err)
		}
		if got := join("203.0.113.32", before.Token, "two"); got.status != http.StatusUnauthorized {
			t.Errorf("protected since the token was made: join = %d %s, want 401", got.status, got.body)
		}
		var names []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		s.c.mustJSON(http.MethodGet, "/api/v1/environments", s.owner, nil, http.StatusOK, &names)
		var protected string
		for _, one := range names {
			if one.ID == environment {
				protected = one.Name
			}
		}
		// A token made and confirmed while it is protected admits servers.
		after := s.token("after", map[string]any{"environmentId": environment, "confirmEnvironment": []string{protected}})
		if got := join("203.0.113.33", after.Token, "three"); got.status != http.StatusCreated {
			t.Errorf("a confirmed token: join = %d %s, want 201", got.status, got.body)
		}
	})
}
