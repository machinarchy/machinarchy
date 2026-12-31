package domain

import (
	"context"
	"time"
)

// MemberGrant says that GrantedBy set up the account UserID: added it, invited
// it, gave out a new activation link or raised its workspace role, the last time at GrantedAt (ADR-122).
type MemberGrant struct {
	UserID int
	// Username is the name the account has now; a removed account may have been renamed.
	Username      string
	GrantedBy     int
	GrantedByName string
	GrantedAt     time.Time
}

// MemberGrantStore reads who set up which account. The writes are part of the
// changes themselves (UserStore, InvitationStore).
type MemberGrantStore interface {
	// ListMemberGrants returns every grant of the workspace made at since or
	// later, those of removed members too. It is never cut short: a missing
	// grant would let an approval through.
	ListMemberGrants(ctx context.Context, workspaceID WorkspaceID, since time.Time) ([]MemberGrant, error)
	// FirstAccountCreatedAt returns when the oldest account of the server was
	// created, removed accounts included. It fails when there is no account.
	FirstAccountCreatedAt(ctx context.Context) (time.Time, error)
	// CountOwners returns how many owners the workspace has now, and when an
	// owner last was removed or lost the role; the zero time is never.
	CountOwners(ctx context.Context, workspaceID WorkspaceID) (int, time.Time, error)
	// ListOwners returns the user IDs of the workspace's owners.
	ListOwners(ctx context.Context, workspaceID WorkspaceID) ([]int, error)
}
