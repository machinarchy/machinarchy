// Package joinforget removes hosts that are gone: those that came in with a
// join token that says after how long, and that have not answered for so long
// (ADR-129 §5). The machine is never touched.
//
// Each pass asks every watched host itself, so the answer does not depend on how
// often hosts are probed. Only time in which Machinarchy was running and asking
// counts: a pass adds the time since the one before, and only for a host that
// gives no answer now. A pause longer than maxGap adds nothing, so a server that was off
// for a week forgets nobody when it starts. An agent is silent from when it last
// came in, so one that is away at each pass but came in between is not gone.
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
	// agentsBack is when agents had time to come back after a start.
	agentsBack time.Time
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
			Help: "Passes that counted no silence because no other host reached the same way answered or most watched hosts were silent: a network may be down."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_forget_failures_total",
			Help: "Passes over the joined hosts that failed and will be repeated."}),
		panics: telemetry.NewJobPanics(registerer, logger, "join-forget")}
	telemetry.MustRegister(registerer, s.forgotten, s.held, s.failures)
	return s, nil
}

// WaitForAgents keeps agents from being counted as silent before until: after
// a start they need a moment to come back.
func (s *Sweeper) WaitForAgents(until time.Time) { s.agentsBack = until }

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
	p := &pass{sweeper: s, now: now, network: map[way]bool{}}
	failed := p.ask(ctx)
	for _, w := range p.watched {
		if err := p.look(ctx, w); err != nil {
			failed = errors.Join(failed, fmt.Errorf("host %s: %w", w.joined.HostID, err))
		}
	}
	if p.held {
		s.held.Inc()
		s.logger.Warn("no other host reached the same way (over SSH, or by its agent) answers, or most watched hosts are silent: none of them is counted or removed; check the network, or remove gone hosts yourself")
	}
	return failed
}

// pass is one run over the joined hosts.
type pass struct {
	sweeper *Sweeper
	now     time.Time
	watched []*watched
	// network keeps whether another host of the workspace answers the same way.
	network map[way]bool
	held    bool
}

// way is how the hosts of a workspace are reached. An SSH host is dialed and an
// agent calls in, so that one of them answers says nothing about the other.
type way struct {
	workspaceID domain.WorkspaceID
	agent       bool
}

// watched is a host that may be forgotten and what it just answered.
type watched struct {
	joined  resource.JoinedHost
	host    *resource.Host
	answer  resource.ProbeAnswer
	byAgent bool
}

func (w *watched) way() way { return way{w.joined.WorkspaceID, w.byAgent} }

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
				w.answer, w.byAgent, err = s.check(ctx, w.host, p.now)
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

// check asks the host now; nothing it finds is stored. The second result says
// that the host has an agent, which calls in itself.
func (s *Sweeper) check(ctx context.Context, host *resource.Host, now time.Time) (resource.ProbeAnswer, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	// The checker may write to what it reads; the revision to delete stays.
	asked := *host
	found, err := s.checker.ReconcileHost(ctx, &asked)
	if err != nil {
		return resource.ProbeSaysNothing, false, err
	}
	answer, agent := resource.AnswerOf(found.Conditions), byAgent(found.Conditions)
	if agent && answer == resource.ProbeUnanswered && now.Before(s.agentsBack) {
		answer = resource.ProbeSaysNothing
	}
	return answer, agent, nil
}

// look counts what one host answered and removes it when it has been silent for
// too long.
func (p *pass) look(ctx context.Context, w *watched) error {
	s, joined := p.sweeper, w.joined
	unanswered, since := joined.Unanswered, joined.CheckedAt
	if since != nil && joined.AgentSeenAt != nil && joined.AgentSeenAt.After(*since) {
		unanswered, since = 0, joined.AgentSeenAt
	}
	switch w.answer {
	case resource.ProbeAnswered:
		unanswered = 0
	case resource.ProbeUnanswered:
		up, err := p.networkUp(ctx, w.way())
		if err != nil {
			return err
		}
		if !up || p.mostSilent(w.way()) {
			p.held = true
			break
		}
		if since != nil {
			if gap := p.now.Sub(*since); gap > 0 && gap <= maxGap {
				unanswered += gap
			}
		}
		if unanswered >= joined.ForgetAfter {
			joined.Unanswered = unanswered
			return s.forget(ctx, joined, w.host, p.now)
		}
	case resource.ProbeSaysNothing:
	}
	return s.stores.Joined.RecordJoinHostCheck(ctx, joined, unanswered, p.now)
}

