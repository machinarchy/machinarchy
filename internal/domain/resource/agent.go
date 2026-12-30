package resource

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Agent is an enrolled host agent.
type Agent struct {
	ID             string            `json:"id"`
	Hostname       string            `json:"hostname"`
	AgentVersion   string            `json:"agentVersion"`
	OS             string            `json:"os"`
	Architecture   string            `json:"architecture"`
	Capabilities   []string          `json:"capabilities"`
	PublicKey      ed25519.PublicKey `json:"-"`
	LeaseID        string            `json:"-"`
	LeaseExpiresAt time.Time         `json:"leaseExpiresAt"`
	RegisteredAt   time.Time         `json:"registeredAt"`
	LastSeenAt     time.Time         `json:"lastSeenAt"`
	RevokedAt      *time.Time        `json:"revokedAt,omitempty"`
	// ClientCert is true when the agent's last registration or lease renewal
	// presented its client certificate (ADR-069).
	ClientCert bool `json:"clientCertificate"`
	// SharedSince is when two machines were found to use this identity
	// (ADR-134 §1). It gets no work until an owner has settled it.
	// AloneSince is when a second machine last showed while the identity is
	// shared: since then one machine alone has renewed.
	AloneSince *time.Time
	// ClockOff is how far the agent's clock was ahead of the server's (behind
	// when negative) when a renewal was last refused for it, at ClockOffAt.
	ClockOff    time.Duration
	ClockOffAt  *time.Time
	SharedSince *time.Time `json:"sharedSince,omitempty"`
	// Address is where the last registration or lease renewal came from, as the
	// server saw it: a proxy's when one is in between. "" when unknown.
	Address string `json:"address,omitempty"`
	// OtherAddress is where the other machine renews from; set only while two
	// machines use the identity.
	OtherAddress string `json:"otherAddress,omitempty"`
	// SharedEnrollment: it joined with the shared token of development, which
	// never gives an agent a host.
	SharedEnrollment bool `json:"-"`
	// BindingEpoch is the creation time of the host binding, set only by
	// HostAgent (ADR-069 section 2).
	BindingEpoch int64 `json:"-"`
	// BoundHostID is the managed Host resource the agent is bound to, set only
	// by RegisterAgent and ListAgents; empty when the agent has no binding.
	BoundHostID string `json:"-"`
	// Repeated is set by RegisterAgent when the request was taken before.
	Repeated bool `json:"-"`
}

// Connected reports whether the agent holds an unexpired, unrevoked lease.
func (a Agent) Connected(now time.Time) bool {
	return a.RevokedAt == nil && now.Before(a.LeaseExpiresAt)
}

// Errors returned by Store implementations.
var (
	ErrAgentNotFound = errors.New("agent not found")
	ErrAgentRevoked  = errors.New("agent has been revoked")
	// ErrRenewalRepeated reports a renewal, or the request that opens a stream,
	// that was taken before.
	ErrRenewalRepeated = errors.New("the lease renewal was taken before")
	// ErrAgentOnTwoMachines: two machines use the identity of a host's agent, so
	// nothing new is asked for the host (ADR-134 §2). It is also an
	// ErrInvalidResource, for those that decide by that.
	ErrAgentOnTwoMachines error = agentOnTwoMachines{}
	// ErrAgentNotShared: there is nothing to settle, one machine uses the identity.
	ErrAgentNotShared = errors.New("one machine alone uses this identity: there is nothing to settle")
	// ErrAgentNotConnected: a machine that does not renew cannot be let go on.
	ErrAgentNotConnected = errors.New("the agent of the host is not connected")
)

