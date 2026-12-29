package domain

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 6238 as every authenticator app knows it; HMAC does not rest on collisions
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// The second factor of an account (ADR-123): a time-based code (RFC 6238) from
// an app on the person's device, and recovery codes for when the device is gone.

const (
	totpDigits    = 6
	totpPeriod    = 30 // seconds
	totpKeyBytes  = 20 // what RFC 4226 recommends
	totpIssuer    = "Machinarchy"
	recoveryBytes = 10 // 80 random bits, 16 characters
	recoveryChars = recoveryBytes * 8 / 5

	// RecoveryCodeCount is how many recovery codes a new second factor has.
	RecoveryCodeCount = 10
	// SecondFactorSetupTTL is how long a started setup waits for its first code.
	SecondFactorSetupTTL = 10 * time.Minute
	// MaxWrongCodes within WrongCodeWindow stop codes for the account until the
	// window ends. Recovery codes still work.
	MaxWrongCodes   = 10
	WrongCodeWindow = 24 * time.Hour
)

var (
	// ErrWrongCode refuses a code or recovery code. It does not say whether the
	// code was right once and is used up.
	ErrWrongCode = errors.New("the code is wrong or was already used; wait for the next one, and check that the clocks of your device and of the server are right")
	// ErrNoSecondFactor is an account without a second factor.
	ErrNoSecondFactor = errors.New("the account has no second factor")
	// ErrSecondFactorRequired asks for the code that the request did not have.
	ErrSecondFactorRequired = errors.New("a code from your authenticator app, or a recovery code, is needed")
	// ErrSecondFactorSetupExpired is a first code without a setup that waits for it.
	ErrSecondFactorSetupExpired = errors.New("the setup of the second factor has expired or was started again elsewhere; start it again")
	// ErrCodesStopped matches every *CodesStoppedError.
	ErrCodesStopped = errors.New("codes are stopped for the account")
)

// CodesStoppedError refuses every code after MaxWrongCodes wrong ones.
type CodesStoppedError struct{ RetryAfter time.Duration }

func (e *CodesStoppedError) Error() string {
	return fmt.Sprintf("too many wrong codes: codes from the authenticator app are refused for another %s; a recovery code still works for signing in",
		(e.RetryAfter + time.Minute - 1).Truncate(time.Minute))
}

// Is lets errors.Is(err, ErrCodesStopped) match.
func (e *CodesStoppedError) Is(target error) bool { return target == ErrCodesStopped }

// TOTPStep is the time step now falls in.
func TOTPStep(now time.Time) int64 { return now.Unix() / totpPeriod }

// TOTPCode is the code of key in a time step.
func TOTPCode(key []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step)) // #nosec G115 -- the bits are what is signed
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, value%1_000_000)
}

// MatchTOTP returns the time step code belongs to: the current one, the one
// before or the one after. The caller must refuse a step that is not after the
// last one used.
func MatchTOTP(key []byte, code string, now time.Time) (int64, bool) {
	if len(key) == 0 || len(code) != totpDigits {
		return 0, false
	}
	current, matched, found := TOTPStep(now), int64(0), false
	// All three are computed, whichever matches.
	for step := current - 1; step <= current+1; step++ {
		if subtle.ConstantTimeCompare([]byte(TOTPCode(key, step)), []byte(code)) == 1 {
			matched, found = step, true
		}
	}
	return matched, found
}

// NewTOTPKey returns a random key.
func NewTOTPKey() ([]byte, error) {
	key := make([]byte, totpKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate second factor key: %w", err)
	}
	return key, nil
}

var base32Text = base32.StdEncoding.WithPadding(base32.NoPadding)

// TOTPKeyText is key as a person types it into an app.
func TOTPKeyText(key []byte) string { return base32Text.EncodeToString(key) }

// TOTPKeyURI is what the QR code of a key holds.
func TOTPKeyURI(key []byte, username string) string {
	query := fmt.Sprintf("secret=%s&issuer=%s&algorithm=SHA1&digits=%d&period=%d", TOTPKeyText(key), totpIssuer, totpDigits, totpPeriod)
	return "otpauth://totp/" + totpIssuer + ":" + url.PathEscape(username) + "?" + query
}

