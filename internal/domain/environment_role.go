package domain

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// ErrEnvironmentRoleInvalid: an environment role must be operator or reader, and
// owners hold every role everywhere, so they take none (ADR-111 §2, §3).
var ErrEnvironmentRoleInvalid = errors.New("an environment role must be operator or reader, and an owner needs none")

// MemberEnvironmentRole is a member's role in one environment, on top of the
// workspace role (ADR-111).
type MemberEnvironmentRole struct {
	EnvironmentID int    `json:"environmentId"`
	Environment   string `json:"environment"`
	Role          Role   `json:"role" enums:"operator,reader"`
}

// ValidEnvironmentRole reports whether role can be set for one environment:
// operator or reader. The owner role is workspace-wide.
func ValidEnvironmentRole(role Role) bool {
	return role == RoleOperator || role == RoleReader
}

// HigherRole returns the more privileged of two roles. An invalid role loses to
// a valid one; two invalid roles give "".
func HigherRole(a, b Role) Role {
	rank := func(r Role) int {
		switch r {
		case RoleOwner:
			return 3
		case RoleOperator:
			return 2
		case RoleReader:
			return 1
		default:
			return 0
		}
	}
	if rank(b) > rank(a) {
		return b
	}
	if rank(a) == 0 {
		return ""
	}
	return a
}

// RoleInEnvironment is what a member may do in one environment: the higher of
// the workspace role and the member's environment role. An environment role
// never lowers the workspace role. environmentRoles is keyed by environment ID.
func RoleInEnvironment(workspaceRole Role, environmentRoles map[int]Role, environmentID int) Role {
	return HigherRole(workspaceRole, environmentRoles[environmentID])
}

// MemberEnvironmentRoleStore keeps member environment roles. Every method is
// scoped to one workspace.
type MemberEnvironmentRoleStore interface {
	// SetMemberEnvironmentRole sets or replaces a member's role in an
	// environment and records it in the audit trail. It returns ErrUserNotFound
	// when the user is not a member and ErrEnvironmentNotFound when the
	// environment is not in the workspace.
	SetMemberEnvironmentRole(ctx context.Context, workspaceID WorkspaceID, userID, environmentID int, role Role) error
	// ClearMemberEnvironmentRole removes a member's role in an environment and
	// records it. Clearing a role that is not set changes and records nothing.
	ClearMemberEnvironmentRole(ctx context.Context, workspaceID WorkspaceID, userID, environmentID int) error
	// MemberEnvironmentRoles returns a member's environment roles keyed by
	// environment ID: the input of RoleInEnvironment.
	MemberEnvironmentRoles(ctx context.Context, workspaceID WorkspaceID, userID int) (map[int]Role, error)
}

// ErrEnvironmentRoleMissing: the caller lacks the role a call needs in an
// environment it touches (answered 403, naming the environment).
var ErrEnvironmentRoleMissing = errors.New("permission denied in environment")

// EnvironmentRoleError names the environments in which the caller lacks the
// needed permission. A call touching several refuses as a whole (ADR-111 §4).
type EnvironmentRoleError struct {
	Names      []string
	Permission Permission
}

func (e *EnvironmentRoleError) Error() string {
	return ErrEnvironmentRoleMissing.Error() + ": " + strings.Join(e.Names, ", ")
}

// Is makes the error match ErrEnvironmentRoleMissing and ErrPermissionDenied.
func (e *EnvironmentRoleError) Is(target error) bool {
	return target == ErrEnvironmentRoleMissing || target == ErrPermissionDenied
}

// MissingEnvironments returns the IDs among environmentIDs, sorted and without
// repeats, in which the principal lacks permission. An ID of 0 (a host with no
// environment) is judged by the workspace role alone.
func (p Principal) MissingEnvironments(permission Permission, environmentIDs ...int) []int {
	var missing []int
	for _, id := range environmentIDs {
		if !p.AllowsIn(permission, id) && !slices.Contains(missing, id) {
			missing = append(missing, id)
		}
	}
	slices.Sort(missing)
	return missing
}
