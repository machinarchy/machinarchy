package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// TrustAgentIdentity implements resource.AgentTrustStore.
func (s *Store) TrustAgentIdentity(ctx context.Context, cmd resource.TrustAgentCommand) (*resource.Agent, error) {
	agent, err := s.HostAgent(ctx, cmd.WorkspaceID, string(cmd.HostID))
	if err != nil {
		return nil, err
	}
	if agent.ID != cmd.AgentID {
		return nil, resource.AgentMoved(agent.Address)
	}
	err = s.inTx(ctx, "trust of an agent identity", func(ctx context.Context, tx *sql.Tx) error {
		// The conditions are part of the write: a renewal of the other machine
		// at the same moment leaves the identity shared.
		result, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agents SET shared_since = NULL, orphan_lease_ids = '', orphan_named_at = NULL,
			other_address = '' WHERE id = ? AND revoked_at IS NULL AND shared_since IS NOT NULL AND lease_expires_at > ? AND orphan_named_at <= ? AND lease_address = ?`),
			agent.ID, sqldialect.Time(cmd.Now), sqldialect.Time(cmd.Now.Add(-cmd.AloneFor)), cmd.ExpectedAddress)
		if err != nil {
			return fmt.Errorf("trust agent identity: %w", err)
		}
		if err := sqldialect.RowsAffected(result, errNotTrusted); err != nil {
			return err
		}
		if err := s.queueHostReconcile(ctx, tx, string(cmd.HostID), "agent-trusted", cmd.Now); err != nil {
			return err
		}
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: cmd.WorkspaceID, Action: domain.AuditAgentTrusted,
			TargetType: domain.AuditTargetAgent, TargetID: agent.ID,
			Details: map[string]string{"host_id": string(cmd.HostID), "address": agent.Address}})
	})
	if errors.Is(err, errNotTrusted) {
		return nil, s.whyNotTrusted(ctx, agent.ID, cmd)
	}
	if err != nil {
		return nil, err
	}
	return s.GetAgent(ctx, agent.ID)
}

// errNotTrusted marks a write that met no row.
var errNotTrusted = errors.New("the identity was not trusted")

// whyNotTrusted reads the agent again to say what stands in the way.
func (s *Store) whyNotTrusted(ctx context.Context, id string, cmd resource.TrustAgentCommand) error {
	agent, err := s.GetAgent(ctx, id)
	switch {
	case err != nil:
		return err
	case agent.RevokedAt != nil:
		return resource.ErrAgentRevoked
	case agent.SharedSince == nil:
		return resource.ErrAgentNotShared
	case !agent.LeaseExpiresAt.After(cmd.Now):
		return resource.ErrAgentNotConnected
	case agent.Address != cmd.ExpectedAddress && agent.AloneSince != nil && !agent.AloneSince.After(cmd.Now.Add(-cmd.AloneFor)):
		return resource.AgentMoved(agent.Address)
	}
	return resource.AgentStillOnTwoMachines(agent.Address, agent.OtherAddress, cmd.AloneFor)
}
