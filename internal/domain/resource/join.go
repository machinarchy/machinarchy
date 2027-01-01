package resource

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// JoinToken lets a limited number of new servers in, and decides their
// environment, tags and access entry (ADR-129). Only the hash of its secret is
// stored.
type JoinToken struct {
	ID          string
	WorkspaceID domain.WorkspaceID
	JoinTokenSpec
	// Connector is the way in, that of the access entry when the token was
	// made: an SSH token lets in no agent, and an agent token nothing else.
	Connector ConnectorKind
	CreatedBy int
	// ProtectionConfirmed: the environment was protected when the token was
	// made, and the maker confirmed it.
	ProtectionConfirmed bool
	CreatedAt           time.Time
	ExpiresAt           time.Time
	RevokedAt           *time.Time
	// Hosts counts those that came in with the token and still exist.
	Hosts int
	// Refused counts the joins the token refused.
	Refused       int
	LastRefusedAt *time.Time
	Hash          string
}

// JoinTokenSpec is what an owner chooses for a join token.
type JoinTokenSpec struct {
	Name            string
	EnvironmentID   int
	Labels          map[string]string
	AccessProfileID ID
	// MaxHosts is how many of its hosts may exist at once.
	MaxHosts int
	// Lifetime is how long new servers get in; 0 means DefaultJoinTokenTTL.
	Lifetime time.Duration
	// ForgetAfter is how long a host that came in with the token may stay
	// silent before it is removed; 0 keeps every host.
	ForgetAfter time.Duration
}

// Usable reports whether new servers may still join with the token at now.
func (t JoinToken) Usable(now time.Time) bool {
	return t.RevokedAt == nil && now.Before(t.ExpiresAt)
}

// What an owner has to look at (ADR-129 §1): a group that grows would else
// have servers that nobody manages.
const (
	JoinTokenEndsSoon = "ends-soon"
	JoinTokenFull     = "full"
	JoinTokenRefused  = "refused"
	// joinTokenNotice is how long a refusal is said, and the earliest that the
	// end of a long-lived token is.
	joinTokenNotice = 7 * 24 * time.Hour
)

// Warnings are what an owner has to look at. A revoked token has none.
func (t JoinToken) Warnings(now time.Time) []string {
	if t.RevokedAt != nil {
		return nil
	}
	var warnings []string
	if t.Usable(now) {
		// In the last quarter of the token's own life: a token of one day
		// would else be ending from the moment it was made.
		if t.ExpiresAt.Sub(now) < min(t.ExpiresAt.Sub(t.CreatedAt)/4, joinTokenNotice) {
			warnings = append(warnings, JoinTokenEndsSoon)
		}
		if t.Hosts >= t.MaxHosts {
			warnings = append(warnings, JoinTokenFull)
		}
	}
	if t.LastRefusedAt != nil && now.Sub(*t.LastRefusedAt) < joinTokenNotice {
		warnings = append(warnings, JoinTokenRefused)
	}
	return warnings
}

// Join token limits.
const (
	DefaultJoinTokenTTL = 24 * time.Hour
	MinJoinTokenTTL     = time.Minute
	MaxJoinTokenTTL     = 90 * 24 * time.Hour
	MaxJoinTokenHosts   = 200
	MinForgetAfter      = time.Hour
	MaxForgetAfter      = 90 * 24 * time.Hour
	joinTokenPrefix     = "maj_"
)

// ErrJoinTokenNotFound reports a token that is not there or already revoked.
var ErrJoinTokenNotFound = errors.New("join token not found")

// ErrJoinRejected is the one answer for a token that is unknown, full, over or
// revoked, so that whoever guesses learns nothing.
var ErrJoinRejected = errors.New("this join token does not let the server in")

// joinConflict is a conflict that says only its own words: the server that
// joins prints them.
type joinConflict string

func (e joinConflict) Error() string { return string(e) }
func (joinConflict) Unwrap() error   { return ErrConflict }

// ErrJoinAddressTaken refuses, for now, an address whose host may give it up:
// it came with the same token and may be gone.
var ErrJoinAddressTaken error = joinConflict("the host that has the address of this server may still be there")

