package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
	joinCheck      HostChecker
	identities     ScheduleIdentities
	joinHosts      resource.HostStore
	inOneStep      func(ctx context.Context, what string, run func(context.Context) error) error
	joinPolicy     func() netpolicy.Policy
	throttle       domain.LoginThrottleStore
	throttlePolicy domain.LoginThrottlePolicy

	// What says which work reaches the servers of a token.
	targets     *targetResolver
	assignments resource.ConfigurationRepository
	timetables  resource.ScheduleRepository
}

// JoinTokenCreated is a new token. Token is its secret, shown only now;
// Username and PublicKey are the login the start script makes on a server, ""
// for a token of an agent entry.
type JoinTokenCreated struct {
	resource.JoinToken
	Token     string
	Username  string
	PublicKey string
	// Reaches are the assignments and schedules that select the token's
	// environment and tags.
	Reaches []JoinReach
}

// JoinReach is an assignment or an enabled schedule that the servers of a token
// will get. Hosts is how many it matches now, MaxTargets how many it allows.
type JoinReach struct {
	Kind       string
	Name       string
	Hosts      int
	MaxTargets int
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
	connector, login, publicKey, err := s.joinLogin(ctx, principal, spec.AccessProfileID)
	if err != nil {
		return nil, err
	}
	token.Connector = connector
	if err := s.scope.guardEnvironments(ctx, principal.WorkspaceID, environmentID); err != nil {
		return nil, err
	}
	if token.ProtectionConfirmed, err = s.scope.isProtected(ctx, principal.WorkspaceID, environmentID); err != nil {
		return nil, err
	}
	if err := s.tokens.CreateJoinToken(ctx, token); err != nil {
		return nil, err
	}
	created := &JoinTokenCreated{JoinToken: token, Token: secret, Username: login, PublicKey: publicKey}
	// The token is made: its secret must not be lost for a failure here.
	if created.Reaches, err = s.reaches(ctx, token); err != nil {
		slog.Warn("work out what a join token reaches", "token", token.ID, "error", err)
	}
	return created, nil
}

// reaches lists the assignments and enabled schedules whose rule selects a new
// server of the token. A rule that picks by name or by facts cannot tell yet.
func (s *JoinTokenService) reaches(ctx context.Context, token resource.JoinToken) ([]JoinReach, error) {
	environments, err := s.targets.environmentNames(ctx, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, err
	}
	server := []resource.Host{{Metadata: resource.HostMetadata{ID: id, WorkspaceID: token.WorkspaceID,
		EnvironmentID: token.EnvironmentID, Labels: token.Labels}, Spec: resource.HostSpec{AccessProfileID: token.AccessProfileID}}}
	var reaches []JoinReach
	add := func(kind, name string, rule domain.TargetRule, maxTargets int) error {
		match, err := s.targets.resolveAmong(ctx, token.WorkspaceID, rule, server, environments)
		if err != nil || len(match.Matched) == 0 {
			// A rule that does not resolve reaches nobody.
			return nil //nolint:nilerr // see above
		}
		current, err := s.targets.resolveTargets(ctx, token.WorkspaceID, rule)
		if err != nil {
			return err
		}
		reaches = append(reaches, JoinReach{Kind: kind, Name: name, Hosts: len(current.Matched), MaxTargets: maxTargets})
		return nil
	}
	if err := s.eachAssignmentRule(ctx, token.WorkspaceID, add); err != nil {
		return nil, err
	}
	if err := s.eachScheduleRule(ctx, token.WorkspaceID, add); err != nil {
		return nil, err
	}
	slices.SortFunc(reaches, func(a, b JoinReach) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return reaches, nil
}

// ruleVisitor is told of one rule that acts on hosts.
type ruleVisitor func(kind, name string, rule domain.TargetRule, maxTargets int) error

func (s *JoinTokenService) eachAssignmentRule(ctx context.Context, workspaceID domain.WorkspaceID, visit ruleVisitor) error {
	for after := resource.ID(""); ; {
		page, err := s.assignments.ListConfigAssignments(ctx, workspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for _, a := range page {
			if err := visit("assignment", a.Name, a.Targets, a.MaxTargets); err != nil {
				return err
			}
			after = a.ID
		}
		if len(page) < resource.MaxPageSize {
			return nil
		}
	}
}

func (s *JoinTokenService) eachScheduleRule(ctx context.Context, workspaceID domain.WorkspaceID, visit ruleVisitor) error {
	for after := resource.ID(""); ; {
		page, err := s.timetables.ListSchedules(ctx, workspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for _, schedule := range page {
			after = schedule.ID
			if !schedule.Enabled || schedule.Spec.Targets == nil {
				continue
			}
			if err := visit("schedule", schedule.Name, *schedule.Spec.Targets, schedule.Spec.MaxTargets); err != nil {
				return err
			}
		}
		if len(page) < resource.MaxPageSize {
			return nil
		}
	}
}

// joinLogin returns the way in of the access entry and, for SSH, the user and
// public key a new server needs. Of the SSH entries only one whose public key
// the server knows can be joined: the start script has to let that key in. An
// agent brings its own key.
func (s *JoinTokenService) joinLogin(ctx context.Context, principal domain.Principal, id resource.ID) (resource.ConnectorKind, string, string, error) {
	refuse := func(why string) (resource.ConnectorKind, string, string, error) {
		return "", "", "", fmt.Errorf("%w: %s", domain.ErrInvalidInput, why)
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
		return "", "", "", err
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, id, profile.CurrentRevision)
	if err != nil {
		return "", "", "", err
	}
	spec := revision.Spec
	switch {
	case !spec.Enabled:
		return refuse("the access entry is disabled")
	case spec.Connector == resource.ConnectorAgent:
		return spec.Connector, "", "", nil
	case spec.Authentication != resource.AuthenticationPrivateKey:
		return refuse("the access entry needs a private key, not a password")
	}
	reader, ok := s.secretReader.(secretVersions)
	if !ok {
		return "", "", "", errors.New("join tokens need the secret store")
	}
	versions, err := reader.Versions(ctx, principal, spec.Credential.ID)
	if err != nil {
		return "", "", "", secretFailure(err)
	}
	line, _, err := secrets.PublicKeyOf(versions, spec.Credential.Version)
	if err != nil {
		return refuse("Machinarchy does not know the public key of this access entry; use one with a key it generated: machinarchy access add NAME --how ssh-key --user USER --generate-key")
	}
	return spec.Connector, spec.Username, line, nil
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
