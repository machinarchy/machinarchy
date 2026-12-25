package ssh

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/leasekeep"
)

// PollConfig tunes the detached-target poller. Zero values take defaults.
type PollConfig struct {
	// MinInterval and MaxInterval bound how often one target is polled: the
	// interval grows from MinInterval with the target's age (5 s for the
	// first minute) up to MaxInterval (30 s).
	MinInterval time.Duration
	MaxInterval time.Duration
	// Tick is how often the poller looks for due targets (1 s).
	Tick time.Duration
	// HostConcurrency bounds hosts polled at once (16).
	HostConcurrency int
	// CallTimeout bounds one SSH session (60 s).
	CallTimeout time.Duration
	// LaunchConfirmGrace is how long an unconfirmed launch may stay
	// invisible on the host before it counts as never started (2 min).
	LaunchConfirmGrace time.Duration
	// TimeoutGrace is how long past its deadline a command may run before
	// the poller cancels it itself (60 s; the host-side watchdog acts at the
	// deadline).
	TimeoutGrace time.Duration
	// UnreachableGrace: a target whose host cannot be reached becomes Lost
	// once its deadline plus this grace has passed, or this long after an
	// Operation cancel (5 min).
	UnreachableGrace time.Duration
}

func (c PollConfig) withDefaults() PollConfig {
	set := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	set(&c.MinInterval, 5*time.Second)
	set(&c.MaxInterval, 30*time.Second)
	set(&c.Tick, time.Second)
	set(&c.CallTimeout, 60*time.Second)
	set(&c.LaunchConfirmGrace, 2*time.Minute)
	set(&c.TimeoutGrace, 60*time.Second)
	set(&c.UnreachableGrace, 5*time.Minute)
	if c.HostConcurrency <= 0 {
		c.HostConcurrency = 16
	}
	return c
}

// hostLeaseTTL is how long a host stays with its poller without a renewal.
const hostLeaseTTL = 2 * time.Minute

type targetKey struct {
	operation resource.ID
	host      resource.ID
}

type hostKey struct {
	workspace domain.WorkspaceID
	host      resource.ID
}

type poller struct {
	a        *Adapter
	cfg      PollConfig
	now      func() time.Time // dates the detached Host lease
	mu       sync.Mutex
	nextPoll map[targetKey]time.Time
	inFlight map[hostKey]bool
}

func (a *Adapter) runPoller(ctx context.Context) {
	p := &poller{a: a, cfg: a.deps.Poll.withDefaults(), now: time.Now,
		nextPoll: map[targetKey]time.Time{}, inFlight: map[hostKey]bool{}}
	slots := make(chan struct{}, p.cfg.HostConcurrency)
	var wg sync.WaitGroup
	defer wg.Wait()
	ticker := time.NewTicker(p.cfg.Tick)
	defer ticker.Stop()
	for {
		p.tick(ctx, slots, &wg)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// tick dispatches one poll per host that has due targets and is not being
// polled already.
func (p *poller) tick(ctx context.Context, slots chan struct{}, wg *sync.WaitGroup) {
	targets, err := p.a.detached.ListDetachedTargets(ctx, 5000)
	if err != nil {
		if ctx.Err() == nil {
			p.a.sink.Logger.Warn("list detached targets failed", "error", err)
		}
		return
	}
	p.a.sink.Metrics.RunningTargets.Set(float64(len(targets)))
	now := time.Now()
	groups := map[hostKey][]resource.DetachedTarget{}
	seen := map[targetKey]bool{}
	p.mu.Lock()
	for _, target := range targets {
		key := targetKey{target.OperationID, target.HostID}
		seen[key] = true
		if next, ok := p.nextPoll[key]; ok && now.Before(next) {
			continue
		}
		host := hostKey{target.WorkspaceID, target.HostID}
		if !p.inFlight[host] {
			groups[host] = append(groups[host], target)
		}
	}
	for key := range p.nextPoll {
		if !seen[key] {
			delete(p.nextPoll, key) // finished
		}
	}
	for host := range groups {
		p.inFlight[host] = true
	}
	p.mu.Unlock()
	hosts := make([]hostKey, 0, len(groups))
	for host := range groups {
		hosts = append(hosts, host)
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].host < hosts[j].host })
	for _, host := range hosts {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			p.mu.Lock()
			for _, h := range hosts {
				delete(p.inFlight, h)
			}
			p.mu.Unlock()
			return
		}
		wg.Add(1)
		go func(host hostKey, targets []resource.DetachedTarget) {
			defer wg.Done()
			defer func() { <-slots }()
			defer func() { p.mu.Lock(); delete(p.inFlight, host); p.mu.Unlock() }()
			defer p.isolatePollPanic(host, targets)
			p.pollHost(ctx, host, targets)
		}(host, groups[host])
	}
}

