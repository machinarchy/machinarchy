package resource

import (
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// The commands below are the arguments of repository writes that would
// otherwise take a long positional list, where values of the same type are easy
// to swap. Each is named after its method, which documents the behaviour.

// UpdateHostSpecCommand is the argument of HostRepository.UpdateHostSpec.
type UpdateHostSpecCommand struct {
	WorkspaceID        domain.WorkspaceID
	ID                 ID
	ExpectedRevision   uint64
	ExpectedGeneration uint64
	Spec               HostSpec
	Now                time.Time
}

// UpdateHostMetadataCommand is the argument of HostRepository.UpdateHostMetadata.
// Name must be the Host's own: a Host cannot be renamed.
type UpdateHostMetadataCommand struct {
	WorkspaceID      domain.WorkspaceID
	ID               ID
	ExpectedRevision uint64
	Name             string
	EnvironmentID    int
	Labels           map[string]string
	Now              time.Time
}

// ObserveHostCommand is the argument of HostRepository.ObserveHost.
type ObserveHostCommand struct {
	WorkspaceID        domain.WorkspaceID
	ID                 ID
	ExpectedGeneration uint64
	Phase              HostPhase
	Conditions         []Condition
	// Keys are the observed host keys; nil keeps the stored ones.
	Keys []ObservedHostKey
	Now  time.Time
}

// TrustHostKeysCommand is the argument of HostRepository.TrustHostKeys.
type TrustHostKeysCommand struct {
	WorkspaceID      domain.WorkspaceID
	ID               ID
	ExpectedRevision uint64
	Fingerprints     []string
	Replace          bool
	// Source names who trusted the keys in the audit event.
	Source string
	Now    time.Time
}

// MarkHostProbeCommand is the argument of HostProbeMarker.MarkHostProbe.
type MarkHostProbeCommand struct {
	WorkspaceID        domain.WorkspaceID
	ID                 ID
	ExpectedGeneration uint64
	Reason             string
	Now                time.Time
}

// UpdateHostGroupCommand is the argument of HostGroupRepository.UpdateHostGroup.
type UpdateHostGroupCommand struct {
	WorkspaceID      domain.WorkspaceID
	ID               ID
	ExpectedRevision uint64
	Spec             HostGroupSpec
	Now              time.Time
}

// UpdateAccessProfileCommand is the argument of
// AccessProfileRepository.UpdateAccessProfile.
type UpdateAccessProfileCommand struct {
	WorkspaceID      domain.WorkspaceID
	ID               ID
	ExpectedRevision uint64
	Spec             AccessProfileSpec
	ActorID          int
	Now              time.Time
}

// DisableAccessProfileCommand is the argument of
// AccessProfileRepository.DisableAccessProfile.
type DisableAccessProfileCommand struct {
	WorkspaceID      domain.WorkspaceID
	ID               ID
	ExpectedRevision uint64
	ActorID          int
	Now              time.Time
}

// UpdateOperationTargetCommand is the argument of
// OperationTargetRepository.UpdateOperationTarget.
type UpdateOperationTargetCommand struct {
	WorkspaceID domain.WorkspaceID
	OperationID ID
	HostID      ID
	State       TargetState
	Result      *TargetResult
}

// StartTargetDispatchCommand is the argument of
// DispatchRepository.StartTargetDispatch.
type StartTargetDispatchCommand struct {
	WorkspaceID domain.WorkspaceID
	OperationID ID
	HostID      ID
	Owner       string
	LeaseUntil  time.Time
}

// RenewTargetLeaseCommand is the argument of
// DispatchRepository.RenewTargetLease.
type RenewTargetLeaseCommand struct {
	WorkspaceID domain.WorkspaceID
	OperationID ID
	HostID      ID
	Owner       string
	Attempt     int
	LeaseUntil  time.Time
}

// ReleaseTargetLeaseCommand is the argument of
// DispatchRepository.ReleaseTargetLease.
type ReleaseTargetLeaseCommand struct {
	WorkspaceID domain.WorkspaceID
	OperationID ID
	HostID      ID
	Owner       string
	Attempt     int
}

// ExpireTargetDispatchCommand is the argument of
// DispatchRepository.ExpireTargetDispatch.
type ExpireTargetDispatchCommand struct {
	WorkspaceID domain.WorkspaceID
	OperationID ID
	HostID      ID
	Attempt     int
	Now         time.Time
}

// CompleteTargetAttemptCommand is the argument of
// DispatchRepository.CompleteTargetAttempt.
type CompleteTargetAttemptCommand struct {
	WorkspaceID domain.WorkspaceID
	OperationID ID
	HostID      ID
	Attempt     int
	State       TargetState
	Result      *TargetResult
}

// StoreAgentResultCommand is the argument of
// CapabilityRepository.StoreAgentResult.
type StoreAgentResultCommand struct {
	Command  AgentCommand
	State    TargetState
	Result   *TargetResult
	Facts    *HostFacts
	Packages *HostPackages
}

// AuditSecretResolutionCommand is the argument of AuditSecretResolution.
type AuditSecretResolutionCommand struct {
	WorkspaceID domain.WorkspaceID
	SecretID    string
	Version     int64
	HostID      ID
	OperationID ID
}

// RenewAgentLeaseCommand is the argument of AgentStore.RenewAgentLease.
type RenewAgentLeaseCommand struct {
	AgentID    string
	LeaseID    string
	ExpiresAt  time.Time
	Now        time.Time
	ClientCert bool
	// AgentVersion is what the agent says about itself; "" keeps the stored one.
	AgentVersion string
	// RequestID tells a renewal from the same one sent again, which the store
	// ignores with ErrRenewalRepeated; "" is never taken for a repeat.
	RequestID string
	// NamedLeaseID is the lease that the renewal names as its last one; ""
	// for a registration (ADR-134 §1).
	NamedLeaseID string
	// Address is where the renewal came from; "" when unknown.
	Address string
	// SharedWindow is the time in which a second renewal with a lease that was
	// passed over proves two machines. One alone may be a late request.
	SharedWindow time.Duration
	// OnMark is called, when set, after a renewal that named a passed-over
	// lease: where it came from, and where the one that passed it over was.
	OnMark func(address, otherAddress string)
}
