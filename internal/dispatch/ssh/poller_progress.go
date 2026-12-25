package ssh

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// withProgress opens the kept output of the targets about to be polled. A
// target that finished meanwhile is left out, and so is one the database did
// not answer for: it is polled at its next turn.
func (p *poller) withProgress(ctx context.Context, targets []resource.DetachedTarget) []resource.DetachedTarget {
	due := make([]resource.DetachedTarget, 0, len(targets))
	for _, target := range targets {
		live, err := p.a.detached.GetTargetLive(ctx, target.WorkspaceID, target.OperationID, target.HostID)
		switch {
		case errors.Is(err, resource.ErrOperationFinished):
			continue
		case err != nil && !errors.Is(err, resource.ErrTargetUnreadable):
			if ctx.Err() == nil {
				p.a.sink.Logger.Warn("read detached progress failed", "operation_id", target.OperationID, "host_id", target.HostID, "error", err)
			}
			p.schedule(target, time.Now(), false)
			continue
		case err != nil || target.Unreadable:
			if err == nil {
				err = resource.ErrTargetUnreadable // the launch handle
			}
			p.a.sink.Metrics.Polls.WithLabelValues("unreadable").Inc()
			p.a.sink.Logger.Warn("detached run cannot be read; it ends at its deadline",
				"operation_id", target.OperationID, "host_id", target.HostID, "deadline", target.Launch.Deadline, "error", err)
			target.Unreadable = true
		}
		target.Live = live
		due = append(due, target)
	}
	return due
}

// waitUnreadable ends an unreadable target once an unreachable one would end,
// and reports whether it did. What cannot be read is replaced first: the
// Operation could never be read, and so never finish, with it. If that fails,
// for example because the key service is down, the target keeps waiting.
func (p *poller) waitUnreadable(ctx context.Context, target resource.DetachedTarget) bool {
	now := time.Now().UTC()
	if o := p.unreachable(target, now); o.state == "" {
		p.schedule(target, now, false)
		return false
	}
	persist := context.WithoutCancel(ctx)
	key := resource.OperationKey{WorkspaceID: target.WorkspaceID, ID: target.OperationID}
	err := p.a.detached.RecordTargetLaunch(persist, key.WorkspaceID, key.ID, target.HostID, target.Launch)
	if err == nil {
		err = p.a.detached.UpdateTargetLive(persist, key.WorkspaceID, key.ID, target.HostID, target.Live)
	}
	if err != nil {
		if !errors.Is(err, resource.ErrOperationFinished) {
			p.a.sink.Logger.Warn("replace unreadable detached run failed", "operation_id", key.ID, "host_id", target.HostID, "error", err)
		}
		p.schedule(target, now, false)
		return false
	}
	p.a.sink.Complete(persist, key, target.HostID, resource.TargetLost, target.Live.Result(nil, resource.ErrorClassOutcomeUnknown))
	p.a.sink.Metrics.Lost.Inc()
	return true
}
