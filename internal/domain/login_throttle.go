package domain

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

// Login throttling (AUDIT S-09). Failures are counted in the database, so the
// limits hold across replicas: per account and client network together, per
// client network, and per account over all networks. Past a few failures a
// network must wait longer before each attempt on that account, while the
// account's owner signs in from another network. The limit over all networks
// bounds guesses spread over many; whoever reaches it keeps the owner waiting
// too, until the window ends.

// LoginThrottlePolicy sets the limits.
type LoginThrottlePolicy struct {
	// FreeFailures is how many failures one client network may have on one
	// account in Window before its attempts on it are delayed.
	FreeFailures int
	// BaseDelay is the first delay; each further failure doubles it, up to
	// MaxDelay.
	BaseDelay time.Duration
	MaxDelay  time.Duration
	// IPMaxFailures is how many failures one client network may have in
	// Window, across all accounts; past it the network waits until the
	// window ends.
	IPMaxFailures int
	// AccountMaxFailures is how many failures one account may have in Window,
	// over all networks; past it the account waits until the window ends.
	AccountMaxFailures int
	// Window is how long failures are remembered.
	Window time.Duration
}

// DefaultLoginThrottlePolicy: 5 free failures, then 1 s doubling to 15 min;
// 20 failures per network and 100 per account per 15 minutes.
func DefaultLoginThrottlePolicy() LoginThrottlePolicy {
	return LoginThrottlePolicy{FreeFailures: 5, BaseDelay: time.Second, MaxDelay: 15 * time.Minute, IPMaxFailures: 20, AccountMaxFailures: 100, Window: 15 * time.Minute}
}

// MaxLoginFailureWindow is the longest Window a policy may have. A failure
// older than that counts under no policy.
const MaxLoginFailureWindow = 24 * time.Hour

// Validate checks the policy's bounds.
func (p LoginThrottlePolicy) Validate() error {
	if p.FreeFailures < 1 || p.FreeFailures > 100 || p.BaseDelay <= 0 || p.MaxDelay < p.BaseDelay || p.MaxDelay > 24*time.Hour ||
		p.IPMaxFailures < 1 || p.IPMaxFailures > 10000 ||
		p.AccountMaxFailures < p.FreeFailures || p.AccountMaxFailures > 100000 || p.Window < time.Minute || p.Window > MaxLoginFailureWindow {
		return fmt.Errorf("%w: login throttle policy is out of bounds", ErrInvalidInput)
	}
	return nil
}

// AccountDelay is the wait after a network's failures-th failure on an
// account.
func (p LoginThrottlePolicy) AccountDelay(failures int) time.Duration {
	if failures <= p.FreeFailures {
		return 0
	}
	delay := p.BaseDelay
	for i := p.FreeFailures + 1; i < failures && delay < p.MaxDelay; i++ {
		delay *= 2
	}
	return min(delay, p.MaxDelay)
}

// ThrottledError reports a login refused because of earlier failures.
type ThrottledError struct{ RetryAfter time.Duration }

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("too many failed logins; retry after %s", e.RetryAfter.Round(time.Second))
}

// ErrLoginThrottled matches every *ThrottledError with errors.Is.
var ErrLoginThrottled = errors.New("login throttled")

// Is lets errors.Is(err, ErrLoginThrottled) match.
func (e *ThrottledError) Is(target error) bool { return target == ErrLoginThrottled }

// LoginFailure is one failed attempt to record.
type LoginFailure struct {
	// Account identifies the account: "user:ID" for an existing account,
	// "name:…" for one that does not exist (treated the same way).
	Account string
	// Network is the client's ClientKey; "" when unknown.
	Network string
	// WorkspaceID, when the account exists, receives the audit event when
	// the account first enters backoff; 0 for no audit.
	WorkspaceID WorkspaceID
	UserID      int
	// Reason is one of the LoginFailed constants; "" is a wrong password.
	Reason string
	// SignIn says that this was a sign-in, not a password asked again: the
	// person is told at their next one (PreviousSignIn).
	SignIn bool
}

// Why a sign-in failed, in audit events.
const (
	LoginFailedCredentials = "invalid_credentials" // #nosec G101 -- a reason, not a credential
	LoginFailedWrongCode   = "wrong_code"
)

// LoginThrottleStore counts failures, and the attempts still being checked.
type LoginThrottleStore interface {
	// AdmitLogin decides, before the password is checked, whether the network
	// may try the account now. A zero time admits the attempt, which then
	// counts against the limits until ReleaseLogin; otherwise it is the time
	// to try again. Attempts sent at once are admitted only as far as the
	// limits would allow if they all failed; past that, one at a time.
	AdmitLogin(ctx context.Context, account, network string, policy LoginThrottlePolicy, now time.Time) (time.Time, error)
	// ReleaseLogin ends an admitted attempt, after its failure was recorded or
	// its password was right. admittedAt is the time AdmitLogin was given.
	ReleaseLogin(ctx context.Context, account, network string, admittedAt time.Time) error
	// LoginBlockedUntil returns when the network may try the account again
	// (zero when it may now).
	LoginBlockedUntil(ctx context.Context, account, network string, now time.Time) (time.Time, error)
	// RecordLoginFailure counts a failure under policy and returns the
	// account's failure count in the window, over all networks.
	RecordLoginFailure(ctx context.Context, failure LoginFailure, policy LoginThrottlePolicy, now time.Time) (int, error)
	// ResetLoginFailures forgets the network's failures on the account after a
	// success. The account's count over all networks stays until its window
	// ends, so a success does not give other networks more guesses.
	ResetLoginFailures(ctx context.Context, account, network string) error
}

// ClientKey groups client addresses for limits: an IPv4 address as is, an
// IPv6 address by its /64 (one host usually owns a whole /64). An
// unparseable value is returned trimmed to 64 bytes.
func ClientKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		if len(ip) > 64 {
			return ip[:64]
		}
		return ip
	}
	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return addr.String()
	}
	return prefix.String()
}

// LoginFailurePruner removes failures that no longer count, for every account.
type LoginFailurePruner interface {
	// PruneLoginFailures deletes up to limit entries that are older than
	// MaxLoginFailureWindow and hold nobody back at now, and returns how many.
	// It passes over an entry that a sign-in is writing.
	PruneLoginFailures(ctx context.Context, now time.Time, limit int) (int, error)
}
