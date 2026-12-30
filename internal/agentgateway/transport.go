package agentgateway

import (
	"context"
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// This file is the surface the agent-facing transport
// (internal/transport/grpc, ADR-059) uses. The transport authenticates
// the caller; delivery is never exposed to it beyond NextCommand.

// ErrNotAuthorized reports a request whose signature, agent or lease does not
// check out. Callers answer it without detail.
var ErrNotAuthorized = resource.ErrAgentNotAuthorized

// ErrRateLimited reports an authenticated agent that sends too fast.
var ErrRateLimited = errors.New("agent is sending too fast")

// Register handles a signed registration; nil data means "send no answer".
// ErrNotAuthorized reports a refused client certificate.
// registered, when set, is told the agent ID once the agent is registered.
func (g *Gateway) Register(ctx context.Context, data []byte, cert ClientCert, registered func(agentID string)) ([]byte, error) {
	return g.handleRegister(ctx, data, cert, registered)
}

// Renew handles a signed lease renewal, with the same results as Register.
// ErrNotAuthorized also reports a renewal sent outside the allowed clock skew.
// allow, when set, is asked once the agent is authenticated and before the
// lease is renewed; false yields ErrRateLimited. ErrUnavailable reports a
// store that did not answer.
func (g *Gateway) Renew(ctx context.Context, data []byte, cert ClientCert, allow func(agentID string) bool) ([]byte, error) {
	return g.handleRenew(ctx, data, cert, allow)
}

// ClockError refuses a renewal of a known agent, signed by it and not revoked,
// whose time is outside the allowed skew. It is an ErrNotAuthorized; a
// transport may tell the agent the time of the server beside the refusal.
type ClockError struct{ ServerTime time.Time }

func (e *ClockError) Error() string { return "the agent's clock is wrong" }

// Unwrap makes it the same refusal as every other.
func (e *ClockError) Unwrap() error { return ErrNotAuthorized }

// withinClockSkew reports whether a signed request dated sentAt is recent
// enough to be the agent's own and not a captured one sent again.
func withinClockSkew(sentAt time.Time) bool {
	d := time.Since(sentAt)
	return d <= agentv1.MaxClockSkew && d >= -agentv1.MaxClockSkew
}

// liveAgent returns the agent when it is enrolled, not revoked and holds an
// unexpired lease, ErrNotAuthorized when it does not, and ErrUnavailable when
// the store did not answer.
func (g *Gateway) liveAgent(ctx context.Context, agentID string) (*resource.Agent, error) {
	agent, err := g.lookupAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if agent.RevokedAt != nil || !g.now().Before(agent.LeaseExpiresAt) {
		return nil, ErrNotAuthorized
	}
	return agent, nil
}

// workingAgent is liveAgent for an identity that may get work: not one that
// two machines use (ADR-134 §2). Results of work under way are still taken.
func (g *Gateway) workingAgent(ctx context.Context, agentID string) (*resource.Agent, error) {
	agent, err := g.liveAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if agent.SharedSince != nil {
		return nil, ErrNotAuthorized
	}
	return agent, nil
}

// ReceiveResult verifies a result signed by an enrolled agent that holds a
// live lease and hands it to the result handler. The agent identity is the
// signed agent ID: a result signed by agent A that names agent B fails the
// signature check against B's key.
// allow, when set, is asked once the agent is authenticated and before the
// result is processed; false yields ErrRateLimited.
func (g *Gateway) ReceiveResult(ctx context.Context, data []byte, cert ClientCert, allow func(agentID string) bool) error {
	var result agentv1.Result
	if _, err := g.openSigned(ctx, agentv1.KindResult, data, agentv1.MaxResultMessageBytes, &result, false); err != nil {
		g.metrics.results.WithLabelValues(outcomeOf(err)).Inc()
		return err
	}
	agent, err := g.liveAgent(ctx, result.AgentID)
	if err == nil {
		err = g.checkClientCert("result", cert, agent.PublicKey)
	}
	if err != nil {
		g.metrics.results.WithLabelValues(outcomeOf(err)).Inc()
		return err
	}
	if allow != nil && !allow(result.AgentID) {
		return ErrRateLimited
	}
	g.processResult(result) //nolint:contextcheck // a received result is stored even if the caller leaves
	return nil
}

// AuthenticateStream checks the request that opens a command stream: a
// renewal-shaped message signed by the agent key that names the agent's
// current lease and was sent within the allowed clock skew. A lease ID copied
// from a response is useless without the agent key, and a request that was read
// on the way is useless too: it is taken once. It returns the agent ID the
// stream is bound to.
func (g *Gateway) AuthenticateStream(ctx context.Context, data []byte, cert ClientCert) (string, error) {
	var request agentv1.RenewRequest
	signed, err := g.openSigned(ctx, agentv1.KindRenewRequest, data, agentv1.MaxControlMessageBytes, &request, false)
	if err != nil {
		return "", err
	}
	if !withinClockSkew(request.SentAt) {
		return "", ErrNotAuthorized
	}
	if err := g.checkClientCert("commands", cert, signed.PublicKey); err != nil {
		return "", err
	}
	// Taken before anything can refuse it: a stream that was not opened still
	// showed its request to whoever reads along, and it must be no renewal then.
	if err := g.takeStreamOpen(ctx, signed.ID, request.RequestID); err != nil {
		return "", err
	}
	agent, err := g.workingAgent(ctx, request.AgentID)
	if err != nil {
		return "", err
	}
	if agent.LeaseID != request.LeaseID {
		return "", ErrNotAuthorized
	}
	if err := g.provision(ctx, agent.ID); err != nil {
		return "", ErrUnavailable
	}
	return agent.ID, nil
}

// takeStreamOpen records a request that opens a stream, and refuses one that
// was taken before.
func (g *Gateway) takeStreamOpen(ctx context.Context, agentID, requestID string) error {
	storeCtx, cancel := context.WithTimeout(ctx, g.cfg.ConnectTimeout)
	defer cancel()
	err := g.store.TakeStreamOpen(storeCtx, agentID, requestID)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, resource.ErrRenewalRepeated):
		g.logger.Warn("agent command stream refused: the request was taken before", "agent_id", agentID)
		return ErrNotAuthorized
	case errors.Is(err, resource.ErrAgentRevoked):
		return ErrNotAuthorized
	}
	if ctx.Err() == nil { // else the caller left
		g.logger.Warn("could not record a stream open; the agent is told to try again", "agent_id", agentID, "error", err)
	}
	return ErrUnavailable
}

// CheckStream returns nil while an open stream may keep delivering: the agent
// is still enrolled, not revoked and its (renewed) lease has not expired.
// ErrNotAuthorized says that it may not, ErrUnavailable that nobody knows.
func (g *Gateway) CheckStream(ctx context.Context, agentID string) error {
	_, err := g.workingAgent(ctx, agentID)
	return err
}

// ControllerPublicKey is the key agents pin.
func (g *Gateway) ControllerPublicKey() ed25519.PublicKey {
	if public, ok := g.signer().Public().(ed25519.PublicKey); ok {
		return public
	}
	return nil
}
