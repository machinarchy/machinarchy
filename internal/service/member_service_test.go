package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type memberFakeUsers struct {
	domain.UserStore
	members     []domain.WorkspaceMember
	updateErr   error
	removeErr   error
	removeCalls int
	lastRemove  struct {
		workspaceID domain.WorkspaceID
		userID      int
	}
	updateCalls int
	envSets     [][3]any
	envClears   [][2]int
	envErr      error
	lastUpdate  struct {
		workspaceID domain.WorkspaceID
		userID      int
		role        domain.Role
		changedBy   int
	}
}

func (f *memberFakeUsers) ListWorkspaceMembers(_ context.Context, _ domain.WorkspaceID) ([]domain.WorkspaceMember, error) {
	out := make([]domain.WorkspaceMember, len(f.members))
	copy(out, f.members)
	return out, nil
}

func (f *memberFakeUsers) UpdateWorkspaceMemberRole(_ context.Context, workspaceID domain.WorkspaceID, userID int, role domain.Role, changedBy int) error {
	f.updateCalls++
	f.lastUpdate.workspaceID, f.lastUpdate.userID, f.lastUpdate.role = workspaceID, userID, role
	f.lastUpdate.changedBy = changedBy
	return f.updateErr
}

func (f *memberFakeUsers) RemoveWorkspaceMember(_ context.Context, workspaceID domain.WorkspaceID, userID int) error {
	f.removeCalls++
	f.lastRemove.workspaceID, f.lastRemove.userID = workspaceID, userID
	return f.removeErr
}

func (f *memberFakeUsers) SetMemberEnvironmentRole(_ context.Context, _ domain.WorkspaceID, userID, environmentID int, role domain.Role) error {
	f.envSets = append(f.envSets, [3]any{userID, environmentID, role})
	return f.envErr
}

func (f *memberFakeUsers) ClearMemberEnvironmentRole(_ context.Context, _ domain.WorkspaceID, userID, environmentID int) error {
	f.envClears = append(f.envClears, [2]int{userID, environmentID})
	return f.envErr
}

func newMemberFake() *memberFakeUsers {
	return &memberFakeUsers{members: []domain.WorkspaceMember{
		{UserID: 1, Username: "owner", Role: domain.RoleOwner},
		{UserID: 2, Username: "reader", Role: domain.RoleReader},
	}}
}

func ownerPrincipal() domain.Principal {
	return domain.Principal{UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner, Username: "owner"}
}

func TestMemberServiceRequiresAHumanOwner(t *testing.T) {
	t.Parallel()
	denied := map[string]domain.Principal{
		"operator":     {UserID: 3, WorkspaceID: 7, Role: domain.RoleOperator},
		"reader":       {UserID: 2, WorkspaceID: 7, Role: domain.RoleReader},
		"api token":    {UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner, APITokenID: 9},
		"no user":      {WorkspaceID: 7, Role: domain.RoleOwner},
		"no workspace": {UserID: 1, Role: domain.RoleOwner},
		"no role":      {UserID: 1, WorkspaceID: 7},
	}
	for name, principal := range denied {
		t.Run(name, func(t *testing.T) {
			users := newMemberFake()
			svc, err := NewMemberService(users, &freshFake{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.List(context.Background(), principal); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("List() error = %v, want ErrPermissionDenied", err)
			}
			if _, err := svc.SetRole(context.Background(), principal, 2, domain.RoleOperator); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("SetRole() error = %v, want ErrPermissionDenied", err)
			}
			if users.updateCalls != 0 {
				t.Error("a denied caller must never reach the store")
			}
		})
	}
}

