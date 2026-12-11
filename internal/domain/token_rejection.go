package domain

import "context"

// Reasons a presented credential is refused with 401 (24.1). They are audit
// detail, log, and metric values only; the response never carries them.
const (
	// TokenRejectedInvalid is a session token that does not verify: malformed,
	// badly signed, unknown key, or outside its signed times.
	TokenRejectedInvalid = "invalid"
	// TokenRejectedSessionEnded is a validly signed token whose session is
	// revoked, expired, or no longer backed by a membership.
	TokenRejectedSessionEnded = "session_ended"
	// TokenRejectedAPIUnknown is an API token that matches no stored token.
	TokenRejectedAPIUnknown = "api_token_unknown"
	TokenRejectedAPIRevoked = "api_token_revoked"
	TokenRejectedAPIExpired = "api_token_expired"
	// TokenRejectedAPIRefused is a stored, live API token that still does not
	// yield a usable principal.
	TokenRejectedAPIRefused = "api_token_refused"
	// TokenRejectedAPICookie is an API token sent as a cookie.
	TokenRejectedAPICookie = "api_token_cookie"
)

// RejectedToken is a refused credential that can be attributed to a
// workspace. It never carries the token or its hash.
type RejectedToken struct {
	WorkspaceID WorkspaceID
	UserID      int
	// APITokenID is set for an API token, Session (a prefix of the session
	// ID) for a session token.
	APITokenID int
	Session    string
	Reason     string
	// Network is the client's ClientKey; "" when unknown.
	Network string
	// Suppressed counts identical rejections dropped since the last event.
	Suppressed int
}

// TokenRejectionStore identifies and audits refused credentials.
type TokenRejectionStore interface {
	// IdentifyRejectedAPIToken returns the owner of a stored API token that
	// authentication refused, with Reason set; ErrAPITokenNotFound when no
	// token has this hash.
	IdentifyRejectedAPIToken(ctx context.Context, tokenHash string) (*RejectedToken, error)
	// RecordTokenRejection appends an auth.token_rejected event in its own
	// transaction. The actor comes from the context.
	RecordTokenRejection(ctx context.Context, rejected RejectedToken) error
}