// mostSilent reports whether so many of the hosts watched this way are silent
// that part of a network may be down. One whose check says nothing is no sign
// that the network is up.
func (p *pass) mostSilent(by way) bool {
	all, silent := 0, 0
	for _, w := range p.watched {
		if w.way() != by || w.answer == resource.ProbeSaysNothing {
			continue
		}
		all++
		if w.answer == resource.ProbeUnanswered {
			silent++
		}
	}
	return silent >= manySilent && silent*2 > all
}

// networkUp reports whether a host answers now that is reached the same way.
// Without one, the silence of the others may be the fault of this server: of
// its own network, or of the gateway that agents call.
func (p *pass) networkUp(ctx context.Context, by way) (bool, error) {
	if up, known := p.network[by]; known {
		return up, nil
	}
	seen := map[resource.ID]bool{}
	for _, w := range p.watched {
		if w.way() != by {
			continue
		}
		seen[w.joined.HostID] = true
		if w.answer == resource.ProbeAnswered {
			p.network[by] = true
			return true, nil
		}
	}
	up, err := p.askWitnesses(ctx, by, seen)
	if err == nil {
		p.network[by] = up
	}
	return up, err
}

// askWitnesses checks a few hosts reached this way that answered their last probe and are not
// among seen. The stored probe only chooses whom to ask.
func (p *pass) askWitnesses(ctx context.Context, by way, seen map[resource.ID]bool) (bool, error) {
	asked := 0
	for after := resource.ID(""); ; {
		hosts, err := p.sweeper.stores.Hosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: by.workspaceID, After: after, Limit: resource.MaxPageSize})
		if err != nil {
			return false, err
		}
		for i := range hosts {
			host := &hosts[i]
			after = host.Metadata.ID
			if seen[host.Metadata.ID] || resource.AnswerOf(host.Status.Conditions) != resource.ProbeAnswered || byAgent(host.Status.Conditions) != by.agent {
				continue
			}
			answer, agent, err := p.sweeper.check(ctx, host, p.now)
			if err != nil {
				return false, err
			}
			if answer == resource.ProbeAnswered && agent == by.agent {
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

// agentReasons are those of a host whose agent was looked at.
var agentReasons = []string{"AgentConnected", "AgentOnTwoMachines", "AgentClockWrong", "AgentDisconnected"}

func byAgent(conditions []resource.Condition) bool {
	return slices.ContainsFunc(conditions, func(c resource.Condition) bool {
		return c.Type == "Reachable" && slices.Contains(agentReasons, c.Reason)
	})
}

// errCameBack ends the removal of a host whose agent came in since it was read.
var errCameBack = errors.New("the agent came back")

// forget removes the host as it was read: one that answered since has another
// revision and stays, and so does one whose agent came in since.
func (s *Sweeper) forget(ctx context.Context, joined resource.JoinedHost, host *resource.Host, now time.Time) error {
	err := s.stores.InOneStep(ctx, "forget silent host", func(ctx context.Context) error {
		// The removal ends the agent's identity for good (ADR-134 §5), and a
		// renewal leaves the revision of the host as it is.
		if back, err := s.stores.Joined.AgentCameBack(ctx, joined, now); err != nil {
			return err
		} else if back {
			return errCameBack
		}
		// The host is locked before the audit trail, as every change of a
		// host does, or two of them could wait for each other.
		if err := s.stores.Hosts.DeleteHost(ctx, joined.WorkspaceID, joined.HostID, host.Metadata.Revision); err != nil {
			return err
		}
		return s.stores.Joined.RecordForgottenHost(ctx, joined, host.Metadata.Name)
	})
	switch {
	case errors.Is(err, errCameBack), errors.Is(err, resource.ErrConflict), errors.Is(err, resource.ErrHostNotFound):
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
