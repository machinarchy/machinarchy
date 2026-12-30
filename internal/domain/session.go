package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Server-side login sessions (AUDIT S-08). Every login creates a session row;
// the session JWT carries its ID ("sid"), and each request checks that the
// session is still active. Logout, "log out everywhere" and a password change
// revoke sessions, which ends them at once instead of at token expiry.

// ErrSessionNotFound reports a session that does not exist, is revoked or has
// expired, or belongs to someone else.
var ErrSessionNotFound = errors.New("session not found")

// MaxActiveSessionsPerUser bounds a user's active sessions; a new login past
// it revokes the oldest one.
const MaxActiveSessionsPerUser = 50

// Session is one login.
type Session struct {
	ID          string      `json:"id"`
	UserID      int         `json:"-"`
	WorkspaceID WorkspaceID `json:"-"`
	CreatedAt   time.Time   `json:"createdAt"`
	ExpiresAt   time.Time   `json:"expiresAt"`
	UserAgent   string      `json:"userAgent,omitempty"`
	ClientIP    string      `json:"clientIp,omitempty"`
	// Client is UserAgent in words (ClientName), set when sessions are listed.
	Client string `json:"client,omitempty"`
	// Current marks the session the request was made with.
	Current bool `json:"current"`
}

// PreviousSignIn is the sign-in before this one, told to the person who has
// just signed in, so that they notice one that was not theirs.
type PreviousSignIn struct {
	At time.Time `json:"at"`
	// Client is what it was made with, in words (ClientName).
	Client   string `json:"client"`
	ClientIP string `json:"clientIp,omitempty"`
	// FailedTries counts the sign-ins since then that were refused for a wrong
	// password or code. One that had to wait was not checked and is not counted.
	FailedTries int `json:"failedTries"`
}

// Session revocation reasons, recorded with the session and in audit events.
const (
	SessionRevokedLogout          = "logout"
	SessionRevokedByUser          = "revoked"
	SessionRevokedAll             = "logout_everywhere"
	SessionRevokedPasswordChanged = "password_changed"
	SessionRevokedLimit           = "session_limit"
	// SessionRevokedSecondFactor: a second factor was set up, or taken away by
	// somebody else.
	SessionRevokedSecondFactor = "second_factor"
)

// SessionStore persists sessions.
type SessionStore interface {
	// CreateSession stores a new active session. Past
	// MaxActiveSessionsPerUser it revokes the user's oldest active session. It
	// returns the user's sign-in before this one, nil when none is known, and
	// starts counting failed tries anew.
	CreateSession(ctx context.Context, session Session) (*PreviousSignIn, error)
	// GetSessionRole returns the user's workspace role if the session is
	// active and belongs to that user and workspace; ErrSessionNotFound
	// otherwise. It is the per-request check.
	GetSessionRole(ctx context.Context, sessionID string, userID int, workspaceID WorkspaceID, now time.Time) (Role, error)
	// ListSessions returns a user's active sessions, newest first.
	ListSessions(ctx context.Context, userID int, now time.Time) ([]Session, error)
	// RevokeSession ends one of the user's active sessions (audited).
	RevokeSession(ctx context.Context, sessionID string, userID int, reason string, now time.Time) error
	// RevokeUserSessions ends all of the user's active sessions (audited)
	// and returns how many.
	RevokeUserSessions(ctx context.Context, userID int, reason string, now time.Time) (int, error)
	// ChangePassword stores a new password hash and revokes every active
	// session of the user in one transaction (audited). With revokeTokens it
	// revokes the user's live API tokens in the same transaction.
	ChangePassword(ctx context.Context, userID int, passwordHash string, revokeTokens bool, now time.Time) (PasswordChange, error)
}

// PasswordChange reports what a password change ended and what it left.
type PasswordChange struct {
	RevokedSessions int
	RevokedTokens   int
	// LiveTokens is how many of the user's API tokens still work.
	LiveTokens int
}

// SessionPruner removes login sessions that ended long ago, for every user.
// The store implements it next to SessionStore.
type SessionPruner interface {
	// PruneSessions deletes up to limit sessions that expired, or were
	// revoked, before cutoff, and returns how many it deleted.
	PruneSessions(ctx context.Context, cutoff time.Time, limit int) (int, error)
}

// SessionHistory is how long ended sessions are kept (for the session list
// and audit trail) before they are deleted.
const SessionHistory = 7 * 24 * time.Hour

// NewSessionID returns 128 random bits, hex encoded.
func NewSessionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate session ID: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// ValidSessionID reports whether id has the NewSessionID shape.
func ValidSessionID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