// isolatePollPanic keeps a panic while polling one host from ending the
// process. The targets are polled again at their normal interval (not on the
// next tick), and a host that keeps panicking shows in the log and the
// panics metric; its targets end through their own deadline.
func (p *poller) isolatePollPanic(host hostKey, targets []resource.DetachedTarget) {
	recovered := recover()
	if recovered == nil {
		return
	}
	p.a.sink.Metrics.Panics.Inc()
	p.a.sink.Logger.Error("detached poll panicked", "host_id", host.host, "targets", len(targets),
		"panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
	now := time.Now()
	for _, target := range targets {
		p.schedule(target, now, false)
	}
}

func (p *poller) schedule(target resource.DetachedTarget, now time.Time, immediately bool) {
	interval := p.cfg.MinInterval
	if age := now.Sub(target.Launch.LaunchedAt); age > time.Minute {
		interval = max(p.cfg.MinInterval, min(p.cfg.MaxInterval, age/12))
	}
	next := now.Add(interval)
	if immediately {
		next = now
	}
	p.mu.Lock()
	p.nextPoll[targetKey{target.OperationID, target.HostID}] = next
	p.mu.Unlock()
}

// pollHost runs one status session per due target of the host, then the cancels and cleanups they
// need, and finishes Operations whose last target ended.
func (p *poller) pollHost(ctx context.Context, host hostKey, targets []resource.DetachedTarget) {
	started := time.Now()
	defer func() { p.a.sink.Metrics.PollDuration.Observe(time.Since(started).Seconds()) }()
	if p.a.deps.Leases != nil {
		held, release, ok := p.holdHost(ctx, host)
		if !ok {
			return // another worker polls this host
		}
		defer release()
		ctx = held
	}
	type batchKey struct {
		profile  resource.ID
		revision uint64
	}
	batches := map[batchKey][]resource.DetachedTarget{}
	finished := map[resource.OperationKey]bool{}
	for _, target := range p.withProgress(ctx, targets) {
		if target.Unreadable {
			if p.waitUnreadable(ctx, target) {
				finished[resource.OperationKey{WorkspaceID: target.WorkspaceID, ID: target.OperationID}] = true
			}
			continue
		}
		key := batchKey{target.AccessProfileID, target.AccessProfileRevision}
		batches[key] = append(batches[key], target)
	}
	for key, batch := range batches {
		for opKey := range p.pollBatch(ctx, host, key.profile, key.revision, batch) {
			finished[opKey] = true
		}
	}
	for opKey := range finished {
		p.a.sink.WakeOperation(opKey)
	}
}

// holdHost takes the host's poll lease and keeps it for as long as the poll
// lasts, however slow the host is. The returned context ends before the lease
// does when it cannot be renewed.
func (p *poller) holdHost(ctx context.Context, host hostKey) (context.Context, func(), bool) {
	sent := time.Now()
	lease, acquired, err := p.a.deps.Leases.AcquireResourceLease(ctx, resource.Lease{Kind: "detached-host",
		WorkspaceID: host.workspace, ID: string(host.host), Owner: p.a.sink.Owner}, p.now(), hostLeaseTTL)
	if err != nil || !acquired {
		return ctx, nil, false
	}
	warn := func(err error) {
		p.a.sink.Logger.Warn("renew detached poll lease failed", "host_id", host.host, "error", err)
	}
	held, kept := leasekeep.Start(ctx, leasekeep.Config{TTL: hostLeaseTTL, Every: hostLeaseTTL / 4, Failed: warn, Lost: warn,
		Renew: func(ctx context.Context) error {
			_, ok, err := p.a.deps.Leases.RenewResourceLease(ctx, lease, p.now(), hostLeaseTTL)
			if err == nil && !ok {
				return leasekeep.ErrGone
			}
			return err
		}}, sent.Add(hostLeaseTTL))
	release := func() {
		kept.Stop()
		if err := p.a.deps.Leases.ReleaseResourceLease(context.WithoutCancel(ctx), lease); err != nil {
			p.a.sink.Logger.Warn("release detached poll lease failed", "error", err)
		}
	}
	return core.WithReportLimit(held, kept.Until), release, true
}

// outcome of one target after a poll.
type outcome struct {
	target resource.DetachedTarget
	state  resource.TargetState // "" while it keeps running
	result *resource.TargetResult
	cancel string // "cancelled" or "timeout": send a cancel
	clean  bool   // remove the directory on the host
	soon   bool   // poll again on the next tick
	// relaunch: the launch was cut off before it started anything; launch
	// it again (the executor starts a target at most once).
	relaunch bool
}

//nolint:gocognit // predates the limit; split when next reworked
func (p *poller) pollBatch(ctx context.Context, hk hostKey, profileID resource.ID, revisionNumber uint64, batch []resource.DetachedTarget) map[resource.OperationKey]bool {
	now := time.Now().UTC()
	persist := context.WithoutCancel(ctx)
	host, hostErr := p.a.deps.Hosts.GetHost(ctx, hk.workspace, hk.host)
	revision, revisionErr := p.a.deps.Profiles.GetAccessProfileRevision(ctx, hk.workspace, profileID, revisionNumber)
	var statuses map[targetKey]agentv1.ExecReply
	var masker *resource.OutputMasker
	var pollErr error
	switch {
	case hostErr != nil || revisionErr != nil:
		pollErr = errors.Join(hostErr, revisionErr)
	case host.Spec.AccessTarget.Endpoint != batch[0].Launch.Endpoint:
		pollErr = errors.New("the Host's endpoint changed since the launch")
	default:
		// Without the credential no output can be masked, so none is read.
		masker, pollErr = p.a.masker(ctx, host, revision, batch[0].OperationID)
		if pollErr == nil {
			defer masker.Wipe()
			statuses, pollErr = p.status(ctx, host, revision, batch, masker.Edge())
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if pollErr != nil {
		p.a.sink.Metrics.Polls.WithLabelValues("unreachable").Inc()
		// Have the Control Manager look at the Host: it is unreachable or its
		// host key changed (AUDIT G-13C-01).
		p.a.recheckAfterConnectionFailure(ctx, hk.workspace, hk.host, pollErr)
	} else {
		p.a.sink.Metrics.Polls.WithLabelValues("ok").Inc()
	}
	outcomes := make([]outcome, 0, len(batch))
	for _, target := range batch {
		status, ok := statuses[targetKey{target.OperationID, target.HostID}]
		if !ok {
			outcomes = append(outcomes, p.unreachable(target, now))
			continue
		}
		outcomes = append(outcomes, p.observe(persist, target, status, masker, now))
	}
	// Cancels first, then results, cleanups, and finally the Operations: the
	// credential authorizer needs the Operation active.
	for i := range outcomes {
		if outcomes[i].cancel == "" {
			continue
		}
		if _, ok := statuses[targetKey{outcomes[i].target.OperationID, outcomes[i].target.HostID}]; !ok {
			continue
		}
		if err := p.act(ctx, host, revision, outcomes[i].target, agentv1.ExecActionCancel); err != nil {
			p.a.sink.Logger.Warn("send detached cancel failed", "host_id", hk.host, "error", err)
			continue
		}
		sent := now
		outcomes[i].target.Live.CancelSentAt, outcomes[i].target.Live.CancelReason = &sent, outcomes[i].cancel
	}
	// Clean up finished targets on the host before recording their results:
	// the credential authorizer only serves active Operations, and recording
	// the last target finishes the Operation. If the poller stopped between
	// the two, the next poll finds the directory missing and reports Lost:
	// an honest "unknown", never a guessed result.
	for _, o := range outcomes {
		if o.state == "" || !o.clean {
			continue
		}
		if err := p.act(ctx, host, revision, o.target, agentv1.ExecActionCleanup); err != nil {
			// The executor's sweep removes it after the retention period.
			p.a.sink.Logger.Info("detached cleanup failed; the host sweep will remove it", "host_id", hk.host, "error", err)
		}
	}
	finished := map[resource.OperationKey]bool{}
	for _, o := range outcomes {
		if o.relaunch {
			p.relaunch(ctx, o.target)
			p.schedule(o.target, now, false)
			continue
		}
		storeLive := func(what string) {
			if err := p.a.detached.UpdateTargetLive(persist, o.target.WorkspaceID, o.target.OperationID, o.target.HostID, o.target.Live); err != nil &&
				!errors.Is(err, resource.ErrOperationFinished) {
				p.a.sink.Logger.Warn("store "+what+" failed", "operation_id", o.target.OperationID, "error", err)
			}
		}
		if o.state == "" {
			storeLive("detached progress")
			p.schedule(o.target, now, o.soon)
			continue
		}
		// Keep the final capture: the output endpoint serves it by offset.
		storeLive("final detached output")
		p.a.sink.Complete(persist, resource.OperationKey{WorkspaceID: o.target.WorkspaceID, ID: o.target.OperationID}, o.target.HostID, o.state, o.result)
		if o.state == resource.TargetLost {
			p.a.sink.Metrics.Lost.Inc()
		}
		finished[resource.OperationKey{WorkspaceID: o.target.WorkspaceID, ID: o.target.OperationID}] = true
	}
	return finished
}

// exec sends one request about a detached target within CallTimeout.
func (p *poller) exec(ctx context.Context, host *resource.Host, revision *resource.AccessProfileRevision, target resource.DetachedTarget,
	action agentv1.ExecAction, query *agentv1.ExecStatusQuery) (agentv1.ExecReply, error) {
	callCtx, cancel := context.WithTimeout(ctx, p.cfg.CallTimeout)
	defer cancel()
	// The executor finds the target by Operation and Host, under the state
	// root it was launched with, even if the profile has since changed.
	pinned := *revision
	settings := resource.ExecutionSettings{}
	if pinned.Spec.Execution != nil {
		settings = *pinned.Spec.Execution
	}
	settings.StateRoot = target.Launch.Root
	pinned.Spec.Execution = &settings
	return p.a.deps.Executor.Exec(callCtx, host, &pinned, string(target.OperationID), agentv1.ExecRequest{
		OperationID: string(target.OperationID), TargetID: string(target.HostID), Attempt: max(target.Launch.Attempt, 1),
		Action: action, Status: query})
}

// act sends a cancel or a cleanup.
func (p *poller) act(ctx context.Context, host *resource.Host, revision *resource.AccessProfileRevision, target resource.DetachedTarget,
	action agentv1.ExecAction) error {
	reply, err := p.exec(ctx, host, revision, target, action, nil)
	switch {
	case err != nil:
		return err
	case reply.Refusal != nil:
		return errors.New("the executor refused: " + reply.Refusal.Code)
	case reply.Ack == agentv1.ExecAckBusy:
		return errors.New("the executor is still running the target")
	}
	return nil
}

// status asks for each target of a batch. A target missing from the result was
// not answered; a Host that cannot be reached ends the round at once.
func (p *poller) status(ctx context.Context, host *resource.Host, revision *resource.AccessProfileRevision, batch []resource.DetachedTarget,
	edge int) (map[targetKey]agentv1.ExecReply, error) {
	statuses := make(map[targetKey]agentv1.ExecReply, len(batch))
	for _, target := range batch {
		reply, err := p.exec(ctx, host, revision, target, agentv1.ExecActionStatus,
			&agentv1.ExecStatusQuery{StdoutFrom: target.Live.Stdout.NextFrom(edge), StderrFrom: target.Live.Stderr.NextFrom(edge)})
		if err == nil && reply.Refusal != nil {
			p.a.sink.Logger.Warn("detached status refused", "host_id", target.HostID, "operation_id", target.OperationID, "reason", reply.Refusal.Code)
			continue
		}
		if err != nil {
			if len(statuses) > 0 {
				break // keep what was already read
			}
			return nil, err
		}
		statuses[targetKey{target.OperationID, target.HostID}] = reply
	}
	return statuses, nil
}

// observe decides what a status reply means for one target.
//
//nolint:gocognit // predates the limit; split when next reworked
func (p *poller) observe(ctx context.Context, target resource.DetachedTarget, status agentv1.ExecReply, masker *resource.OutputMasker, now time.Time) outcome {
	o := outcome{target: target}
	live := &o.target.Live
	contact := now
	live.LastContactAt, live.Polls = &contact, live.Polls+1
	// Only an exited command's output is complete: a lost one may still be
	// writing, so its last bytes stay held back.
	final := status.State == agentv1.ExecStateExited
	apply := func(capture *resource.StreamCapture, stream *agentv1.ExecStream) {
		switch {
		case stream != nil:
			capture.ApplyMasked(masker, stream.From, stream.Size, stream.Data, final)
		case final:
			capture.ApplyMasked(masker, 0, 0, nil, true)
		}
	}
	apply(&live.Stdout, status.Stdout)
	apply(&live.Stderr, status.Stderr)
	finish := func(state resource.TargetState, code *int, class resource.ErrorClass, clean bool) outcome {
		o.state, o.result, o.clean = state, live.Result(code, class), clean
		return o
	}
	if !target.Launch.Confirmed() && status.State != agentv1.ExecStateMissing {
		// The launch reply was lost but the command did start: adopt it.
		confirmed := target.Launch
		confirmed.Mode = "adopted"
		if err := p.a.detached.RecordTargetLaunch(ctx, target.WorkspaceID, target.OperationID, target.HostID, confirmed); err == nil {
			o.target.Launch = confirmed
		}
	}
	switch status.State { //nolint:exhaustive // a running task falls through to the checks below
	case agentv1.ExecStateMissing:
		if !target.Launch.Confirmed() {
			if now.Sub(target.Launch.LaunchedAt) < p.cfg.LaunchConfirmGrace {
				return o // the launch may still appear
			}
			if target.Launch.Attempt < resource.MaxLaunchAttempts && target.OperationState == resource.OperationRunning {
				o.relaunch = true
				return o
			}
			return finish(resource.TargetFailed, nil, resource.ErrorClassLaunchFailed, false)
		}
		return finish(resource.TargetLost, nil, resource.ErrorClassStateMissing, false)
	case agentv1.ExecStateUnsupported:
		return finish(resource.TargetLost, nil, resource.ErrorClassRunnerVersionUnsupported, false)
	case agentv1.ExecStateLost:
		return finish(resource.TargetLost, nil, resource.ErrorClassSupervisorLost, true)
	case agentv1.ExecStateExited:
		if !live.Stdout.CaughtUp() || !live.Stderr.CaughtUp() {
			o.soon = true // read the rest of the output first
			return o
		}
		code := *status.ExitCode
		switch {
		case status.Cancelled && live.CancelReason != "timeout":
			return finish(resource.TargetCancelled, &code, resource.ErrorClassCancelled, true)
		case status.TimedOut || live.CancelReason == "timeout":
			return finish(resource.TargetTimedOut, &code, resource.ErrorClassTimeout, true)
		case code == 0:
			return finish(resource.TargetSucceeded, &code, "", true)
		default:
			return finish(resource.TargetFailed, &code, "", true)
		}
	}
	// Running.
	resend := live.CancelSentAt != nil && now.Sub(*live.CancelSentAt) > 2*time.Minute
	switch {
	case target.OperationState == resource.OperationCancelRequested && (live.CancelSentAt == nil || resend):
		o.cancel = "cancelled"
	case now.After(target.Launch.Deadline.Add(p.cfg.TimeoutGrace)) && (live.CancelSentAt == nil || resend):
		o.cancel = "timeout" // the host-side watchdog did not act
	}
	if live.CancelReason != "" && o.cancel != "" {
		o.cancel = live.CancelReason // keep the first reason when resending
	}
	return o
}

// unreachable decides what a failed poll means for one target.
func (p *poller) unreachable(target resource.DetachedTarget, now time.Time) outcome {
	o := outcome{target: target}
	lastContact := target.Launch.LaunchedAt
	if target.Live.LastContactAt != nil {
		lastContact = *target.Live.LastContactAt
	}
	switch {
	case now.After(target.Launch.Deadline.Add(p.cfg.UnreachableGrace)):
		o.state, o.result = resource.TargetLost, target.Live.Result(nil, resource.ErrorClassUnreachable)
	case target.OperationState == resource.OperationCancelRequested && now.Sub(lastContact) > p.cfg.UnreachableGrace:
		o.state, o.result = resource.TargetLost, target.Live.Result(nil, resource.ErrorClassUnreachableDuringCancel)
	}
	return o
}

// relaunch launches a target again whose previous launch never started.
func (p *poller) relaunch(ctx context.Context, target resource.DetachedTarget) {
	key := resource.OperationKey{WorkspaceID: target.WorkspaceID, ID: target.OperationID}
	op, err := p.a.sink.Operations.GetOperation(ctx, key.WorkspaceID, key.ID)
	if err != nil || op.Status.State != resource.OperationRunning {
		return
	}
	for _, spec := range op.Spec.Targets {
		if spec.HostID == target.HostID {
			p.a.sink.Metrics.Launches.WithLabelValues("relaunched").Inc()
			p.a.launchTarget(ctx, ctx, key, op, spec, target.Launch.Attempt+1)
			return
		}
	}
}
