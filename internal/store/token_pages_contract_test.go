package store_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// pagesOf reads a list with every limit and wants the same IDs each time.
func pagesOf(t *testing.T, name string, want []string, list func(cursor string, limit int) ([]string, string, error)) {
	t.Helper()
	for _, limit := range []int{0, 1, 2, len(want) - 1, len(want), len(want) + 1} {
		var got []string
		cursor := ""
		for {
			page, next, err := list(cursor, limit)
			if err != nil || len(page) == 0 || (limit > 0 && len(page) > limit) {
				t.Fatalf("%s, limit %d after %q = %v, %v", name, limit, cursor, page, err)
			}
			got = append(got, page...)
			if next == "" {
				break
			}
			cursor = next
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s, limit %d listed %v, want %v", name, limit, got, want)
		}
	}
	for _, cursor := range []string{"x", "-1", "0", "%%%", resource.OperationCursor("", "a"), resource.OperationCursor("a", ""), resource.OperationCursor("a\x00b", "c"), resource.OperationCursor("\xff", "c")} {
		if _, _, err := list(cursor, 1); !errors.Is(err, domain.ErrInvalidInput) && !errors.Is(err, resource.ErrInvalidResource) {
			t.Errorf("%s with cursor %q = %v, want an invalid request", name, cursor, err)
		}
	}
}

func testAgentAndTokenPages(t *testing.T, f *fixture) {
	ctx, ws := context.Background(), domain.DefaultWorkspaceID
	alice, bob := f.member(t, "alice", domain.RoleOwner), f.member(t, "bob", domain.RoleOwner)
	now := time.Now().UTC().Truncate(time.Second)

	var tokens, enrollments, agents []string
	for i := range 5 {
		expires := now.Add(time.Hour)
		token := &domain.APIToken{UserID: alice.ID, WorkspaceID: ws, Name: fmt.Sprint("t", i), Role: domain.RoleReader,
			TokenHash: strings.Repeat(fmt.Sprint(i), 64), CreatedAt: now, ExpiresAt: &expires}
		if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
			t.Fatal(err)
		}
		tokens = append([]string{fmt.Sprint(token.ID)}, tokens...)

		// Two of each time, so that the ID decides between them.
		at := now.Add(time.Duration(i/2) * time.Second)
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, resource.EnrollmentToken{ID: fmt.Sprint("enr-", i), Hash: strings.Repeat(fmt.Sprint(i), 64),
			CreatedBy: alice.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		agent := resource.Agent{ID: fmt.Sprint("agent-", i), Hostname: "web", AgentVersion: "1", OS: "linux", Architecture: "amd64", Capabilities: []string{},
			PublicKey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(i + 1)}, 32)).Public().(ed25519.PublicKey), LeaseID: "l",
			LeaseExpiresAt: at.Add(time.Minute), RegisteredAt: at, LastSeenAt: at}
		if _, err := f.stores.Agents.RegisterAgent(ctx, agent, "req-"+agent.ID, resource.Enrollment{Shared: true}); err != nil {
			t.Fatal(err)
		}
		agents = append(agents, agent.ID)
	}
	enrollments = []string{"enr-4", "enr-2", "enr-3", "enr-0", "enr-1"}
	expires := now.Add(time.Hour)
	foreign := &domain.APIToken{UserID: bob.ID, WorkspaceID: ws, Name: "bob", Role: domain.RoleReader, TokenHash: strings.Repeat("b", 64), CreatedAt: now, ExpiresAt: &expires}
	if err := f.stores.Access.CreateAPIToken(ctx, foreign); err != nil {
		t.Fatal(err)
	}

	pagesOf(t, "API tokens", tokens, func(cursor string, limit int) (ids []string, next string, err error) {
		page, next, err := f.stores.Access.ListAPITokens(ctx, alice.ID, ws, cursor, limit)
		for _, item := range page {
			ids = append(ids, fmt.Sprint(item.ID))
		}
		return ids, next, err
	})
	pagesOf(t, "enrolment tokens", enrollments, func(cursor string, limit int) (ids []string, next string, err error) {
		page, next, err := f.stores.Agents.ListEnrollmentTokens(ctx, cursor, limit)
		for _, item := range page {
			ids = append(ids, item.ID)
		}
		return ids, next, err
	})
	pagesOf(t, "agents", agents, func(cursor string, limit int) (ids []string, next string, err error) {
		page, next, err := f.stores.Agents.ListAgents(ctx, cursor, limit)
		for _, item := range page {
			ids = append(ids, item.ID)
		}
		return ids, next, err
	})

	// One token by ID: only its owner's, and only in its workspace.
	if token, err := f.stores.Access.GetAPIToken(ctx, foreign.ID, bob.ID, ws); err != nil || token.Name != "bob" {
		t.Errorf("bob's token = %+v, %v", token, err)
	}
	for name, call := range map[string]func() error{
		"another user's":      func() error { _, err := f.stores.Access.GetAPIToken(ctx, foreign.ID, alice.ID, ws); return err },
		"another workspace's": func() error { _, err := f.stores.Access.GetAPIToken(ctx, foreign.ID, bob.ID, ws+1); return err },
		"an unknown one":      func() error { _, err := f.stores.Access.GetAPIToken(ctx, 999999, bob.ID, ws); return err },
	} {
		if err := call(); !errors.Is(err, domain.ErrAPITokenNotFound) {
			t.Errorf("%s token = %v, want not found", name, err)
		}
	}
}

