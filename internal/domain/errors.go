package domain

import (
	"errors"
	"fmt"
)

// Errors shared across services and adapters.
var (
	// ErrInvalidInput marks a request the caller must fix. Messages wrapping
	// it are safe to show to users.
	ErrInvalidInput         = errors.New("invalid input")
	ErrAuthenticationFailed = errors.New("ssh authentication rejected: invalid credentials")
	// ErrSSHExtraQuestion is a password login that the server does not finish
	// with the password alone.
	ErrSSHExtraQuestion  = fmt.Errorf("%w: the server asked for more than the password, such as a one-time code", ErrAuthenticationFailed)
	ErrConnectionTimeout = errors.New("network timeout reached while dialing target server")
	ErrConnectionRefused = errors.New("target machine actively refused the network connection")
	ErrNameNotResolved   = errors.New("the host name could not be resolved by DNS")
	ErrServiceBusy       = errors.New("service is at capacity")
	// ErrBusy is a change that kept colliding with other changes of the same
	// things. Nothing of it was stored.
	ErrBusy = errors.New("other changes of the same things were made at this moment; nothing was changed, try again")
	// ErrDatabaseUnavailable is a connection to the database that could not be
	// opened. The error it is wrapped with names the server: for the log only.
	ErrDatabaseUnavailable = errors.New("the database cannot be reached")
	// ErrDatabaseConnectionLost is an open connection that broke. Whether the
	// last statement, such as a commit, took effect is not known.
	ErrDatabaseConnectionLost = errors.New("the connection to the database broke")
	ErrTargetNotAllowed       = errors.New("target address is not permitted by the network policy")
	// ErrAuditAnchorStale refuses an audit prune while the external anchor is
	// behind (MACHINARCHY_AUDIT_ANCHOR_REQUIRED, ADR-063).
	ErrAuditAnchorStale = errors.New("the audit anchor is behind: wait for the sink to acknowledge the newest events, then retry")
)

// ErrHostKeyUnknown reports a host key that is not in the trusted list,
// with the fingerprint an operator can verify and pin.
type ErrHostKeyUnknown struct {
	Host        string
	Algorithm   string
	Fingerprint string
}

func (e *ErrHostKeyUnknown) Error() string {
	return fmt.Sprintf("untrusted host key matching %s presented from %s [Fingerprint: %s]", e.Algorithm, e.Host, e.Fingerprint)
}

// WeakPasswordError reports a password refused by the password policy. Its
// message is safe to show to the user; it also matches ErrInvalidInput.
type WeakPasswordError struct{ Message string }

func (e *WeakPasswordError) Error() string { return e.Message }

// Is makes a WeakPasswordError an ErrInvalidInput.
func (e *WeakPasswordError) Is(target error) bool { return target == ErrInvalidInput }