// ErrJoinAddressHeld and ErrJoinEntryUnusable refuse for as long as nobody
// acts, so whoever asks must not wait for another answer.
var (
	ErrJoinAddressHeld error = joinConflict("another host has the address of this server, or the host there was changed or has relationships; " +
		"an owner removes it first")
	ErrJoinEntryUnusable error = joinConflict("the access entry of this join token cannot be used any more; an owner makes a new token")
)

var joinTokenName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// NewJoinToken creates a token record and its secret. The secret is shown
// once; only its hash is stored.
func NewJoinToken(workspaceID domain.WorkspaceID, spec JoinTokenSpec, createdBy int, now time.Time) (string, JoinToken, error) {
	invalid := func(format string, args ...any) (string, JoinToken, error) {
		return "", JoinToken{}, fmt.Errorf("%w: "+format, append([]any{domain.ErrInvalidInput}, args...)...)
	}
	if !joinTokenName.MatchString(spec.Name) {
		return invalid("name must be at most 64 letters, digits, dots, hyphens and underscores")
	}
	if spec.MaxHosts < 1 || spec.MaxHosts > MaxJoinTokenHosts {
		return invalid("maxHosts must be 1 to %d", MaxJoinTokenHosts)
	}
	if spec.Lifetime == 0 {
		spec.Lifetime = DefaultJoinTokenTTL
	}
	if spec.Lifetime < MinJoinTokenTTL || spec.Lifetime > MaxJoinTokenTTL {
		return invalid("a join token lasts 1 minute to 90 days")
	}
	if spec.ForgetAfter != 0 && (spec.ForgetAfter < MinForgetAfter || spec.ForgetAfter > MaxForgetAfter) {
		return invalid("forget after is 1 hour to 90 days")
	}
	if err := domain.ValidateAddedLabelKeys(nil, spec.Labels); err != nil {
		return "", JoinToken{}, err
	}
	if err := domain.ValidateLabels(spec.Labels); err != nil {
		return "", JoinToken{}, err
	}
	spec.Labels = cloneLabels(spec.Labels)
	raw := make([]byte, 32+12)
	if _, err := rand.Read(raw); err != nil {
		return "", JoinToken{}, err
	}
	secret := joinTokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:32])
	now = now.UTC()
	return secret, JoinToken{ID: "join-" + hex.EncodeToString(raw[32:]), WorkspaceID: workspaceID, JoinTokenSpec: spec,
		CreatedBy: createdBy, CreatedAt: now, ExpiresAt: now.Add(spec.Lifetime), Hash: HashEnrollmentToken(secret)}, nil
}

// JoinServerName is the host name a joining server asks for.
func JoinServerName(name string) (string, error) {
	name = NormalizeHostname(name)
	if name == "" || !validHostname(name) {
		return "", fmt.Errorf("%w: name must be a DNS name of letters, digits, hyphens and dots", domain.ErrInvalidInput)
	}
	// Room for the ending of a name that is taken.
	return strings.TrimRight(name[:min(len(name), 248)], ".-"), nil
}

// HostKeyFingerprints are the fingerprints of the public SSH host key lines a
// joining server sends, in order and without repeats.
func HostKeyFingerprints(lines []string) ([]string, error) {
	invalid := fmt.Errorf("%w: hostKeys must be 1 to %d public SSH host keys, as in /etc/ssh/ssh_host_*_key.pub", domain.ErrInvalidInput, MaxTrustedHostKeys)
	if len(lines) == 0 || len(lines) > MaxTrustedHostKeys {
		return nil, invalid
	}
	prints := make([]string, 0, len(lines))
	for _, line := range lines {
		key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
		if err != nil || len(options) > 0 || len(rest) > 0 {
			return nil, invalid
		}
		if _, certificate := key.(*ssh.Certificate); certificate {
			return nil, invalid
		}
		prints = append(prints, ssh.FingerprintSHA256(key))
	}
	slices.Sort(prints)
	return slices.Compact(prints), nil
}

// HostAtAddress is a host whose endpoint names an address.
type HostAtAddress struct {
	ID       ID
	Revision uint64
	// TokenID is the join token it came in with, "" for any other host.
	TokenID string
	// HostKeys are the fingerprints it came in with.
	HostKeys []string
}