func TestMemberServiceSetRole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("promotes within the caller's workspace", func(t *testing.T) {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		member, err := svc.SetRole(ctx, ownerPrincipal(), 2, domain.RoleOperator)
		if err != nil {
			t.Fatalf("SetRole() error = %v", err)
		}
		if member.UserID != 2 || member.Role != domain.RoleOperator {
			t.Errorf("member = %+v", member)
		}
		if users.lastUpdate.workspaceID != 7 || users.lastUpdate.userID != 2 || users.lastUpdate.role != domain.RoleOperator {
			t.Errorf("store call = %+v; the workspace must come from the principal", users.lastUpdate)
		}
		if users.lastUpdate.changedBy != ownerPrincipal().UserID {
			t.Errorf("changed by %d, want the caller %d", users.lastUpdate.changedBy, ownerPrincipal().UserID)
		}
	})

	t.Run("unchanged role is a no-op", func(t *testing.T) {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		member, err := svc.SetRole(ctx, ownerPrincipal(), 2, domain.RoleReader)
		if err != nil || member.Role != domain.RoleReader {
			t.Fatalf("SetRole() = %+v, %v", member, err)
		}
		if users.updateCalls != 0 {
			t.Error("an unchanged role must not write")
		}
	})

	t.Run("unknown user", func(t *testing.T) {
		svc, _ := NewMemberService(newMemberFake(), &freshFake{})
		if _, err := svc.SetRole(ctx, ownerPrincipal(), 99, domain.RoleOperator); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("error = %v, want ErrUserNotFound", err)
		}
	})

	t.Run("invalid input", func(t *testing.T) {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		for _, role := range []domain.Role{"", "admin", "OWNER"} {
			if _, err := svc.SetRole(ctx, ownerPrincipal(), 2, role); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("role %q error = %v, want ErrInvalidInput", role, err)
			}
		}
		if _, err := svc.SetRole(ctx, ownerPrincipal(), 0, domain.RoleReader); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("user ID 0 error = %v, want ErrInvalidInput", err)
		}
		if users.updateCalls != 0 {
			t.Error("invalid input must not reach the store")
		}
	})

	t.Run("last owner protection comes from the store", func(t *testing.T) {
		users := newMemberFake()
		users.updateErr = domain.ErrLastOwner
		svc, _ := NewMemberService(users, &freshFake{})
		if _, err := svc.SetRole(ctx, ownerPrincipal(), 1, domain.RoleReader); !errors.Is(err, domain.ErrLastOwner) {
			t.Errorf("error = %v, want ErrLastOwner", err)
		}
	})
}

func TestMemberServiceListUsesCallerWorkspace(t *testing.T) {
	t.Parallel()
	svc, _ := NewMemberService(newMemberFake(), &freshFake{})
	members, err := svc.List(context.Background(), ownerPrincipal())
	if err != nil || len(members) != 2 {
		t.Fatalf("List() = %v, %v", members, err)
	}
}

func TestMemberServiceRemove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	for name, principal := range map[string]domain.Principal{
		"operator":  {UserID: 3, WorkspaceID: 7, Role: domain.RoleOperator},
		"api token": {UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner, APITokenID: 9},
	} {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		if err := svc.Remove(ctx, principal, 2); !errors.Is(err, domain.ErrPermissionDenied) || users.removeCalls != 0 {
			t.Errorf("%s: err = %v, store calls = %d; want denied and no store call", name, err, users.removeCalls)
		}
	}

	t.Run("removes within the caller's workspace", func(t *testing.T) {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		if err := svc.Remove(ctx, ownerPrincipal(), 2); err != nil {
			t.Fatal(err)
		}
		if users.lastRemove.workspaceID != 7 || users.lastRemove.userID != 2 {
			t.Errorf("store got %+v, want workspace 7 user 2", users.lastRemove)
		}
	})
	t.Run("an owner may remove themselves; the store keeps the last owner", func(t *testing.T) {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		if err := svc.Remove(ctx, ownerPrincipal(), 1); err != nil || users.lastRemove.userID != 1 {
			t.Fatalf("self-removal err = %v, store user = %d; want it passed to the store", err, users.lastRemove.userID)
		}
		users.removeErr = domain.ErrLastOwner
		if err := svc.Remove(ctx, ownerPrincipal(), 1); !errors.Is(err, domain.ErrLastOwner) {
			t.Errorf("err = %v, want ErrLastOwner", err)
		}
	})
	t.Run("rejects a non-positive id before the store", func(t *testing.T) {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{})
		if err := svc.Remove(ctx, ownerPrincipal(), 0); !errors.Is(err, domain.ErrInvalidInput) || users.removeCalls != 0 {
			t.Errorf("err = %v, calls = %d; want ErrInvalidInput and no store call", err, users.removeCalls)
		}
	})
	t.Run("passes not-found through", func(t *testing.T) {
		users := newMemberFake()
		users.removeErr = domain.ErrUserNotFound
		svc, _ := NewMemberService(users, &freshFake{})
		if err := svc.Remove(ctx, ownerPrincipal(), 99); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("err = %v, want ErrUserNotFound", err)
		}
	})
}

