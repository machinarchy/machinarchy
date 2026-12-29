package domain

import (
	"context"
	"errors"
)

// Refusals of an action that needs a fresh code (ADR-123 §5). Nothing has
// happened when one of them is returned.
var (
	// ErrFreshCodeRequired asks for the code that the request did not have.
	ErrFreshCodeRequired = errors.New("this needs a fresh code from your authenticator app; nothing has changed yet")
	// ErrFreshCodeNeedsFactor is an owner who has nothing that shows codes.
	ErrFreshCodeNeedsFactor = errors.New("this needs a fresh code from an authenticator app, and your account has no second factor; set one up in the web UI under Two-factor sign-in in your account menu, then try again; nothing has changed")
	// ErrRecoveryCodeNotFresh refuses a recovery code. It is not used up.
	ErrRecoveryCodeNotFresh = errors.New("a recovery code only signs you in; this needs a code from your authenticator app; nothing has changed")
)

// FreshCodes checks the fresh code of a request.
type FreshCodes interface {
	// SpendFreshCode uses up the code in ctx (WithFreshCode) for one action of
	// principal. Call it last before the change: a used code is gone.
	SpendFreshCode(ctx context.Context, principal Principal, use SecondFactorUse) error
}

// ConfirmationNotices tells the only owner what they have just confirmed
// alone, where the change gives root (ADR-133 §6). It never fails the request.
type ConfirmationNotices interface {
	TellPrepareConfirmed(ctx context.Context, principal Principal, run string, hosts []string)
}

type freshCodeKey struct{}

// WithFreshCode keeps the code that came with a request.
func WithFreshCode(ctx context.Context, code string) context.Context {
	return context.WithValue(ctx, freshCodeKey{}, code)
}

// FreshCodeFrom returns the code of the request, or "".
func FreshCodeFrom(ctx context.Context) string {
	code, _ := ctx.Value(freshCodeKey{}).(string)
	return code
}
