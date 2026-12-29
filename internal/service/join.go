package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// joinPort is where a server that joined is reached: the machine names
// nothing about its address.
const joinPort = "22"

// JoinRequest is what a new server sends. Address is where the request came
// from, never something the server names.
type JoinRequest struct {
	Token    string
	Name     string
	HostKeys []string
	Address  netip.Addr
}

// Joined is the host of the server. Created is false when it was there.
type Joined struct {
	HostID  resource.ID
	Name    string
	Created bool
}

// Join adds the calling server as a host, with the environment, tags and
// access entry of the token (ADR-129 §2 and §3). It needs no sign-in: the token
// is the permission, and wrong ones are slowed down like wrong passwords.
func (s *JoinTokenService) Join(ctx context.Context, request JoinRequest) (*Joined, error) {
	if s.tokens == nil || s.inOneStep == nil {
		return nil, errors.New("joining is unavailable")
	}
	if request.Token == "" || len(request.Token) > 256 {
		return nil, fmt.Errorf("%w: token is required", domain.ErrInvalidInput)
	}
	name, err := resource.JoinServerName(request.Name)
	if err != nil {
		return nil, err
	}
	keys, err := resource.HostKeyFingerprints(request.HostKeys)
	if err != nil {
		return nil, err
	}
	if !request.Address.IsValid() {
		return nil, fmt.Errorf("%w: the address of the caller is unknown", domain.ErrInvalidInput)
	}
	address := request.Address.Unmap().WithZone("")

	release, err := s.admitJoin(ctx, address)
	if err != nil {
		return nil, err
	}
	defer release()
	token, err := s.tokens.FindJoinToken(ctx, resource.HashEnrollmentToken(request.Token))
	if errors.Is(err, resource.ErrJoinTokenNotFound) {
		return nil, s.rejectJoin(ctx, address, nil)
	}
	if err != nil {
		return nil, err
	}
	if !token.Usable(time.Now()) {
		return nil, s.rejectJoin(ctx, address, token)
	}

	joined, err := s.joinHost(ctx, *token, name, keys, address)
	switch {
	case errors.Is(err, resource.ErrJoinRejected):
		return nil, s.rejectJoin(ctx, address, token)
	case errors.Is(err, resource.ErrConflict), errors.Is(err, domain.ErrInvalidInput):
		s.countRefusal(ctx, token)
	}
	return joined, err
}

// joinHost makes the host, trusts its keys and records it, in one transaction.
func (s *JoinTokenService) joinHost(ctx context.Context, token resource.JoinToken, name string, keys []string, address netip.Addr) (*Joined, error) {
	endpoint := net.JoinHostPort(address.String(), joinPort)
	if s.joinPolicy != nil {
		if denied := s.joinPolicy().CheckEndpoint(endpoint); denied != nil {
			return nil, targetDenied(denied)
		}
	}
	if err := s.usableEntry(ctx, token); err != nil {
		return nil, err
	}
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: "join"})
	// Another join can take the name between the look and the write.
	var joined *Joined
	var err error
	for range 3 {
		err = s.inOneStep(ctx, "join", func(ctx context.Context) (err error) {
			joined, err = s.writeJoin(ctx, token.ID, name, keys, address, endpoint)
			return err
		})
		if !errors.Is(err, resource.ErrAlreadyExists) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	return joined, nil
}

