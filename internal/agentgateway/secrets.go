package agentgateway

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// CommandSecrets resolves the secrets a command's task refers to. Nothing it
// returns is stored by the gateway; values never reach the delivery engine.
type CommandSecrets interface {
	// Input is the task input to sign for the Host, with a binding per value.
	// send false means the command must not be sent.
	Input(ctx context.Context, op *resource.Operation, hostID resource.ID) (input json.RawMessage, send bool, err error)
	// Values is the message of values for the Host. ErrNotAuthorized reports a
	// refusal; the caller wipes the result.
	Values(ctx context.Context, op *resource.Operation, hostID resource.ID) ([]byte, error)
}

// ErrSecretsUnavailable reports that no value can be given now.
var ErrSecretsUnavailable = errors.New("secret values are not available")

// Secrets answers an agent's signed request for the values of one command it
// holds (ADR-079 §3): only with the client certificate of that agent's key, its
// live lease, and an unexpired request command sent to it whose target is still
// running. Refusals say nothing about which check failed. allow is asked once
// the agent is authenticated.
//
// The answer is signed, so the signer sees it: it must hold its key in this
// process.
func (g *Gateway) Secrets(ctx context.Context, data []byte, cert ClientCert, allow func(agentID string) bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
	defer cancel()
	out, err := g.secretValues(ctx, data, cert, allow)
	switch {
	case err == nil:
		g.metrics.secrets.WithLabelValues("answered").Inc()
	case errors.Is(err, ErrNotAuthorized):
		g.metrics.secrets.WithLabelValues("refused").Inc()
	default:
		g.metrics.secrets.WithLabelValues("error").Inc()
	}
	return out, err
}

func (g *Gateway) secretValues(ctx context.Context, data []byte, cert ClientCert, allow func(string) bool) ([]byte, error) {
	var request agentv1.SecretsRequest
	if err := agentv1.OpenFromAgent(agentv1.KindSecretsRequest, data, agentv1.MaxControlMessageBytes, g.keyFor(ctx), &request); err != nil {
		return nil, ErrNotAuthorized
	}
	if d := time.Since(request.SentAt); d > agentv1.MaxClockSkew || d < -agentv1.MaxClockSkew {
		return nil, ErrNotAuthorized
	}
	agent, err := g.liveAgent(ctx, request.AgentID)
	if err != nil || agent.LeaseID != request.LeaseID {
		return nil, ErrNotAuthorized
	}
	// Required whatever the gateway is configured to accept elsewhere.
	cert.Required = true
	if err := g.checkClientCert("secrets", cert, agent.PublicKey); err != nil {
		return nil, err
	}
	if allow != nil && !allow(agent.ID) {
		return nil, ErrRateLimited
	}
	if g.cfg.Secrets == nil {
		return nil, ErrSecretsUnavailable
	}
	op, hostID, err := g.heldCommand(ctx, agent.ID, request.CommandID)
	if err != nil {
		return nil, err
	}
	line, err := g.cfg.Secrets.Values(ctx, op, hostID)
	if errors.Is(err, ErrNotAuthorized) {
		g.logger.Warn("agent secret request refused", "agent_id", agent.ID, "command_id", request.CommandID)
		return nil, ErrNotAuthorized
	}
	if err != nil || len(line) == 0 {
		return nil, ErrSecretsUnavailable
	}
	defer clear(line)
	// SealWith validates, which bounds the values.
	out := g.seal(agentv1.KindSecretsResponse, &agentv1.SecretsResponse{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: request.RequestID, AgentID: agent.ID, CommandID: request.CommandID, Secrets: line})
	if out == nil {
		return nil, ErrSecretsUnavailable
	}
	return out, nil
}

// heldCommand returns the Operation and Host of a command the agent may still
// ask values for.
func (g *Gateway) heldCommand(ctx context.Context, agentID, commandID string) (*resource.Operation, resource.ID, error) {
	row, err := g.cfg.Commands.GetAgentCommand(ctx, agentID, commandID)
	if errors.Is(err, resource.ErrAgentCommandNotFound) {
		return nil, "", ErrNotAuthorized
	}
	if err != nil {
		return nil, "", ErrSecretsUnavailable
	}
	live := row.State == resource.AgentCommandPending || row.State == resource.AgentCommandPublished || row.State == resource.AgentCommandDelivered
	if row.AgentID != agentID || row.Type != resource.AgentCommandRequest || !live || !time.Now().Before(row.ExpiresAt) {
		return nil, "", ErrNotAuthorized
	}
	current, err := g.cfg.Commands.BindingCurrent(ctx, row)
	if err != nil {
		return nil, "", ErrSecretsUnavailable
	}
	if !current {
		return nil, "", ErrNotAuthorized
	}
	op, err := g.cfg.Commands.GetOperation(ctx, row.WorkspaceID, row.OperationID)
	if err != nil {
		return nil, "", ErrSecretsUnavailable
	}
	running := slices.ContainsFunc(op.Status.Targets, func(t resource.OperationTarget) bool {
		return t.Spec.HostID == row.HostID && t.State == resource.TargetRunning
	})
	if op.IsTerminal() || op.Status.State == resource.OperationCancelRequested || !running {
		return nil, "", ErrNotAuthorized
	}
	return op, row.HostID, nil
}