// JoinArrival is how a host came in with a join token.
type JoinArrival struct {
	// HostKeys are the fingerprints a server sent over SSH's way in.
	HostKeys []string
	// AgentID is the agent that joined, "" for a server reached over SSH.
	AgentID string
	// Address is where the request came from, "" when unknown.
	Address string
	// Replaced is the host whose place it took, if any.
	Replaced ID
}

// JoinTokenStore persists join tokens.
type JoinTokenStore interface {
	// CreateJoinToken stores a new token; ErrAlreadyExists when a usable one
	// has its name.
	CreateJoinToken(ctx context.Context, token JoinToken) error
	// ListJoinTokens returns one page of the tokens, newest first, and the
	// cursor of the next one, "" on the last.
	ListJoinTokens(ctx context.Context, workspaceID domain.WorkspaceID, cursor string, limit int) ([]JoinToken, string, error)
	RevokeJoinToken(ctx context.Context, workspaceID domain.WorkspaceID, id string, actorID int, now time.Time) error
	// FindJoinToken returns the token with the hash, ended and revoked ones
	// too; ErrJoinTokenNotFound when there is none.
	FindJoinToken(ctx context.Context, hash string) (*JoinToken, error)
	// LockJoinToken reads the token and, until the transaction ends, makes
	// other joins with it wait.
	LockJoinToken(ctx context.Context, id string) (*JoinToken, error)
	HostsAtAddress(ctx context.Context, workspaceID domain.WorkspaceID, address netip.Addr) ([]HostAtAddress, error)
	HostNameTaken(ctx context.Context, workspaceID domain.WorkspaceID, name string) (bool, error)
	// NoteJoinSilence records that a check made for a join got no answer from
	// the host, and returns since when the checks have got none. The time
	// starts again when the check before is older than gap.
	NoteJoinSilence(ctx context.Context, hostID ID, now time.Time, gap time.Duration) (time.Time, error)
	// HostHasRelationships reports whether a relationship names the host,
	// and, until the transaction ends, makes new ones wait.
	HostHasRelationships(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (bool, error)
	// ForgetJoinSilence records that the host answered.
	ForgetJoinSilence(ctx context.Context, hostID ID) error
	// AddJoinHost records that host came in with the token, and audits it.
	AddJoinHost(ctx context.Context, token JoinToken, host Host, arrival JoinArrival) error
	// TokenOfHost returns the ID of the join token the host came in with, ""
	// for any other host.
	TokenOfHost(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (string, error)
	// RecordJoinRefusal counts a join the token refused.
	RecordJoinRefusal(ctx context.Context, id string, now time.Time) error
}

// JoinedHost is a host that came in with a token that forgets the silent ones.
type JoinedHost struct {
	WorkspaceID domain.WorkspaceID
	HostID      ID
	TokenID     string
	TokenName   string
	ForgetAfter time.Duration
	// Unanswered is how long it was watched without an answer.
	Unanswered time.Duration
	// CheckedAt is when the watch last looked; nil before the first look.
	CheckedAt *time.Time
	// AgentSeenAt is when the host's agent last came in; nil without an agent.
	AgentSeenAt *time.Time
}

// JoinForgetStore keeps the watch over the hosts that may be forgotten.
type JoinForgetStore interface {
	// ListForgettableHosts returns one page, in the order of the host IDs.
	ListForgettableHosts(ctx context.Context, after ID, limit int) ([]JoinedHost, error)
	// RecordJoinHostCheck stores what a look found. It does nothing when
	// somebody else looked since host was read.
	RecordJoinHostCheck(ctx context.Context, host JoinedHost, unanswered time.Duration, now time.Time) error
	// AgentCameBack reports whether the host's agent has a live lease at now, or
	// came in after host was read. Inside a transaction it keeps the host and
	// the agent as they are until the end.
	AgentCameBack(ctx context.Context, host JoinedHost, now time.Time) (bool, error)
	// RecordForgottenHost audits why the host went.
	RecordForgottenHost(ctx context.Context, host JoinedHost, name string) error
}
