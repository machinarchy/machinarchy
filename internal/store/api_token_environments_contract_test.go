package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func testAPITokenEnvironments(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID
	owner := f.member(t, "token-owner", domain.RoleOwner)
	staging := &domain.Environment{WorkspaceID: ws, Name: "tok-staging"}
	production := &domain.Environment{WorkspaceID: ws, Name: "tok-production"}
	for _, e := range []*domain.Environment{staging, production} {
		if err := f.stores.Environments.CreateEnvironment(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	foreign := &domain.Environment{WorkspaceID: f.newWorkspace(t, "tok-other"), Name: "tok-foreign"}
	if err := f.stores.Environments.CreateEnvironment(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	access := f.stores.Access
	newToken := func(name, hash string, role domain.Role, scope ...domain.TokenEnvironment) *domain.APIToken {
		expires := time.Now().Add(time.Hour)
		return &domain.APIToken{UserID: owner.ID, WorkspaceID: ws, Name: name, Role: role, TokenHash: hash,
			CreatedAt: time.Now().UTC(), ExpiresAt: &expires, Environments: scope}
	}
	hash := func(c string) string {
		return strings.Repeat(c, 64)
	}

	// Refused: an unknown or another workspace's environment, a repeat, a
	// role above the token's, and a role that is not operator or reader.
	for name, scope := range map[string][]domain.TokenEnvironment{
		"unknown":  {{Environment: "nope", Role: domain.RoleReader}},
		"foreign":  {{Environment: foreign.Name, Role: domain.RoleReader}},
		"repeat":   {{Environment: staging.Name, Role: domain.RoleReader}, {Environment: "TOK-STAGING", Role: domain.RoleReader}},
		"above":    {{Environment: staging.Name, Role: domain.RoleOperator}},
		"owner":    {{Environment: staging.Name, Role: domain.RoleOwner}},
		"bad role": {{Environment: staging.Name, Role: "root"}},
	} {
		if err := access.CreateAPIToken(ctx, newToken("bad-"+name, hash("a"), domain.RoleReader, scope...)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s scope: error = %v, want ErrInvalidInput", name, err)
		}
	}

	// An unscoped token reaches every environment, as before.
	plain := newToken("plain", hash("b"), domain.RoleOperator)
	if err := access.CreateAPIToken(ctx, plain); err != nil {
		t.Fatal(err)
	}
	principal, err := access.ResolveAPIToken(ctx, plain.TokenHash)
	if err != nil || principal.Scoped() || principal.TokenEnvironments != nil || !principal.SeesEnvironment(production.ID) {
		t.Fatalf("unscoped principal = %+v, %v", principal, err)
	}

	// A token that can only import keeps that, in the list as well.
	importer := newToken("importer", hash("9"), domain.RoleOperator)
	importer.Only = domain.TokenOnlyImport
	if err := access.CreateAPIToken(ctx, importer); err != nil {
		t.Fatal(err)
	}
	if limited, err := access.ResolveAPIToken(ctx, importer.TokenHash); err != nil || limited.TokenOnly != domain.TokenOnlyImport || principal.TokenOnly != "" {
		t.Fatalf("a token that can only import = %+v, %v; a plain one = %+v", limited, err, principal)
	}
	if stored, err := access.GetAPIToken(ctx, importer.ID, owner.ID, ws); err != nil || stored.Only != domain.TokenOnlyImport {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	if events := actionEvents(t, f, ws, domain.AuditAPITokenCreated); !slices.ContainsFunc(events, func(e domain.AuditEvent) bool { return e.Details["only"] == "import" }) {
		t.Errorf("no event says what the token is for: %+v", events)
	}

	// A scoped token: the role defaults to the token's, a listed role may be lower.
	before := len(auditEvents(t, f, ws))
	scoped := newToken("scoped", hash("c"), domain.RoleOperator,
		domain.TokenEnvironment{Environment: staging.Name}, domain.TokenEnvironment{Environment: production.Name, Role: domain.RoleReader})
	if err = access.CreateAPIToken(ctx, scoped); err != nil {
		t.Fatalf("create scoped: %v", err)
	}
	principal, err = access.ResolveAPIToken(ctx, scoped.TokenHash)
	if err != nil || !principal.Scoped() || principal.TokenEnvironments[staging.ID] != domain.RoleOperator ||
		principal.TokenEnvironments[production.ID] != domain.RoleReader || len(principal.TokenEnvironments) != 2 {
		t.Fatalf("scoped principal = %+v, %v", principal, err)
	}
	if principal.SeesEnvironment(foreign.ID) || principal.SeesEnvironment(0) || principal.AllowsIn(domain.PermissionRunsExecute, production.ID) ||
		!principal.AllowsIn(domain.PermissionRunsExecute, staging.ID) {
		t.Errorf("scoped token reach is wrong: %+v", principal.TokenEnvironments)
	}
	events := auditEvents(t, f, ws)
	last := events[len(events)-1]
	if len(events) != before+1 || last.Action != domain.AuditAPITokenCreated ||
		last.Details["environments"] != "tok-staging=operator,tok-production=reader" {
		t.Errorf("audit event = %+v", last)
	}
	listed, _, err := access.ListAPITokens(ctx, owner.ID, ws, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range listed {
		switch token.Name {
		case "scoped":
			if len(token.Environments) != 2 || token.Environments[0].Environment != "tok-production" || token.Environments[0].Role != domain.RoleReader {
				t.Errorf("listed scope = %+v", token.Environments)
			}
		case "plain":
			if len(token.Environments) != 0 {
				t.Errorf("plain token lists %+v", token.Environments)
			}
		}
	}

	// The creator is capped: a downgrade lowers the token's role in each environment.
	if err = f.stores.Users.UpdateWorkspaceMemberRole(ctx, ws, owner.ID, domain.RoleReader, 0); err == nil {
		principal, err = access.ResolveAPIToken(ctx, scoped.TokenHash)
		if err != nil || principal.TokenEnvironments[staging.ID] != domain.RoleReader {
			t.Errorf("after the creator became a reader: %+v, %v", principal.TokenEnvironments, err)
		}
		if err = f.stores.Users.SetMemberEnvironmentRole(ctx, ws, owner.ID, staging.ID, domain.RoleOperator); err != nil {
			t.Fatal(err)
		}
		principal, _ = access.ResolveAPIToken(ctx, scoped.TokenHash)
		if principal.TokenEnvironments[staging.ID] != domain.RoleOperator || principal.TokenEnvironments[production.ID] != domain.RoleReader {
			t.Errorf("with an environment role: %+v", principal.TokenEnvironments)
		}
	} else if !errors.Is(err, domain.ErrLastOwner) {
		t.Fatal(err)
	}

	// Deleting every listed environment must not widen the token: it stays
	// scoped and sees nothing.
	only := newToken("only-prod", hash("d"), domain.RoleReader, domain.TokenEnvironment{Environment: production.Name})
	if err = access.CreateAPIToken(ctx, only); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Environments.DeleteEnvironment(ctx, ws, production.ID); err != nil {
		t.Fatalf("delete environment: %v", err)
	}
	principal, err = access.ResolveAPIToken(ctx, only.TokenHash)
	if err != nil || !principal.Scoped() || len(principal.TokenEnvironments) != 0 || principal.SeesEnvironment(staging.ID) {
		t.Errorf("token after its only environment was deleted = %+v, %v; want scoped to nothing", principal, err)
	}
	// The stored token says so too: its empty list does not mean everywhere.
	for id, limited := range map[int]bool{only.ID: true, scoped.ID: true, plain.ID: false} {
		if stored, err := access.GetAPIToken(ctx, id, owner.ID, ws); err != nil || stored.EnvironmentScoped != limited {
			t.Errorf("stored token = %+v, %v; want limited %v", stored, err, limited)
		}
	}
}
