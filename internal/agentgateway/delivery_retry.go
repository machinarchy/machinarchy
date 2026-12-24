package agentgateway

import (
	"context"
	"sync"
	"time"
)

// A command that cannot be prepared (its Operation or its secrets cannot be
// read) is tried again after firstPrepareRetry, then twice as long each time
// up to maxPrepareRetry. The pause must stay well under the time after which
// the database engine forgets an idle agent.
const (
	firstPrepareRetry = time.Second
	maxPrepareRetry   = 30 * time.Second
)

// pause holds back one agent's queue after its head could not be prepared.
type pause struct {
	commandID string
	length    time.Duration
	until     time.Time
}

// pauses are the agents whose head waits for its next try. They are kept in
// memory: the row stays queued and unclaimed, so another replica that gets the
// agent's stream tries at once.
type pauses struct {
	mu     sync.Mutex
	agents map[string]pause
}

// failed records a failed try and returns the time to the next one. A command
// that expires sooner ends the pause, so the ones behind it do not wait.
func (p *pauses) failed(agentID, commandID string, expires, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := pause{commandID: commandID, length: firstPrepareRetry}
	if last, ok := p.agents[agentID]; ok && last.commandID == commandID {
		next.length = min(2*last.length, maxPrepareRetry)
	}
	next.until = now.Add(next.length)
	if !expires.IsZero() && expires.Before(next.until) {
		next.until = expires
	}
	if p.agents == nil {
		p.agents = map[string]pause{}
	}
	p.agents[agentID] = next
	return max(next.until.Sub(now), 0)
}

// settled ends the pause of commandID, which was prepared or needs no sending.
// Another command (a cancel goes before the paused one) leaves it as it is.
func (p *pauses) settled(agentID, commandID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.agents[agentID].commandID == commandID {
		delete(p.agents, agentID)
	}
}

// remaining is how long the agent's queue still waits.
func (p *pauses) remaining(agentID string, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(p.agents[agentID].until.Sub(now), 0)
}

// forget drops the agents that did not come back for their next try.
func (p *pauses) forget(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, last := range p.agents {
		if now.Sub(last.until) > maxPrepareRetry {
			delete(p.agents, id)
		}
	}
}

// waitFor returns after d or when ctx ends.
func waitFor(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
