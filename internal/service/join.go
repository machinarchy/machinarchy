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
	// Untrusted are the fingerprints a server that was there already sent and
	// that its host does not trust. A join never adds to what a host trusts:
	// a public host key is no proof of being the server.
	Untrusted []string
}

// Join adds the calling server as a host, with the environment, tags and
// access entry of the token (ADR-129 §2 and §3). It needs no sign-in: the token
// is the permission, and unknown ones are slowed down like wrong passwords.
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

	// The token is looked up by its hash before any wait: only tokens nobody
	// knows are counted against an address, so they hold back no good one
	// behind it. Attempts at once are bounded either way.
	token, err := s.tokens.FindJoinToken(ctx, resource.HashEnrollmentToken(request.Token))
	if errors.Is(err, resource.ErrJoinTokenNotFound) {
		return nil, s.rejectJoin(ctx, address, nil)
	}
	if err != nil {
		return nil, err
	}
	release, err := s.admitJoin(ctx, knownJoinSubject(address))
	if err != nil {
		return nil, err
	}
	defer release()
	if !token.Usable(time.Now()) || token.Connector != resource.ConnectorSSH {
		return nil, s.rejectJoin(ctx, address, token)
	}
	if allowed, err := s.stillAllowed(ctx, *token); err != nil {
		return nil, err
	} else if !allowed {
		return nil, s.rejectJoin(ctx, address, token)
	}
	if token.Hosts >= token.MaxHosts {
		if may, err := s.mayAddNoHost(ctx, *token, keys, address); err != nil {
			return nil, err
		} else if !may {
			return nil, s.rejectJoin(ctx, address, token)
		}
	}

	joined, err := s.joinHost(ctx, *token, name, keys, address)
	// The host at the address went while this join looked at it: another join,
	// an owner or the sweeper removed it. The next try finds what is there.
	if errors.Is(err, resource.ErrHostNotFound) {
		err = resource.ErrJoinAddressTaken
	}
	switch {
	case errors.Is(err, resource.ErrJoinRejected):
		return nil, s.rejectJoin(ctx, address, token)
	case errors.Is(err, resource.ErrConflict), errors.Is(err, domain.ErrInvalidInput):
		s.countRefusal(ctx, token)
	}
	return joined, err
}

// mayAddNoHost reports whether a join from address may end without one host
// more: the hosts there are all the token's own, and one is the same server or
// may give up its place. Only such a join gets past a full token: any other
// gets the answer of an unknown token, whatever stands at the address.
func (s *JoinTokenService) mayAddNoHost(ctx context.Context, token resource.JoinToken, keys []string, address netip.Addr) (bool, error) {
	found, err := s.tokens.HostsAtAddress(ctx, token.WorkspaceID, address)
	if err != nil || len(found) == 0 ||
		slices.ContainsFunc(found, func(h resource.HostAtAddress) bool { return h.TokenID != token.ID }) {
		return false, err
	}
	if sameServer(found, keys) != "" {
		return true, nil
	}
	for _, old := range found {
		host, err := s.joinHosts.GetHost(ctx, token.WorkspaceID, old.ID)
		// Removed since the look above: the next try finds what is there.
		if errors.Is(err, resource.ErrHostNotFound) {
			return false, resource.ErrJoinAddressTaken
		}
		if err != nil {
			return false, err
		}
		if kept, err := s.keptByOwner(ctx, token, host); err != nil || kept {
			return false, err
		}
	}
	return true, nil
}

// stillAllowed reports whether the token may still admit servers: its maker is
// an owner of the workspace, and its environment was not protected since.
func (s *JoinTokenService) stillAllowed(ctx context.Context, token resource.JoinToken) (bool, error) {
	if s.identities == nil {
		return false, errors.New("joining needs the members of the workspace")
	}
	role, err := s.identities.GetWorkspaceRole(ctx, token.CreatedBy, token.WorkspaceID)
	if errors.Is(err, domain.ErrMembershipNotFound) || err == nil && !role.Allows(domain.PermissionAccessProfilesManage) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if token.ProtectionConfirmed {
		return true, nil
	}
	protected, err := s.scope.isProtected(ctx, token.WorkspaceID, token.EnvironmentID)

	return !protected, err
}

// joinCheckTimeout bounds the check of a host a join may replace; the start
// script waits a minute for its answer.
const joinCheckTimeout = 15 * time.Second