func TestSetEnvironmentRole(t *testing.T) {
	t.Parallel()
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	svc := func(f *memberFakeUsers) domain.MemberService {
		s, err := NewMemberService(f, &freshFake{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ctx := context.Background()

	f := newMemberFake()
	if _, err := svc(f).SetEnvironmentRole(ctx, owner, 2, 9, domain.RoleOperator); err != nil || len(f.envSets) != 1 {
		t.Fatalf("set for a reader: err = %v, sets = %v", err, f.envSets)
	}
	for name, call := range map[string]func(domain.MemberService) error{
		"owner target": func(s domain.MemberService) error {
			_, err := s.SetEnvironmentRole(ctx, owner, 1, 9, domain.RoleOperator)
			return err
		},
		"owner role": func(s domain.MemberService) error {
			_, err := s.SetEnvironmentRole(ctx, owner, 2, 9, domain.RoleOwner)
			return err
		},
		"bad role": func(s domain.MemberService) error {
			_, err := s.SetEnvironmentRole(ctx, owner, 2, 9, "root")
			return err
		},
	} {
		g := newMemberFake()
		if err := call(svc(g)); !errors.Is(err, domain.ErrEnvironmentRoleInvalid) || len(g.envSets) != 0 {
			t.Errorf("%s: err = %v, sets = %d; want ErrEnvironmentRoleInvalid and no write", name, err, len(g.envSets))
		}
	}
	g := newMemberFake()
	if _, err := svc(g).SetEnvironmentRole(ctx, owner, 99, 9, domain.RoleReader); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("unknown member: err = %v", err)
	}
	operator := domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator}
	token := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 4}
	for name, p := range map[string]domain.Principal{"operator": operator, "api token": token} {
		h := newMemberFake()
		if _, err := svc(h).SetEnvironmentRole(ctx, p, 2, 9, domain.RoleOperator); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s set: err = %v, want ErrPermissionDenied", name, err)
		}
		if _, err := svc(h).ClearEnvironmentRole(ctx, p, 2, 9); !errors.Is(err, domain.ErrPermissionDenied) || len(h.envSets)+len(h.envClears) != 0 {
			t.Errorf("%s clear: err = %v, want ErrPermissionDenied and no write", name, err)
		}
	}
	k := newMemberFake()
	if _, err := svc(k).ClearEnvironmentRole(ctx, owner, 2, 9); err != nil || len(k.envClears) != 1 {
		t.Errorf("clear: err = %v, clears = %v", err, k.envClears)
	}
}

// freshFake stands in for the check of fresh codes.
type freshFake struct {
	err  error
	uses []domain.SecondFactorUse
	// meanwhile happens while a code is checked.
	meanwhile func()
}

func (f *freshFake) SpendFreshCode(_ context.Context, _ domain.Principal, use domain.SecondFactorUse) error {
	f.uses = append(f.uses, use)
	if f.meanwhile != nil {
		f.meanwhile()
	}
	return f.err
}

func TestMakingAnOwnerNeedsAFreshCode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, refusal := range map[string]error{
		"no code": domain.ErrFreshCodeRequired, "a wrong code": domain.ErrWrongCode, "no second factor": domain.ErrFreshCodeNeedsFactor,
	} {
		users := newMemberFake()
		svc, _ := NewMemberService(users, &freshFake{err: refusal})
		if _, err := svc.SetRole(ctx, ownerPrincipal(), 2, domain.RoleOwner); !errors.Is(err, refusal) || users.updateCalls != 0 {
			t.Errorf("%s: error = %v and %d changes, want %v and none", name, err, users.updateCalls, refusal)
		}
	}
	users := newMemberFake()
	svc, _ := NewMemberService(users, nil)
	if _, err := svc.SetRole(ctx, ownerPrincipal(), 2, domain.RoleOwner); !errors.Is(err, domain.ErrFreshCodeRequired) || users.updateCalls != 0 {
		t.Errorf("without a check of codes: error = %v and %d changes, want a refusal", err, users.updateCalls)
	}

	fresh := &freshFake{}
	svc, _ = NewMemberService(users, fresh)
	if _, err := svc.SetRole(ctx, ownerPrincipal(), 99, domain.RoleOwner); !errors.Is(err, domain.ErrUserNotFound) || len(fresh.uses) != 0 {
		t.Errorf("nobody to change: error = %v, codes used %v; want no code used up", err, fresh.uses)
	}
	if _, err := svc.SetRole(ctx, ownerPrincipal(), 2, domain.RoleOwner); err != nil || users.updateCalls != 1 || len(fresh.uses) != 1 {
		t.Errorf("with a code: error = %v, %d changes, codes %v", err, users.updateCalls, fresh.uses)
	}
	// Taking the role away asks for none.
	if _, err := svc.SetRole(ctx, ownerPrincipal(), 2, domain.RoleOperator); err != nil || len(fresh.uses) != 1 {
		t.Errorf("another role: error = %v, codes %v", err, fresh.uses)
	}
}
