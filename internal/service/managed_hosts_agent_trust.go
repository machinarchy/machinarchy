package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// errTrustNeedsOwnerSession: a decision that only a person makes.
var errTrustNeedsOwnerSession = fmt.Errorf("%w: only an owner who signed in can settle which machine is the host", domain.ErrPermissionDenied)

// TrustAgentIdentity lets a Host go on whose agent identity two machines used,
// once one of them alone has renewed for ten minutes (ADR-134 §3). It decides
// which machine is the Host, so only an owner in a login session can.
// agentID, address and expectedRevision are what the caller saw.
func (s *HostService) TrustAgentIdentity(ctx context.Context, principal domain.Principal, id resource.ID, agentID, address string, expectedRevision uint64) (*resource.Host, error) {
	if authorizeProfileOwner(principal) != nil || principal.APITokenID != 0 {
		return nil, errTrustNeedsOwnerSession
	}
	if err := s.scope.guardHost(ctx, principal.WorkspaceID, id); err != nil {
		return nil, err
	}
	host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if host.Metadata.Revision != expectedRevision {
		return nil, resource.ErrConflict
	}
	if s.agentTrust == nil {
		return nil, resource.ErrHostNotBound
	}
	if _, err := s.agentTrust.TrustAgentIdentity(ctx, resource.TrustAgentCommand{WorkspaceID: principal.WorkspaceID, HostID: id,
		AgentID: agentID, ExpectedAddress: address, AloneFor: resource.AgentAloneFor, Now: time.Now().UTC()}); err != nil {
		return nil, err
	}
	return s.hosts.GetHost(ctx, principal.WorkspaceID, id)
}
