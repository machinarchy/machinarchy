package resource

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// JoinToken lets a limited number of new servers in, and decides their
// environment, tags and access entry (ADR-129). Only the hash of its secret is
// stored.
type JoinToken struct {
	ID          string
	WorkspaceID domain.WorkspaceID
	JoinTokenSpec
	CreatedBy int
	CreatedAt time.Time
	ExpiresAt time.Time
	RevokedAt *time.Time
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
}

// Usable reports whether new servers may still join with the token at now.
func (t JoinToken) Usable(now time.Time) bool {
	return t.RevokedAt == nil && now.Before(t.ExpiresAt)
}

// Join token limits.
const (
	DefaultJoinTokenTTL = 24 * time.Hour
	MinJoinTokenTTL     = time.Minute
	MaxJoinTokenTTL     = 90 * 24 * time.Hour
	MaxJoinTokenHosts   = 200
	joinTokenPrefix     = "maj_"
)

// ErrJoinTokenNotFound reports a token that is not there or already revoked.
var ErrJoinTokenNotFound = errors.New("join token not found")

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

// JoinTokenStore persists join tokens.
type JoinTokenStore interface {
	// CreateJoinToken stores a new token; ErrAlreadyExists when a usable one
	// has its name.
	CreateJoinToken(ctx context.Context, token JoinToken) error
	// ListJoinTokens returns one page of the tokens, newest first, and the
	// cursor of the next one, "" on the last.
	ListJoinTokens(ctx context.Context, workspaceID domain.WorkspaceID, cursor string, limit int) ([]JoinToken, string, error)
	RevokeJoinToken(ctx context.Context, workspaceID domain.WorkspaceID, id string, actorID int, now time.Time) error
}
