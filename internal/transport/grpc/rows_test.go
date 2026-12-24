package grpc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type row struct {
	command resource.AgentCommand
	claimed time.Time
}

// rows is an in-memory command queue for the transport tests. The SQL rules
// themselves are covered by the store and delivery contract tests.
type rows struct {
	resource.AgentDeliveryRepository
	mu     sync.Mutex
	queue  []*row
	nextID int
	queued func(string)
	// panicOnce makes the next GetQueuedAgentCommand panic.
	panicOnce bool
}

func (r *rows) add(c resource.AgentCommand) {
	r.mu.Lock()
	r.nextID++
	if c.CommandID == "" {
		c.CommandID = fmt.Sprintf("cmd-%010d", r.nextID)
	}
	r.queue = append(r.queue, &row{command: c})
	wake := r.queued
	r.mu.Unlock()
	if wake != nil {
		wake(c.AgentID)
	}
}

func (r *rows) find(id string) int {
	return slices.IndexFunc(r.queue, func(q *row) bool { return q.command.CommandID == id })
}

func (r *rows) OnAgentCommandQueued(f func(string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queued = f
}

func (r *rows) AddResultAck(_ context.Context, c resource.AgentCommand) error {
	r.add(c)
	return nil
}

func (r *rows) GetAgentCommand(context.Context, string, string) (resource.AgentCommand, error) {
	return resource.AgentCommand{}, resource.ErrAgentCommandNotFound
}

func (r *rows) GetQueuedAgentCommand(_ context.Context, agentID, id string) (resource.AgentCommand, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.panicOnce {
		r.panicOnce = false
		panic("rows: panic for the test")
	}
	if i := r.find(id); i >= 0 && r.queue[i].command.AgentID == agentID {
		return r.queue[i].command, nil
	}
	return resource.AgentCommand{}, resource.ErrAgentCommandNotFound
}

func (r *rows) RecordAgentSend(_ context.Context, c resource.AgentCommand, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.find(c.CommandID)
	if i < 0 {
		return false, nil
	}
	r.queue[i].command.Sends++
	r.queue[i].command.SentAt = now
	return true, nil
}

func (r *rows) MarkAgentCommandDelivered(_ context.Context, c resource.AgentCommand, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := r.find(c.CommandID); i >= 0 {
		r.queue = slices.Delete(r.queue, i, i+1)
	}
	return nil
}

func (r *rows) ClaimNextAgentCommand(_ context.Context, agentID, _ string, now, until time.Time) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.queue {
		if q.command.AgentID != agentID {
			continue
		}
		if q.claimed.After(now) {
			return "", false, nil // only the head
		}
		q.claimed = until
		return q.command.CommandID, true, nil
	}
	return "", false, nil
}

func (r *rows) ReleaseAgentClaim(_ context.Context, id, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := r.find(id); i >= 0 {
		r.queue[i].claimed = time.Time{}
	}
	return nil
}

func (r *rows) AgentsWithQueuedCommands(_ context.Context, ids []string, _ time.Time) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, q := range r.queue {
		if slices.Contains(ids, q.command.AgentID) {
			out = append(out, q.command.AgentID)
		}
	}
	return out, nil
}

func (r *rows) BindingCurrent(context.Context, resource.AgentCommand) (bool, error) { return true, nil }

func (r *rows) GetOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.Operation, error) {
	op := &resource.Operation{}
	op.Spec.Task.Name = "runtime.info"
	op.Spec.Task.Input = json.RawMessage(`{}`)
	op.Spec.Task.TimeoutSeconds = 1
	return op, nil
}

func (r *rows) RegisterDeliveryReplica(context.Context, string, string, time.Time, time.Time) error {
	return nil
}
func (r *rows) RemoveDeliveryReplica(context.Context, string) error { return nil }
func (r *rows) AgentQueueStats(context.Context, time.Time) (resource.AgentQueueStats, resource.AgentQueueStats, error) {
	return resource.AgentQueueStats{}, resource.AgentQueueStats{}, nil
}