// A host that gives no answer is gone only when checks made for joins have got
// none for silentBeforeReplaced: one check may meet a server that restarts. A
// check older than silenceGap proves nothing about the time since, so the
// count starts again. The start script tries every 30 seconds, 30 times.
const (
	silentBeforeReplaced = 5 * time.Minute
	silenceGap           = 2 * time.Minute
)

// silentLongEnough records what a check of a joined host found, and reports
// whether it has been silent for long enough to be taken for gone.
func (s *JoinTokenService) silentLongEnough(ctx context.Context, hostID resource.ID, answer resource.ProbeAnswer) (bool, error) {
	switch answer {
	case resource.ProbeAnswered:
		return false, s.tokens.ForgetJoinSilence(ctx, hostID)
	case resource.ProbeUnanswered:
		now := time.Now()
		since, err := s.tokens.NoteJoinSilence(ctx, hostID, now, silenceGap)
		return err == nil && now.Sub(since) >= silentBeforeReplaced, err
	case resource.ProbeSaysNothing:
	}
	return false, nil
}

// goneHosts checks, now, the hosts a join from address may replace, and returns
// those shown to be gone with the revision they were checked at. It dials, so
// it runs before the transaction of the join.
func (s *JoinTokenService) goneHosts(ctx context.Context, token resource.JoinToken, keys []string, address netip.Addr) (map[resource.ID]uint64, error) {
	found, err := s.tokens.HostsAtAddress(ctx, token.WorkspaceID, address)
	if err != nil || s.joinCheck == nil || sameServer(found, keys) != "" ||
		slices.ContainsFunc(found, func(h resource.HostAtAddress) bool { return h.TokenID != token.ID }) {
		return nil, err
	}
	gone := map[resource.ID]uint64{}
	for _, old := range found {
		host, err := s.joinHosts.GetHost(ctx, token.WorkspaceID, old.ID)
		if err != nil {
			return nil, err
		}
		if !asMade(token, host) { // never replaced, so not worth a check
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, joinCheckTimeout)
		found, err := s.joinCheck.ReconcileHost(checkCtx, host)
		cancel()
		if err != nil {
			slog.Warn("check the host a join may replace", "host", host.Metadata.Name, "error", err)
			continue
		}
		observed := found.ObservedHostKeys
		if observed == nil {
			observed = host.Status.ObservedHostKeys
		}
		silent, err := s.silentLongEnough(ctx, old.ID, resource.AnswerOf(found.Conditions))
		if err != nil {
			return nil, err
		}
		// The joining server's key at the address needs no time: the address
		// leads to that server now.
		if silent || resource.KeyPresented(found.Conditions, observed, keys) {
			gone[old.ID] = host.Metadata.Revision
		}
	}
	return gone, nil
}

// sameServer is the host that has a key in common with the joining server, so
// that it is that server again; "" when there is none.
func sameServer(found []resource.HostAtAddress, keys []string) resource.ID {
	for _, old := range found {
		if slices.ContainsFunc(old.HostKeys, func(key string) bool { return slices.Contains(keys, key) }) {
			return old.ID
		}
	}
	return ""
}

// untrusted are those of keys that the host does not trust. A host without
// pinned keys trusts by something else, such as a host CA.
func untrusted(host *resource.Host, keys []string) []string {
	trust := host.Spec.AccessTarget.Trust
	if len(trust) == 0 {
		return nil
	}
	var missing []string
	for _, key := range keys {
		if !slices.Contains(trust, key) {
			missing = append(missing, key)
		}
	}
	return missing
}

// asMade reports whether the host is as the token made it.
func asMade(token resource.JoinToken, host *resource.Host) bool {
	return host.Metadata.Generation == 1 && host.Metadata.EnvironmentID == token.EnvironmentID &&
		maps.Equal(host.Metadata.Labels, token.Labels)
}

