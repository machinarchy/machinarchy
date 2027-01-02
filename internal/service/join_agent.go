package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// AgentRegistrar registers agents. One that brings a join token of an agent
// entry becomes a host of the token (ADR-129 §2); every other enrolment goes
// to the store as it is.
type AgentRegistrar struct {
	agents resource.AgentStore
	joins  *JoinTokenService
}

// AgentRegistrarDeps are what an AgentRegistrar needs, all of it.
type AgentRegistrarDeps struct {
	Agents       resource.AgentStore
	Tokens       resource.JoinTokenStore
	Profiles     resource.AccessProfileRepository
	Hosts        resource.HostStore
	Identities   ScheduleIdentities
	Environments EnvironmentNames
}

// NewAgentRegistrar creates an AgentRegistrar.
func NewAgentRegistrar(deps AgentRegistrarDeps) (*AgentRegistrar, error) {
	if deps.Agents == nil || deps.Tokens == nil || deps.Profiles == nil || deps.Hosts == nil || deps.Identities == nil || deps.Environments == nil {
		return nil, errors.New("registering agents needs the agents, join tokens, access entries, hosts, members and environments")
	}
	return &AgentRegistrar{agents: deps.Agents, joins: &JoinTokenService{tokens: deps.Tokens, profiles: deps.Profiles,
		joinHosts: deps.Hosts, identities: deps.Identities, scope: &inventoryScope{environments: deps.Environments, hosts: deps.Hosts}}}, nil
}

// RegisterAgent is resource.AgentStore's, with join tokens. Every refusal of a
// join token is ErrEnrollmentRejected, as for a token nobody knows.
func (r *AgentRegistrar) RegisterAgent(ctx context.Context, agent resource.Agent, requestID string, enrollment resource.Enrollment) (resource.Agent, error) {
	if enrollment.Shared || enrollment.TokenHash == "" {
		return r.agents.RegisterAgent(ctx, agent, requestID, enrollment)
	}
	token, err := r.joins.tokens.FindJoinToken(ctx, enrollment.TokenHash)
	if errors.Is(err, resource.ErrJoinTokenNotFound) {
		return r.agents.RegisterAgent(ctx, agent, requestID, enrollment)
	}
	if err != nil {
		return resource.Agent{}, err
	}
	// Looked up before the transaction, as for a join over SSH. The store asks
	// for the answer only when the request is not one it has taken before.
	refusal, err := r.joins.refusesAgent(ctx, *token, agent.Hostname)
	if err != nil {
		return resource.Agent{}, err
	}
	enrollment.Join = func(ctx context.Context, agentID, boundHostID string) (resource.JoinedAgentHost, error) {
		if refusal != "" {
			return resource.JoinedAgentHost{}, resource.ErrJoinRejected
		}
		return r.joins.writeAgentJoin(ctx, token.ID, agent, agentID, resource.ID(boundHostID))
	}
	registered, err := r.register(ctx, agent, requestID, enrollment)
	if refusal == "" && errors.Is(err, resource.ErrEnrollmentRejected) {
		// The same agent may have asked twice at once: its key was unknown when
		// this request began, and while it waited for the token the other one
		// took the last place. A new transaction finds the host it has now.
		registered, err = r.register(ctx, agent, requestID, enrollment)
	}
	if errors.Is(err, resource.ErrEnrollmentRejected) {
		// The agent is told nothing; whoever runs the server can read why.
		if refusal == "" {
			refusal = "the token is full or has just ended, or the agent has a host that did not come with it"
		}
		slog.Warn("join token refused an agent", "token", token.ID, "hostname", agent.Hostname, "reason", refusal)
		r.joins.countRefusal(ctx, token)
	}
	return registered, err
}

// register registers the agent, again when another join took the name of its
// host between the look and the write.
func (r *AgentRegistrar) register(ctx context.Context, agent resource.Agent, requestID string, enrollment resource.Enrollment) (registered resource.Agent, err error) {
	for range 3 {
		registered, err = r.agents.RegisterAgent(ctx, agent, requestID, enrollment)
		if !errors.Is(err, resource.ErrAlreadyExists) {
			break
		}
	}
	return registered, err
}

// refusesAgent says why the token lets no agent of this name in, "" when it
// may. What can change until the host is written is checked again there.
func (s *JoinTokenService) refusesAgent(ctx context.Context, token resource.JoinToken, hostname string) (string, error) {
	if token.Connector != resource.ConnectorAgent {
		return "the token is for servers reached over SSH", nil
	}
	if _, err := resource.JoinServerName(hostname); errors.Is(err, domain.ErrInvalidInput) {
		return "the machine's name cannot be the name of a host", nil
	}
	if !token.Usable(time.Now()) {
		return "the token has ended or was revoked", nil
	}
	if allowed, err := s.stillAllowed(ctx, token); err != nil {
		return "", err
	} else if !allowed {
		return "its maker is no longer an owner, or its environment was protected since", nil
	}
	err := s.usableEntry(ctx, token)
	if errors.Is(err, resource.ErrJoinEntryUnusable) {
		return "its access entry cannot be used any more", nil
	}
	return "", err
}

// writeAgentJoin makes the host of an agent, or finds the one it got with the
// token before. It runs in the transaction of the registration, in which the
// token is locked.
func (s *JoinTokenService) writeAgentJoin(ctx context.Context, tokenID string, agent resource.Agent, agentID string, boundHostID resource.ID) (resource.JoinedAgentHost, error) {
	none := resource.JoinedAgentHost{}
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: "join"})
	token, err := s.tokens.LockJoinToken(ctx, tokenID)
	if err != nil {
		return none, err
	}
	if !token.Usable(time.Now()) {
		return none, resource.ErrJoinRejected
	}
	joined := resource.JoinedAgentHost{HostID: boundHostID, TokenID: token.ID, TokenName: token.Name}
	if boundHostID != "" {
		// Its own host again, also when the token is full. An agent whose host
		// came in another way is refused: a token moves no host.
		from, err := s.tokens.TokenOfHost(ctx, token.WorkspaceID, boundHostID)
		if err != nil {
			return none, err
		}
		if from != token.ID {
			return none, resource.ErrJoinRejected
		}
		return joined, nil
	}
	if token.Hosts >= token.MaxHosts {
		return none, resource.ErrJoinRejected
	}
	name, err := resource.JoinServerName(agent.Hostname)
	if err != nil {
		return none, err
	}
	if name, err = s.freeHostName(ctx, token.WorkspaceID, name); err != nil {
		return none, err
	}
	// No address: the agent calls in, and nothing is ever dialed.
	host, err := resource.NewHost(token.WorkspaceID, token.EnvironmentID, name, token.Labels,
		resource.HostSpec{AccessProfileID: token.AccessProfileID}, time.Now().UTC())
	if err != nil {
		return none, err
	}
	if err := s.joinHosts.CreateHost(ctx, host); err != nil {
		return none, err
	}
	joined.HostID = host.Metadata.ID
	return joined, s.tokens.AddJoinHost(ctx, *token, *host, resource.JoinArrival{AgentID: agentID, Address: agent.Address})
}
