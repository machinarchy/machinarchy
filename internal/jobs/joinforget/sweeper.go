// Package joinforget removes hosts that are gone: those that came in with a
// join token that says after how long, and that have not answered for so long
// (ADR-129 §5). The machine is never touched.
//
// Each pass asks every watched host itself, so the answer does not depend on how
// often hosts are probed. Only time in which Machinarchy was running and asking
// counts: a pass adds the time since the one before, and only for a host that
// gives no answer now. A pause longer than maxGap adds nothing, so a server that was off
// for a week forgets nobody when it starts.
package joinforget

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

const (
	interval = 15 * time.Minute
	// maxGap is the longest time one pass can count.
	maxGap = 2 * interval
	batch  = 200
	// checks is how many hosts a pass asks at once, and checkTimeout how long
	// it waits for one.
	checks       = 8
	checkTimeout = 30 * time.Second
	// witnesses is how many hosts that are not watched are asked when no
	// watched one answers.
	witnesses = 3
	// manySilent is how many silent hosts, when they are also most of the
	// watched ones, look like a fault of a network rather than gone servers.
	manySilent = 3
)

// Hosts reads and removes hosts.
type Hosts interface {
	GetHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Host, error)
	DeleteHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expectedRevision uint64) error
	ListHosts(ctx context.Context, filter resource.HostListFilter) ([]resource.Host, error)
}

// Checker checks a host now, without storing what it finds.
type Checker interface {
	ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error)
}

// Stores are what the job works on; it needs all of them.
type Stores struct {
	Joined resource.JoinForgetStore
	Hosts  Hosts
	// InOneStep runs the removal and the audit in one transaction.
	InOneStep func(ctx context.Context, what string, run func(context.Context) error) error
}

// Sweeper watches the hosts that may be forgotten. Several replicas may run
// it: time is counted from the last look of any of them.
type Sweeper struct {
	stores    Stores
	checker   Checker
	logger    *slog.Logger
	now       func() time.Time
	every     time.Duration
	forgotten prometheus.Counter
	held      prometheus.Counter
	failures  prometheus.Counter
	panics    *telemetry.JobPanics
}

// New builds a Sweeper. registerer and logger may be nil.
func New(stores Stores, checker Checker, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if stores.Joined == nil || stores.Hosts == nil || stores.InOneStep == nil {
		return nil, errors.New("forgetting hosts needs the joined hosts, the hosts and transactions")
	}
	if checker == nil {
		return nil, errors.New("forgetting hosts needs a check of them")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{stores: stores, checker: checker, logger: logger, now: time.Now, every: interval,
		forgotten: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_hosts_forgotten_total",
			Help: "Hosts removed because they did not answer for as long as their join token allows."}),
		held: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_forget_held_total",
			Help: "Passes that counted no silence because no SSH host answered or most watched hosts were silent: a network may be down."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_forget_failures_total",
			Help: "Passes over the joined hosts that failed and will be repeated."}),
		panics: telemetry.NewJobPanics(registerer, logger, "join-forget")}
	telemetry.MustRegister(registerer, s.forgotten, s.held, s.failures)
	return s, nil
}

// Start runs until ctx ends. A failed pass is logged and repeated.
func (s *Sweeper) Start(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		if err := s.panics.Catch(ctx, func(ctx context.Context) error { return s.At(ctx, s.now()) }); err != nil && ctx.Err() == nil {
			s.failures.Inc()
			s.logger.Error("forgetting silent hosts failed", "error", err)
		}
		timer.Reset(s.every)
	}
}

// At runs one pass at now. A host that fails does not keep the others from
// their turn.
func (s *Sweeper) At(ctx context.Context, now time.Time) error {
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: "join"})
	p := &pass{sweeper: s, now: now, network: map[domain.WorkspaceID]bool{}}
	failed := p.ask(ctx)
	for _, w := range p.watched {
		if err := p.look(ctx, w); err != nil {
			failed = errors.Join(failed, fmt.Errorf("host %s: %w", w.joined.HostID, err))
		}
	}
	if p.held {
		s.held.Inc()
		s.logger.Warn("no SSH host answers, or most watched hosts are silent: none of them is counted or removed; check the network, or remove gone hosts yourself")
	}
	return failed
}

// pass is one run over the joined hosts.
type pass struct {
	sweeper *Sweeper
	now     time.Time
	watched []*watched
	// network keeps whether an SSH host of the workspace answers.
	network map[domain.WorkspaceID]bool
	held    bool
}

// watched is a host that may be forgotten and what it just answered.
type watched struct {
	joined   resource.JoinedHost
	host     *resource.Host
	answer   resource.ProbeAnswer
	calledIn bool
}

// ask reads every watched host and checks it.
func (p *pass) ask(ctx context.Context) error {
	s := p.sweeper
	var failed error
	for after := resource.ID(""); ; {
		page, err := s.stores.Joined.ListForgettableHosts(ctx, after, batch)
		if err != nil {
			return errors.Join(failed, err)
		}
		for _, joined := range page {
			after = joined.HostID
			host, err := s.stores.Hosts.GetHost(ctx, joined.WorkspaceID, joined.HostID)
			switch {
			case errors.Is(err, resource.ErrHostNotFound):
			case err != nil:
				failed = errors.Join(failed, fmt.Errorf("host %s: %w", joined.HostID, err))
			default:
				p.watched = append(p.watched, &watched{joined: joined, host: host})
			}
		}
		if len(page) < batch {
			break
		}
	}
	var wait sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, checks)
	for _, w := range p.watched {
		slots <- struct{}{}
		wait.Add(1)
		go func() {
			defer func() { <-slots; wait.Done() }()
			if err := s.panics.Catch(ctx, func(ctx context.Context) (err error) {
				w.answer, w.calledIn, err = s.check(ctx, w.host)
				return err
			}); err != nil {
				mu.Lock()
				defer mu.Unlock()
				failed = errors.Join(failed, fmt.Errorf("check host %s: %w", w.joined.HostID, err))
			}
		}()
	}
	wait.Wait()
	return failed
}