// AgentStore persists agents. RegisterAgent looks agents up by public key:
//   - a retry (same key and requestID) returns the existing agent and needs
//     no new enrolment;
//   - anything else must consume a valid enrollment (ErrEnrollmentRejected
//     otherwise) in the same transaction: a known key enrolling again gets
//     the existing agent, a new key a new one;
//   - a revoked key gets ErrAgentRevoked.
type AgentStore interface {
	RegisterAgent(ctx context.Context, agent Agent, requestID string, enrollment Enrollment) (Agent, error)
	GetAgent(ctx context.Context, id string) (*Agent, error)
	RenewAgentLease(ctx context.Context, cmd RenewAgentLeaseCommand) error
	// TakeStreamOpen records the request that opens a command stream, which has
	// the shape of a renewal, so that it is taken once, as either:
	// ErrRenewalRepeated when it was taken before.
	TakeStreamOpen(ctx context.Context, id, requestID string) error
	// ListAgents returns one page of the agents, oldest first, and the cursor
	// of the next one, "" on the last.
	ListAgents(ctx context.Context, cursor string, limit int) ([]Agent, string, error)
	RevokeAgent(ctx context.Context, id string, now time.Time) error
	// RecordAgentClock remembers that a renewal was refused because the
	// agent's clock is off from the server's by off. It writes only for an
	// agent that is not revoked and holds no live lease, at most once a minute.
	RecordAgentClock(ctx context.Context, id string, off time.Duration, now time.Time) error
	// HostAgent returns the live (not revoked) agent bound to a managed host;
	// ErrHostNotBound when there is none.
	HostAgent(ctx context.Context, workspaceID domain.WorkspaceID, hostID string) (*Agent, error)
}

// TrustAgentCommand is the argument of AgentTrustStore.TrustAgentIdentity.
type TrustAgentCommand struct {
	WorkspaceID domain.WorkspaceID
	HostID      ID
	// AgentID and ExpectedAddress are the agent and the machine the owner was
	// shown: only that one is let go on.
	AgentID         string
	ExpectedAddress string
	// AloneFor is how long one machine alone must have renewed.
	AloneFor time.Duration
	Now      time.Time
}

// AgentAloneFor is how long one machine alone must have renewed before an
// owner lets it go on (ADR-134 §3).
const AgentAloneFor = 10 * time.Minute

// CanSettle reports whether one machine of a shared identity has renewed alone
// for long enough to be let go on.
func (a Agent) CanSettle(now time.Time) bool {
	return a.RevokedAt == nil && a.SharedSince != nil && a.AloneSince != nil &&
		now.Sub(*a.AloneSince) >= AgentAloneFor && a.Connected(now)
}

// ErrAgentMoved reports that the machine which renews now is not the one the
// owner was shown.
var ErrAgentMoved = errors.New("the machine to let go on has changed")

// AgentMoved refuses to settle and says where the machine that renews now is.
func AgentMoved(address string) error {
	return fmt.Errorf("%w: the one that reports now is at %s. Nothing was changed; look again", ErrAgentMoved, orUnknown(address))
}

// AgentTrustStore lets the Host of a shared identity go on (ADR-134 §3).
type AgentTrustStore interface {
	// TrustAgentIdentity ends the shared state of a Host's agent and returns
	// the agent. It refuses with ErrHostNotBound, ErrAgentNotShared,
	// ErrAgentNotConnected, or ErrAgentOnTwoMachines while the other machine
	// was seen within AloneFor.
	TrustAgentIdentity(ctx context.Context, cmd TrustAgentCommand) (*Agent, error)
}

// AgentStillOnTwoMachines refuses to settle a shared identity and says which
// addresses are still there. It is an ErrAgentOnTwoMachines.
func AgentStillOnTwoMachines(address, other string, aloneFor time.Duration) error {
	return fmt.Errorf("%w: renewals still came from %s and %s. Switch off the machine that is not this host, or remove its agent, then wait %d minutes",
		ErrAgentOnTwoMachines, orUnknown(address), orUnknown(other), int(aloneFor.Minutes()))
}

func orUnknown(address string) string {
	if address == "" {
		return "an unknown address"
	}
	return address
}

// ErrHostNotBound reports a managed host with no enrolled agent.
var ErrHostNotBound = errors.New("no agent is bound to this host")

type agentOnTwoMachines struct{}

func (agentOnTwoMachines) Error() string { return "two machines say that they are one host" }

func (agentOnTwoMachines) Is(target error) bool { return target == ErrInvalidResource }