// Tokens that ended before the cutoff go, whatever ended them; one that still
// works never does, and the audit trail keeps what was issued and revoked.
func testEndedTokensAreDeleted(t *testing.T, f *fixture) {
	ctx, ws := context.Background(), domain.DefaultWorkspaceID
	owner := f.member(t, "alice", domain.RoleOwner)
	if err := f.stores.Environments.CreateEnvironment(ctx, &domain.Environment{WorkspaceID: ws, Name: "tokens"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	cutoff := now.Add(-domain.TokenHistory)
	hashes := 0
	hash := func() string { hashes++; return fmt.Sprintf("%064d", hashes) }
	set := func(query string, args ...any) {
		t.Helper()
		if f.engine == store.EnginePostgres {
			for i := 1; strings.Contains(query, "?"); i++ {
				query = strings.Replace(query, "?", fmt.Sprint("$", i), 1)
			}
		}
		if _, err := f.raw(t).ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	text := func(at time.Time) string { return at.Format("2006-01-02T15:04:05.000000000Z07:00") }

	api := func(name string, expires, revoked time.Time) {
		t.Helper()
		token := &domain.APIToken{UserID: owner.ID, WorkspaceID: ws, Name: name, Role: domain.RoleReader, TokenHash: hash(),
			CreatedAt: now.Add(-300 * 24 * time.Hour), ExpiresAt: &expires, Environments: []domain.TokenEnvironment{{Environment: "tokens", Role: domain.RoleReader}}}
		if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
			t.Fatal(err)
		}
		if !revoked.IsZero() {
			if err := f.stores.Access.RevokeAPIToken(ctx, token.ID, owner.ID, ws); err != nil {
				t.Fatal(err)
			}
			set(`UPDATE api_tokens SET revoked_at = ? WHERE id = ?`, text(revoked), token.ID)
		}
	}
	never := time.Time{}
	api("live", now.Add(time.Hour), never)
	api("expired long ago", cutoff.Add(-time.Second), never)
	api("expired at the cutoff", cutoff, never)
	api("expired lately", now.Add(-time.Hour), never)
	api("revoked long ago", now.Add(time.Hour), cutoff.Add(-time.Second))
	api("revoked lately", now.Add(time.Hour), now.Add(-time.Hour))

	enroll := func(id string, expires time.Time, column string) {
		t.Helper()
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, resource.EnrollmentToken{ID: id, Hash: hash(), CreatedBy: owner.ID,
			CreatedAt: expires.Add(-time.Hour), ExpiresAt: expires}); err != nil {
			t.Fatal(err)
		}
		if column != "" {
			set(`UPDATE agent_enrollment_tokens SET `+column+` = ? WHERE id = ?`, text(expires.Add(-time.Minute)), id)
		}
	}
	enroll("live", now.Add(time.Hour), "")
	enroll("old", cutoff.Add(-time.Second), "")
	enroll("old-used", cutoff.Add(-time.Second), "used_at")
	enroll("old-revoked", cutoff.Add(-time.Second), "revoked_at")
	enroll("new-used", now.Add(-time.Hour), "used_at")

	apiTokens := f.stores.Access.(domain.APITokenPruner)
	for name, prune := range map[string]func(time.Time, int) (int, error){
		"API": func(at time.Time, limit int) (int, error) { return apiTokens.PruneAPITokens(ctx, at, limit) },
		"enrolment": func(at time.Time, limit int) (int, error) {
			return f.stores.Agents.PruneEnrollmentTokens(ctx, at, limit)
		},
	} {
		for wrong, call := range map[string]func() (int, error){
			"no limit": func() (int, error) { return prune(cutoff, 0) }, "no cutoff": func() (int, error) { return prune(time.Time{}, 1) },
			"a cutoff to come": func() (int, error) { return prune(now.Add(2*time.Hour), 9) },
		} {
			if n, err := call(); n != 0 || !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("%s tokens with %s = %d, %v", name, wrong, n, err)
			}
		}
		total := 0
		for {
			n, err := prune(cutoff, 1)
			if err != nil || n > 1 {
				t.Fatalf("%s tokens: %d deleted, %v; want at most 1 at a time", name, n, err)
			}
			if total += n; n == 0 {
				break
			}
		}
		if want := map[string]int{"API": 2, "enrolment": 3}[name]; total != want {
			t.Errorf("%s tokens: %d deleted, want %d", name, total, want)
		}
	}

	var names, ids []string
	kept, _, err := f.stores.Access.ListAPITokens(ctx, owner.ID, ws, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range kept {
		names = append(names, token.Name)
	}
	if want := []string{"revoked lately", "expired lately", "expired at the cutoff", "live"}; !slices.Equal(names, want) {
		t.Errorf("API tokens left: %v, want %v", names, want)
	}
	left, _, err := f.stores.Agents.ListEnrollmentTokens(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range left {
		ids = append(ids, token.ID)
	}
	if want := []string{"live", "new-used"}; !slices.Equal(ids, want) {
		t.Errorf("enrolment tokens left: %v, want %v", ids, want)
	}
	var orphans int
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_token_environments`).Scan(&orphans); err != nil || orphans != len(names) {
		t.Errorf("%d environments of tokens left, %v; want %d", orphans, err, len(names))
	}
	created := 0
	for _, event := range auditEvents(t, f, ws) {
		if event.Action == domain.AuditAPITokenCreated {
			created++
		}
	}
	if created != 6 {
		t.Errorf("%d events of created API tokens left, want 6", created)
	}
	if result, err := f.stores.Audit.VerifyAuditChain(ctx, ws); err != nil || !result.Valid {
		t.Errorf("audit chain after the prune = %+v, %v", result, err)
	}
}

// The list says which host an agent serves.
func testAgentListNamesTheHost(t *testing.T, f *fixture) {
	ctx, w := context.Background(), newHostWork(t, f)
	owner, now := f.member(t, "alice", domain.RoleOwner), time.Now().UTC().Truncate(time.Second)
	secret, token, err := resource.NewEnrollmentToken("", time.Hour, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	token.HostID = string(w.hosts[0].Metadata.ID)
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	for i, enrollment := range []resource.Enrollment{{TokenHash: resource.HashEnrollmentToken(secret)}, {Shared: true}} {
		agent := resource.Agent{ID: fmt.Sprint("agent-", i), Hostname: "web", AgentVersion: "1", OS: "linux", Architecture: "amd64", Capabilities: []string{},
			PublicKey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(i + 40)}, 32)).Public().(ed25519.PublicKey), LeaseID: "l",
			LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}
		if _, err := f.stores.Agents.RegisterAgent(ctx, agent, "req-"+agent.ID, enrollment); err != nil {
			t.Fatal(err)
		}
	}
	agents, _, err := f.stores.Agents.ListAgents(ctx, "", 0)
	if err != nil || len(agents) != 2 || agents[0].BoundHostID != token.HostID || agents[1].BoundHostID != "" ||
		agents[0].SharedEnrollment || !agents[1].SharedEnrollment {
		t.Fatalf("agents = %+v, %v", agents, err)
	}
}