// NewRecoveryCodes returns RecoveryCodeCount random codes, in groups of four.
func NewRecoveryCodes() ([]string, error) {
	codes := make([]string, RecoveryCodeCount)
	for i := range codes {
		raw := make([]byte, recoveryBytes)
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("generate recovery code: %w", err)
		}
		text := strings.ToLower(base32Text.EncodeToString(raw))
		codes[i] = text[:4] + "-" + text[4:8] + "-" + text[8:12] + "-" + text[12:]
	}
	return codes, nil
}

// SecondFactorCode is what a person typed: a code of the app, a recovery code,
// or neither (the zero value), which never matches.
type SecondFactorCode struct {
	TOTP string
	// RecoveryHash is how a recovery code is stored. A fast hash is enough: the
	// code has 80 random bits.
	RecoveryHash string
}

// ParseSecondFactorCode tells the two kinds apart. Spaces, dashes and upper
// case do not matter.
func ParseSecondFactorCode(text string) SecondFactorCode {
	if len(text) > 64 {
		return SecondFactorCode{}
	}
	text = strings.ToLower(strings.NewReplacer(" ", "", "-", "", "\t", "", "\n", "", "\r", "").Replace(text))
	switch {
	case len(text) == totpDigits && strings.Trim(text, "0123456789") == "":
		return SecondFactorCode{TOTP: text}
	case len(text) == recoveryChars && strings.Trim(text, "abcdefghijklmnopqrstuvwxyz234567") == "":
		sum := sha256.Sum256([]byte(text))
		return SecondFactorCode{RecoveryHash: hex.EncodeToString(sum[:])}
	}
	return SecondFactorCode{}
}

// SecondFactorState says what an account has. It holds no key and no code.
type SecondFactorState struct {
	Enabled bool `json:"enabled"`
	// Since is when it was set up.
	Since *time.Time `json:"since,omitempty"`
	// RecoveryCodesLeft is how many recovery codes are not used yet.
	RecoveryCodesLeft int `json:"recoveryCodesLeft"`
	// CodesStoppedUntil is set while codes are refused after too many wrong ones.
	CodesStoppedUntil *time.Time `json:"codesStoppedUntil,omitempty"`
}

// SecondFactorSetup is a new key that waits for its first code. Key is a secret
// and is shown once.
type SecondFactorSetup struct {
	Key       string
	URI       string
	ExpiresAt time.Time
}

// PendingSecondFactor is what the store keeps of a started setup.
type PendingSecondFactor struct {
	UserID      int
	WorkspaceID WorkspaceID
	// SessionID is the only session that can finish it.
	SessionID string
	Key       []byte
	// Replaces says that a code of the current second factor allowed this.
	Replaces  bool
	ExpiresAt time.Time
}

// SecondFactorUse says what a code was given for, in audit events.
type SecondFactorUse string

// Uses of a code.
const (
	SecondFactorForSignIn SecondFactorUse = "sign_in"
	SecondFactorForSetup  SecondFactorUse = "replace"
	SecondFactorForRemove SecondFactorUse = "remove"
	// The actions of ADR-123 §5 take a code of the app only.
	SecondFactorForWidening     SecondFactorUse = "widen_configuration"
	SecondFactorForOwner        SecondFactorUse = "make_owner"
	SecondFactorForMemberFactor SecondFactorUse = "remove_member_second_factor"
	SecondFactorForConfirm      SecondFactorUse = "confirm_held_change"
)

// Who removed a second factor, in audit events.
const (
	SecondFactorRemovedBySelf    = "self"
	SecondFactorRemovedByOwner   = "another_owner"
	SecondFactorRemovedByCommand = "server_command"
)

// SecondFactorRemoval ends an account's second factor.
type SecondFactorRemoval struct {
	WorkspaceID WorkspaceID
	UserID      int
	// By is one of the SecondFactorRemovedBy constants.
	By string
	// EndSessions also ends every session of the account.
	EndSessions bool
}