// keptByOwner reports whether an owner did something to the host that would go
// with it: it was edited, or relationships name it. Such a host is never
// replaced.
func (s *JoinTokenService) keptByOwner(ctx context.Context, token resource.JoinToken, host *resource.Host) (bool, error) {
	if !asMade(token, host) {
		return true, nil
	}
	return s.tokens.HostHasRelationships(ctx, token.WorkspaceID, host.Metadata.ID)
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
	gone, err := s.goneHosts(ctx, token, keys, address)
	if err != nil {
		return nil, err
	}
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: "join"})
	// Another join can take the name between the look and the write.
	var joined *Joined
	for range 3 {
		err = s.inOneStep(ctx, "join", func(ctx context.Context) (err error) {
			joined, err = s.writeJoin(ctx, token.ID, name, keys, address, endpoint, gone)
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
func (s *JoinTokenService) writeJoin(ctx context.Context, tokenID, name string, keys []string, address netip.Addr, endpoint string,
	gone map[resource.ID]uint64) (*Joined, error) {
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
		return nil, resource.ErrJoinAddressHeld
	}
	// A key in common says that this is the same server again.
	if same := sameServer(found, keys); same != "" {
		host, err := s.joinHosts.GetHost(ctx, token.WorkspaceID, same)
		if err != nil {
			return nil, err
		}
		return &Joined{HostID: same, Name: host.Metadata.Name, Untrusted: untrusted(host, keys)}, nil
	}
	var replaced resource.ID
	inside := token.Hosts
	for _, old := range found {
		if err := s.replaceHost(ctx, *token, old, gone); err != nil {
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
	if err := s.tokens.AddJoinHost(ctx, *token, *host, resource.JoinArrival{HostKeys: keys, Address: address.String(), Replaced: replaced}); err != nil {
		return nil, err
	}
	return &Joined{HostID: host.Metadata.ID, Name: free, Created: true}, nil
}

// replaceHost removes the host whose address a new server now has. It does so
// only for a host that is as the token made it and that the check of this join
// showed to be gone: no answer for some minutes, or its address presents the
// new server's key.
func (s *JoinTokenService) replaceHost(ctx context.Context, token resource.JoinToken, old resource.HostAtAddress, gone map[resource.ID]uint64) error {
	host, err := s.joinHosts.GetHost(ctx, token.WorkspaceID, old.ID)
	if err != nil {
		return err
	}
	if kept, err := s.keptByOwner(ctx, token, host); err != nil {
		return err
	} else if kept {
		return resource.ErrJoinAddressHeld
	}
	// A host that changed since the check is checked again on the next try.
	if checked, ok := gone[old.ID]; !ok || checked != host.Metadata.Revision {
		return resource.ErrJoinAddressTaken
	}
	return s.joinHosts.DeleteHost(ctx, token.WorkspaceID, old.ID, old.Revision)
}

// usableEntry refuses a token whose access entry can no longer be joined.
func (s *JoinTokenService) usableEntry(ctx context.Context, token resource.JoinToken) error {
	profile, err := s.profiles.GetAccessProfile(ctx, token.WorkspaceID, token.AccessProfileID)
	if errors.Is(err, resource.ErrAccessProfileNotFound) || err == nil && profile.DeletedAt != nil {
		return resource.ErrJoinEntryUnusable
	}
	if err != nil {
		return err
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, token.WorkspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return err
	}
	spec := revision.Spec
	if !spec.Enabled || spec.Connector != token.Connector ||
		spec.Connector == resource.ConnectorSSH && spec.Authentication != resource.AuthenticationPrivateKey {
		return resource.ErrJoinEntryUnusable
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

// joinSubject is what unknown tokens of a client network are counted under,
// and knownJoinSubject the attempts with a token that is there, which are only
// bounded. The prefixes keep them apart from the subjects of logins.
func joinSubject(address netip.Addr) string {
	return "join-from:" + domain.ClientKey(address.String())
}

func knownJoinSubject(address netip.Addr) string {
	return "join-at:" + domain.ClientKey(address.String())
}

// admitJoin refuses an attempt while subject waits, and counts it until the
// returned release, so that attempts sent at once are bounded too.
func (s *JoinTokenService) admitJoin(ctx context.Context, subject string) (func(), error) {
	if s.throttle == nil {
		return func() {}, nil
	}
	now := time.Now()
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

// rejectJoin refuses a token and returns the one answer they all get, the wait
// of the address too. token is nil for one nobody knows, and only that counts
// against the address; a known one counts its refusal itself.
func (s *JoinTokenService) rejectJoin(ctx context.Context, address netip.Addr, token *resource.JoinToken) error {
	release, err := s.admitJoin(ctx, joinSubject(address))
	if err != nil {
		return err
	}
	defer release()
	if token != nil {
		s.countRefusal(ctx, token)
	} else if s.throttle != nil {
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