// check asks the host now; nothing it finds is stored. calledIn says that an
// agent answered, which called in itself.
func (s *Sweeper) check(ctx context.Context, host *resource.Host) (resource.ProbeAnswer, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	// The checker may write to what it reads; the revision to delete stays.
	asked := *host
	found, err := s.checker.ReconcileHost(ctx, &asked)
	if err != nil {
		return resource.ProbeSaysNothing, false, err
	}
	return resource.AnswerOf(found.Conditions), calledIn(found.Conditions), nil
}

// look counts what one host answered and removes it when it has been silent for
// too long.
func (p *pass) look(ctx context.Context, w *watched) error {
	s, joined := p.sweeper, w.joined
	unanswered := joined.Unanswered
	switch w.answer {
	case resource.ProbeAnswered:
		unanswered = 0
	case resource.ProbeUnanswered:
		up, err := p.networkUp(ctx, joined.WorkspaceID)
		if err != nil {
			return err
		}
		if !up || p.mostSilent(joined.WorkspaceID) {
			p.held = true
			break
		}
		if joined.CheckedAt != nil {
			if since := p.now.Sub(*joined.CheckedAt); since > 0 && since <= maxGap {
				unanswered += since
			}
		}
		if unanswered >= joined.ForgetAfter {
			joined.Unanswered = unanswered
			return s.forget(ctx, joined, w.host)
		}
	case resource.ProbeSaysNothing:
	}
	return s.stores.Joined.RecordJoinHostCheck(ctx, joined, unanswered, p.now)
}

// mostSilent reports whether so much of the workspace's watched hosts is silent
// that part of a network may be down.
func (p *pass) mostSilent(workspaceID domain.WorkspaceID) bool {
	all, silent := 0, 0
	for _, w := range p.watched {
		if w.joined.WorkspaceID != workspaceID {
			continue
		}
		all++
		if w.answer == resource.ProbeUnanswered {
			silent++
		}
	}
	return silent >= manySilent && silent*2 > all
}

// networkUp reports whether an SSH host answers now. Without one, the silence
// of the others may be the fault of this server's own network. An agent calls
// in itself, so it shows nothing about that.
func (p *pass) networkUp(ctx context.Context, workspaceID domain.WorkspaceID) (bool, error) {
	if up, known := p.network[workspaceID]; known {
		return up, nil
	}
	seen := map[resource.ID]bool{}
	for _, w := range p.watched {
		if w.joined.WorkspaceID != workspaceID {
			continue
		}
		seen[w.joined.HostID] = true
		if w.answer == resource.ProbeAnswered && !w.calledIn {
			p.network[workspaceID] = true
			return true, nil
		}
	}
	up, err := p.askWitnesses(ctx, workspaceID, seen)
	if err == nil {
		p.network[workspaceID] = up
	}
	return up, err
}

// askWitnesses checks a few hosts that answered their last probe and are not
// among seen. The stored probe only chooses whom to ask.
func (p *pass) askWitnesses(ctx context.Context, workspaceID domain.WorkspaceID, seen map[resource.ID]bool) (bool, error) {
	asked := 0
	for after := resource.ID(""); ; {
		hosts, err := p.sweeper.stores.Hosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: workspaceID, After: after, Limit: resource.MaxPageSize})
		if err != nil {
			return false, err
		}
		for i := range hosts {
			host := &hosts[i]
			after = host.Metadata.ID
			if seen[host.Metadata.ID] || resource.AnswerOf(host.Status.Conditions) != resource.ProbeAnswered || calledIn(host.Status.Conditions) {
				continue
			}
			answer, agent, err := p.sweeper.check(ctx, host)
			if err != nil {
				return false, err
			}
			if answer == resource.ProbeAnswered && !agent {
				return true, nil
			}
			if asked++; asked == witnesses {
				return false, nil
			}
		}
		if len(hosts) < resource.MaxPageSize {
			return false, nil
		}
	}
}

func calledIn(conditions []resource.Condition) bool {
	return slices.ContainsFunc(conditions, func(c resource.Condition) bool {
		return c.Type == "Reachable" && c.Reason == "AgentConnected"
	})
}

// forget removes the host as it was read: one that answered since has another
// revision and stays.
func (s *Sweeper) forget(ctx context.Context, joined resource.JoinedHost, host *resource.Host) error {
	err := s.stores.InOneStep(ctx, "forget silent host", func(ctx context.Context) error {
		// The host is locked before the audit trail, as every change of a
		// host does, or two of them could wait for each other.
		if err := s.stores.Hosts.DeleteHost(ctx, joined.WorkspaceID, joined.HostID, host.Metadata.Revision); err != nil {
			return err
		}
		return s.stores.Joined.RecordForgottenHost(ctx, joined, host.Metadata.Name)
	})
	switch {
	case errors.Is(err, resource.ErrConflict), errors.Is(err, resource.ErrHostNotFound):
		return nil
	case errors.Is(err, resource.ErrHostHasRuns):
		s.logger.Info("a silent host stays while it has unfinished runs", "host", host.Metadata.Name)
		return nil
	case err != nil:
		return err
	}
	s.forgotten.Inc()
	s.logger.Info("silent host removed", "host", host.Metadata.Name, "join_token", joined.TokenName, "unanswered", joined.Unanswered)
	return nil
}
