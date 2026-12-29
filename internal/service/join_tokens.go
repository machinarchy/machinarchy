package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// JoinTokenService holds the use cases of join tokens (ADR-129).
type JoinTokenService struct {
	tokens       resource.JoinTokenStore // nil where joining is not wired
	profiles     resource.AccessProfileRepository
	scope        *inventoryScope
	secretReader SecretReferenceReader

	// What joining needs, beside the above.
	joinHosts      resource.HostStore
	inOneStep      func(ctx context.Context, what string, run func(context.Context) error) error
	joinPolicy     func() netpolicy.Policy
	throttle       domain.LoginThrottleStore
	throttlePolicy domain.LoginThrottlePolicy
}

// JoinTokenCreated is a new token. Token is its secret, shown only now;
// Username and PublicKey are the login the start script makes on a server.
type JoinTokenCreated struct {
	resource.JoinToken
	Token     string
	Username  string
	PublicKey string
}

// secretVersions lists the versions of a secret; the secret store does.
type secretVersions interface {
	Versions(ctx context.Context, actor domain.Principal, id string) ([]secrets.Version, error)
}

func (s *JoinTokenService) ready(principal domain.Principal) error {
	// A join token decides where a credential is used, like an access entry.
	if err := authorizeProfileOwner(principal); err != nil {
		return err
	}
	if s.tokens == nil {
		return errors.New("join tokens are unavailable")
	}
	return nil
}

// CreateJoinToken makes a token. A protected environment has to be confirmed
// by name (domain.WithConfirmedEnvironments).
func (s *JoinTokenService) CreateJoinToken(ctx context.Context, principal domain.Principal, spec resource.JoinTokenSpec) (*JoinTokenCreated, error) {
	if err := s.ready(principal); err != nil {
		return nil, err
	}
	environmentID, err := s.scope.resolveEnvironment(ctx, principal.WorkspaceID, spec.EnvironmentID)
	if err != nil {
		return nil, err
	}
	spec.EnvironmentID = environmentID
	secret, token, err := resource.NewJoinToken(principal.WorkspaceID, spec, principal.UserID, time.Now())
	if err != nil {
		return nil, err
	}
	login, publicKey, err := s.joinLogin(ctx, principal, spec.AccessProfileID)
	if err != nil {
		return nil, err
	}
	if err := s.scope.guardEnvironments(ctx, principal.WorkspaceID, environmentID); err != nil {
		return nil, err
	}
	if err := s.tokens.CreateJoinToken(ctx, token); err != nil {
		return nil, err
	}
	return &JoinTokenCreated{JoinToken: token, Token: secret, Username: login, PublicKey: publicKey}, nil
}

// joinLogin returns the user and public key a new server needs for the access
// entry. Only an SSH entry whose public key the server knows can be joined:
// the start script has to let that key in.
func (s *JoinTokenService) joinLogin(ctx context.Context, principal domain.Principal, id resource.ID) (string, string, error) {
	refuse := func(why string) (string, string, error) {
		return "", "", fmt.Errorf("%w: %s", domain.ErrInvalidInput, why)
	}
	const unknown = "there is no usable access entry with this ID"
	if id.Validate() != nil {
		return refuse(unknown)
	}
	profile, err := s.profiles.GetAccessProfile(ctx, principal.WorkspaceID, id)
	if errors.Is(err, resource.ErrAccessProfileNotFound) || err == nil && profile.DeletedAt != nil {
		return refuse(unknown)
	}
	if err != nil {
		return "", "", err
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, id, profile.CurrentRevision)
	if err != nil {
		return "", "", err
	}
	spec := revision.Spec
	switch {
	case spec.Connector == resource.ConnectorAgent:
		return refuse("joining through the agent is not built yet; choose an ssh access entry")
	case spec.Authentication != resource.AuthenticationPrivateKey:
		return refuse("the access entry needs a private key, not a password")
	case !spec.Enabled:
		return refuse("the access entry is disabled")
	}
	reader, ok := s.secretReader.(secretVersions)
	if !ok {
		return "", "", errors.New("join tokens need the secret store")
	}
	versions, err := reader.Versions(ctx, principal, spec.Credential.ID)
	if err != nil {
		return "", "", secretFailure(err)
	}
	line, _, err := secrets.PublicKeyOf(versions, spec.Credential.Version)
	if err != nil {
		return refuse("Machinarchy does not know the public key of this access entry; use one with a key it generated: machinarchy access create NAME --generate-key")
	}
	return spec.Username, line, nil
}

// ListJoinTokens returns one page of the tokens, newest first.
func (s *JoinTokenService) ListJoinTokens(ctx context.Context, principal domain.Principal, cursor string, limit int) ([]resource.JoinToken, string, error) {
	if err := s.ready(principal); err != nil {
		return nil, "", err
	}
	return s.tokens.ListJoinTokens(ctx, principal.WorkspaceID, cursor, limit)
}

// RevokeJoinToken ends a token; the hosts that are in stay.
func (s *JoinTokenService) RevokeJoinToken(ctx context.Context, principal domain.Principal, id string) error {
	if err := s.ready(principal); err != nil {
		return err
	}
	return s.tokens.RevokeJoinToken(ctx, principal.WorkspaceID, id, principal.UserID, time.Now().UTC())
}
