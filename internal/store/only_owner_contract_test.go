package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// exec runs one statement of a test.
func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	dialect := sqldialect.SQLite
	if f.engine == store.EnginePostgres {
		dialect = sqldialect.PostgreSQL
	}
	if _, err := f.stores.DB.ExecContext(context.Background(), dialect.Bind(query), args...); err != nil {
		t.Fatal(err)
	}
}

// memberIn adds an account with a role to the workspace.
func (f *fixture) memberIn(t *testing.T, workspaceID domain.WorkspaceID, role domain.Role) int {
	t.Helper()
	name := string(mustID(t))
	user, err := f.stores.Users.CreateUser(context.Background(), name, name+"@example.test", "h")
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `DELETE FROM workspace_memberships WHERE user_id = ?`, user.ID)
	f.exec(t, `INSERT INTO workspace_memberships (workspace_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`, workspaceID, user.ID, string(role), sqldialect.Time(time.Now()))
	return user.ID
}

// onlyOwner adds an owner who is the only one until the test ends.
func (f *fixture) onlyOwner(t *testing.T, workspaceID domain.WorkspaceID) int {
	t.Helper()
	f.exec(t, `UPDATE workspace_memberships SET role = 'operator' WHERE workspace_id = ? AND role = 'owner'`, workspaceID)
	f.exec(t, `UPDATE workspaces SET owner_lost_at = NULL WHERE id = ?`, workspaceID)
	return f.memberIn(t, workspaceID, domain.RoleOwner)
}

// onlyOwnerIsCounted checks that confirm, which stores a confirmation of owner at
// now, is refused whenever owner is not the only one who may confirm alone.
func (f *fixture) onlyOwnerIsCounted(t *testing.T, workspaceID domain.WorkspaceID, owner int, now time.Time, confirm func() error) {
	t.Helper()
	refused := func(why string) {
		t.Helper()
		if err := confirm(); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("%s: %v, want ErrConflict", why, err)
		}
	}
	other := f.memberIn(t, workspaceID, domain.RoleOwner)
	refused("beside another owner")
	f.exec(t, `UPDATE workspace_memberships SET role = 'operator' WHERE user_id = ?`, owner)
	refused("by somebody who is no owner")
	f.exec(t, `UPDATE workspace_memberships SET role = 'owner' WHERE user_id = ?`, owner)
	f.exec(t, `UPDATE workspace_memberships SET role = 'operator' WHERE user_id = ?`, other)
	f.exec(t, `UPDATE workspaces SET owner_lost_at = ? WHERE id = ?`, sqldialect.Time(now.Add(-domain.OnlyOwnerWait+time.Minute)), workspaceID)
	refused("a minute before 7 days are over")
	f.exec(t, `UPDATE workspaces SET owner_lost_at = ? WHERE id = ?`, sqldialect.Time(now.Add(-domain.OnlyOwnerWait)), workspaceID)
	if f.engine != store.EnginePostgres {
		return // SQLite has one writer
	}

	// A role change that is on its way is waited for, and counted.
	tx, err := f.stores.DB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := core.LockMembers(context.Background(), tx, sqldialect.PostgreSQL, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(context.Background(), `UPDATE workspace_memberships SET role = 'owner' WHERE user_id = $1`, other); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- confirm() }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait for a role change: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("after another owner came: %v, want ErrConflict", err)
	}
	f.exec(t, `UPDATE workspace_memberships SET role = 'operator' WHERE user_id = ?`, other)
}