// writeJoin decides what the address holds and writes the new host. It runs in
// one transaction, in which the token is locked.
func (s *JoinTokenService) writeJoin(ctx context.Context, tokenID, name string, keys []string, address netip.Addr, endpoint string) (*Joined, error) {
	token, err := s.tokens.LockJoinToken(ctx, tokenID)
	if err != nil {
		return nil, err
	}
	if !token.Usable(time.Now()) {
		return nil, resource.ErrJoinRejected
	}
	found, err := s.tokens.HostsAtAddress(ctx, token.WorkspaceID, address)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(found, func(h resource.HostAtAddress) bool { return h.TokenID != token.ID }) {
		return nil, resource.ErrJoinAddressTaken
	}
	// A key in common says that this is the same server again.
	for _, old := range found {
		if slices.ContainsFunc(old.HostKeys, func(key string) bool { return slices.Contains(keys, key) }) {
			host, err := s.joinHosts.GetHost(ctx, token.WorkspaceID, old.ID)
			if err != nil {
				return nil, err
			}
			return &Joined{HostID: old.ID, Name: host.Metadata.Name}, nil
		}
	}
	var replaced resource.ID
	inside := token.Hosts
	for _, old := range found {
		if err := s.replaceHost(ctx, *token, old, keys); err != nil {
			return nil, err
		}
		replaced, inside = old.ID, inside-1
	}
	if inside >= token.MaxHosts {
		return nil, resource.ErrJoinRejected
	}
	free, err := s.freeHostName(ctx, token.WorkspaceID, name)
	if err != nil {
		return nil, err
	}
	host, err := resource.NewHost(token.WorkspaceID, token.EnvironmentID, free, token.Labels, resource.HostSpec{
		AccessProfileID: token.AccessProfileID,
		AccessTarget:    resource.HostAccessTarget{Endpoint: endpoint, Trust: keys},
	}, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.joinHosts.CreateHost(ctx, host); err != nil {
		return nil, err
	}
	if err := s.tokens.AddJoinHost(ctx, *token, *host, keys, address, replaced); err != nil {
		return nil, err
	}
	return &Joined{HostID: host.Metadata.ID, Name: free, Created: true}, nil
}

// replaceHost removes the host whose address a new server now has. It does so
// only for a host that is as the token made it and that is shown to be gone:
// it did not answer of late, or its address presents the new server's key.
func (s *JoinTokenService) replaceHost(ctx context.Context, token resource.JoinToken, old resource.HostAtAddress, keys []string) error {
	host, err := s.joinHosts.GetHost(ctx, token.WorkspaceID, old.ID)
	if err != nil {
		return err
	}
	now := time.Now()
	unchanged := host.Metadata.Generation == 1 && host.Metadata.EnvironmentID == token.EnvironmentID &&
		maps.Equal(host.Metadata.Labels, token.Labels)
	gone := host.LastAnswer(now) == resource.ProbeUnanswered || host.PresentsKey(keys, now)
	if !unchanged || !gone {
		return resource.ErrJoinAddressTaken
	}
	return s.joinHosts.DeleteHost(ctx, token.WorkspaceID, old.ID, old.Revision)
}

// usableEntry refuses a token whose access entry can no longer be joined.
func (s *JoinTokenService) usableEntry(ctx context.Context, token resource.JoinToken) error {
	unusable := fmt.Errorf("%w: the access entry of this join token cannot be used any more", resource.ErrConflict)
	profile, err := s.profiles.GetAccessProfile(ctx, token.WorkspaceID, token.AccessProfileID)
	if errors.Is(err, resource.ErrAccessProfileNotFound) || err == nil && profile.DeletedAt != nil {
		return unusable
	}
	if err != nil {
		return err
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, token.WorkspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return err
	}
	spec := revision.Spec
	if !spec.Enabled || spec.Connector != resource.ConnectorSSH || spec.Authentication != resource.AuthenticationPrivateKey {
		return unusable
	}
	return nil
}

// freeHostName is name, or name with a short ending when a host has it: a name
// that is taken is never taken over.
func (s *JoinTokenService) freeHostName(ctx context.Context, workspaceID domain.WorkspaceID, name string) (string, error) {
	candidate := name
	for range 8 {
		taken, err := s.tokens.HostNameTaken(ctx, workspaceID, candidate)
		if err != nil || !taken {
			return candidate, err
		}
		ending := make([]byte, 2)
		if _, err := rand.Read(ending); err != nil {
			return "", err
		}
		candidate = name + "-" + hex.EncodeToString(ending)
	}
	return "", resource.ErrAlreadyExists
}

// joinSubject is what wrong tokens of a client network are counted under. The
// prefix keeps it apart from the subjects of logins.
func joinSubject(address netip.Addr) string {
	return "join-from:" + domain.ClientKey(address.String())
}

// admitJoin refuses an attempt while its network waits, and counts it until
// the returned release, so that attempts sent at once are bounded too.
func (s *JoinTokenService) admitJoin(ctx context.Context, address netip.Addr) (func(), error) {
	if s.throttle == nil {
		return func() {}, nil
	}
	now, subject := time.Now(), joinSubject(address)
	until, err := s.throttle.AdmitLogin(ctx, subject, "", s.throttlePolicy, now)
	if err != nil {
		return nil, fmt.Errorf("check join throttle: %w", err)
	}
	if until.After(now) {
		return nil, &domain.ThrottledError{RetryAfter: until.Sub(now)}
	}
	return func() {
		// A client that has hung up must not leave its attempt counted.
		if err := s.throttle.ReleaseLogin(context.WithoutCancel(ctx), subject, "", now); err != nil {
			slog.Warn("release join attempt", "error", err)
		}
	}, nil
}

// rejectJoin counts a refused token, against the caller and against the token
// when there is one, and returns the one answer they all get.
func (s *JoinTokenService) rejectJoin(ctx context.Context, address netip.Addr, token *resource.JoinToken) error {
	if token != nil {
		s.countRefusal(ctx, token)
	}
	if s.throttle != nil {
		failure := domain.LoginFailure{Account: joinSubject(address)}
		if _, err := s.throttle.RecordLoginFailure(context.WithoutCancel(ctx), failure, s.throttlePolicy, time.Now()); err != nil {
			slog.Warn("record refused join", "error", err)
		}
	}
	return resource.ErrJoinRejected
}

// countRefusal keeps that a token refused a server. A storage error is logged:
// the join has failed either way.
func (s *JoinTokenService) countRefusal(ctx context.Context, token *resource.JoinToken) {
	if err := s.tokens.RecordJoinRefusal(context.WithoutCancel(ctx), token.ID, time.Now()); err != nil {
		slog.Warn("count join refusal", "token", token.ID, "error", err)
	}
}
