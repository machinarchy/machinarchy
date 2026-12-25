package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

type bootstrapFakeUsers struct {
	domain.UserStore
	owners     int
	createErr  error
	created    []string
	hashes     []string
	promotedID int
	promoted   domain.Role
	promotedBy int
	actors     []domain.AuditActor
}

func (f *bootstrapFakeUsers) CountWorkspaceOwners(context.Context, domain.WorkspaceID) (int, error) {
	return f.owners, nil
}

func (f *bootstrapFakeUsers) CreateUser(ctx context.Context, username, _ string, hash string) (*domain.User, error) {
	actor, _ := domain.AuditActorFrom(ctx)
	f.actors = append(f.actors, actor)
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, username)
	f.hashes = append(f.hashes, hash)
	return &domain.User{ID: 42, Username: username, WorkspaceID: domain.DefaultWorkspaceID, Role: domain.RoleReader}, nil
}

func (f *bootstrapFakeUsers) UpdateWorkspaceMemberRole(ctx context.Context, workspaceID domain.WorkspaceID, userID int, role domain.Role, changedBy int) error {
	actor, _ := domain.AuditActorFrom(ctx)
	f.actors = append(f.actors, actor)
	if workspaceID != domain.DefaultWorkspaceID {
		return errors.New("unexpected workspace")
	}
	f.promotedID, f.promoted, f.promotedBy = userID, role, changedBy
	return nil
}

const bootstrapTestPassword = "correct horse battery"

func TestBootstrapOwnerCreatesAndPromotesWhenNoOwnerExists(t *testing.T) {
	t.Parallel()
	users := &bootstrapFakeUsers{}
	created, err := BootstrapOwner(context.Background(), users, " Admin ", "", bootstrapTestPassword)
	if err != nil || !created {
		t.Fatalf("BootstrapOwner() = %v, %v; want created", created, err)
	}
	if len(users.created) != 1 || users.created[0] != "admin" {
		t.Errorf("created users = %v, want normalized [admin]", users.created)
	}
	if users.promotedID != 42 || users.promoted != domain.RoleOwner || users.promotedBy != 0 {
		t.Errorf("promotion = user %d role %q by %d, want user 42 owner by nobody", users.promotedID, users.promoted, users.promotedBy)
	}
	if len(users.actors) != 2 {
		t.Fatalf("recorded %d store calls with an actor, want 2", len(users.actors))
	}
	for i, actor := range users.actors {
		if actor.Source != "bootstrap" || actor.Username != "bootstrap" {
			t.Errorf("store call %d actor = %+v; bootstrap changes must be attributed to the bootstrap process", i, actor)
		}
	}
	if users.hashes[0] == bootstrapTestPassword || bcrypt.CompareHashAndPassword([]byte(users.hashes[0]), []byte(bootstrapTestPassword)) != nil {
		t.Error("the password must be stored only as a valid bcrypt hash")
	}
}

func TestBootstrapOwnerIsNoOpWhenOwnerExists(t *testing.T) {
	t.Parallel()
	users := &bootstrapFakeUsers{owners: 1}
	created, err := BootstrapOwner(context.Background(), users, "admin", "", bootstrapTestPassword)
	if err != nil || created {
		t.Fatalf("BootstrapOwner() = %v, %v; want no-op", created, err)
	}
	if len(users.created) != 0 {
		t.Fatal("an existing owner must prevent creating another account")
	}
}

func TestBootstrapOwnerRejectsWeakInput(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ user, pass string }{
		"short password":    {"admin", "short"},
		"long password":     {"admin", string(make([]byte, 73))},
		"empty username":    {"  ", bootstrapTestPassword},
		"space in username": {"my admin", bootstrapTestPassword},
		"at in username":    {"admin@example.test", bootstrapTestPassword},
	} {
		t.Run(name, func(t *testing.T) {
			users := &bootstrapFakeUsers{}
			if _, err := BootstrapOwner(context.Background(), users, tc.user, "", tc.pass); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
			if len(users.created) != 0 {
				t.Fatal("no account may be created from invalid input")
			}
		})
	}
}

// An upgraded server whose owner exists must still start, even when its
// bootstrap username would not be accepted for a new account.
func TestBootstrapOwnerChecksUsernameOnlyWhenCreating(t *testing.T) {
	t.Parallel()
	users := &bootstrapFakeUsers{owners: 1}
	if created, err := BootstrapOwner(context.Background(), users, "old admin@example.test", "", bootstrapTestPassword); err != nil || created {
		t.Fatalf("BootstrapOwner() = %v, %v; want a no-op", created, err)
	}
}

func TestBootstrapOwnerExistingNonOwnerUsernameIsAnError(t *testing.T) {
	t.Parallel()
	users := &bootstrapFakeUsers{createErr: domain.ErrUserAlreadyExists}
	created, err := BootstrapOwner(context.Background(), users, "admin", "", bootstrapTestPassword)
	if err == nil || created {
		t.Fatalf("BootstrapOwner() = %v, %v; want an explicit error, not silent success", created, err)
	}
}

func TestBootstrapOwnerRefusesGuessablePasswords(t *testing.T) {
	t.Parallel()
	for name, password := range map[string]string{
		"common":       "123qweasdzxc",
		"sequence":     "123456789012",
		"has username": "my-admin-phrase-1",
	} {
		users := &bootstrapFakeUsers{}
		created, err := BootstrapOwner(context.Background(), users, "admin", "admin@example.test", password)
		var weak *domain.WeakPasswordError
		if created || !errors.As(err, &weak) || len(users.created) != 0 {
			t.Errorf("%s: created=%v err=%v users=%v", name, created, err, users.created)
		}
	}
}

func TestBootstrapOwnerSkipsPolicyWhenOwnerExists(t *testing.T) {
	t.Parallel()
	users := &bootstrapFakeUsers{owners: 1}
	created, err := BootstrapOwner(context.Background(), users, "admin", "admin@example.test", "123qweasdzxc")
	if created || err != nil {
		t.Fatalf("created=%v err=%v, want a quiet no-op", created, err)
	}
}