// SecondFactorStore keeps the keys, sealed, and the hashes of the recovery
// codes. Every method that changes something writes its audit event in the same
// transaction.
type SecondFactorStore interface {
	// GetSecondFactor returns the zero state for an account without one.
	GetSecondFactor(ctx context.Context, userID int, now time.Time) (SecondFactorState, error)
	// StartSecondFactor stores a setup in place of an earlier one.
	StartSecondFactor(ctx context.Context, pending PendingSecondFactor, now time.Time) error
	// ConfirmSecondFactor turns the setup of sessionID into the account's second
	// factor when code is right, and ends the account's other sessions. A wrong
	// code leaves the setup waiting; it returns ErrWrongCode, or
	// ErrSecondFactorSetupExpired without a setup.
	ConfirmSecondFactor(ctx context.Context, userID int, sessionID, code string, recoveryHashes []string, now time.Time) error
	// UseCode spends a code of the app. Codes sent at once are decided one after
	// another, on every replica, so each works once. It returns ErrWrongCode
	// with stopped set when this wrong code was the last one allowed, then a
	// *CodesStoppedError, or ErrNoSecondFactor.
	UseCode(ctx context.Context, userID int, code string, now time.Time) (stopped bool, err error)
	// UseRecoveryCode spends a recovery code and returns how many are left. It
	// returns ErrWrongCode for one that is unknown or used.
	UseRecoveryCode(ctx context.Context, userID int, hash string, use SecondFactorUse, now time.Time) (left int, err error)
	// RemoveSecondFactor returns ErrNoSecondFactor when there is none.
	RemoveSecondFactor(ctx context.Context, removal SecondFactorRemoval, now time.Time) error
}

// SecondFactorService lets a person manage their own second factor, and an
// owner remove that of somebody else. Only login sessions may use it.
type SecondFactorService interface {
	FreshCodes
	SecondFactor(ctx context.Context, principal Principal) (SecondFactorState, error)
	// StartSecondFactor needs the password and, to replace a second factor, a
	// code or a recovery code (ErrSecondFactorRequired without one).
	StartSecondFactor(ctx context.Context, principal Principal, password, code string) (*SecondFactorSetup, error)
	// ConfirmSecondFactor finishes the setup and returns the recovery codes,
	// which are shown once.
	ConfirmSecondFactor(ctx context.Context, principal Principal, code string) ([]string, error)
	RemoveSecondFactor(ctx context.Context, principal Principal, password, code string) error
	// RemoveMemberSecondFactor needs a fresh code (FreshCodes). It is for
	// another account than the caller's, and ends its sessions.
	RemoveMemberSecondFactor(ctx context.Context, principal Principal, userID int) error
}

// SecurityEvent is something about an account that its owner should hear of.
type SecurityEvent string

// Events a person is mailed about.
const (
	SecurityFactorSet          SecurityEvent = "second_factor_set"
	SecurityFactorReplaced     SecurityEvent = "second_factor_replaced"
	SecurityFactorRemoved      SecurityEvent = "second_factor_removed"
	SecurityFactorRemovedOwner SecurityEvent = "second_factor_removed_by_owner"
	SecurityFactorReset        SecurityEvent = "second_factor_reset"
	SecurityRecoveryCodeUsed   SecurityEvent = "recovery_code_used"
	SecurityCodesStopped       SecurityEvent = "codes_stopped"
	// SecurityPrepareConfirmed is root on hosts, confirmed by the only owner.
	SecurityPrepareConfirmed SecurityEvent = "prepare_confirmed"
)

// SecurityNotice is the content of a security mail. It never holds a key or a code.
type SecurityNotice struct {
	Event    SecurityEvent
	Username string
	// By is the other owner who did it, if any.
	By                string
	RecoveryCodesLeft int
	// Run and Hosts name a confirmed preparation.
	Run   string
	Hosts []string
	At    time.Time
}

// SecurityMailer tells a person what happened to their account.
type SecurityMailer interface {
	SendSecurityNotice(ctx context.Context, to string, notice SecurityNotice) error
}
