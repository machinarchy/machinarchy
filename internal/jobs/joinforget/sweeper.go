// Package joinforget removes hosts that are gone: those that came in with a
// join token that says after how long, and that have not answered for so long
// (ADR-129 §5). The machine is never touched.
//
// Only time in which Machinarchy was running and asking counts: each pass adds
// the time since the one before, and only for a host whose probe of late got no
// answer. A pause longer than maxGap adds nothing, so a server that was off
// for a week forgets nobody when it starts.
package joinforget

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
)

// Hosts reads and removes hosts.
type Hosts interface {
	GetHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Host, error)
	DeleteHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expectedRevision uint64) error
	ListHosts(ctx context.Context, filter resource.HostListFilter) ([]resource.Host, error)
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
	logger    *slog.Logger
	now       func() time.Time
	every     time.Duration
	forgotten prometheus.Counter
	held      prometheus.Counter
	failures  prometheus.Counter
	panics    *telemetry.JobPanics
}

// New builds a Sweeper. registerer and logger may be nil.
func New(stores Stores, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if stores.Joined == nil || stores.Hosts == nil || stores.InOneStep == nil {
		return nil, errors.New("forgetting hosts needs the joined hosts, the hosts and transactions")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{stores: stores, logger: logger, now: time.Now, every: interval,
		forgotten: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_hosts_forgotten_total",
			Help: "Hosts removed because they did not answer for as long as their join token allows."}),
		held: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_forget_held_total",
			Help: "Passes that counted no silence because no SSH host answered: the fault may be the network of this server."}),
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
	var failed error
	for after := resource.ID(""); ; {
		page, err := s.stores.Joined.ListForgettableHosts(ctx, after, batch)
		if err != nil {
			return errors.Join(failed, err)
		}
		for _, joined := range page {
			after = joined.HostID
			if err := p.look(ctx, joined); err != nil {
				failed = errors.Join(failed, fmt.Errorf("host %s: %w", joined.HostID, err))
			}
		}
		if len(page) < batch {
			break
		}
	}
	if p.held {
		s.held.Inc()
		s.logger.Warn("no SSH host answers, so no silent host is counted or removed; check the network of this server")
	}
	return failed
}

// pass is one run over the joined hosts.
type pass struct {
	sweeper *Sweeper
	now     time.Time
	// network keeps whether an SSH host of the workspace answered of late.
	network map[domain.WorkspaceID]bool
	held    bool
}

// look counts what one host's last probe says and removes it when it has been
// silent for too long.
func (p *pass) look(ctx context.Context, joined resource.JoinedHost) error {
	s := p.sweeper
	host, err := s.stores.Hosts.GetHost(ctx, joined.WorkspaceID, joined.HostID)
	if errors.Is(err, resource.ErrHostNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	unanswered := joined.Unanswered
	switch host.LastAnswer(p.now) {
	case resource.ProbeAnswered:
		unanswered = 0
	case resource.ProbeUnanswered:
		up, err := p.networkUp(ctx, joined.WorkspaceID)
		if err != nil {
			return err
		}
		if !up {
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
			return s.forget(ctx, joined, host)
		}
	case resource.ProbeSaysNothing:
	}
	return s.stores.Joined.RecordJoinHostCheck(ctx, joined, unanswered, p.now)
}

// networkUp reports whether an SSH host answered of late. Without one, the
// silence of the others may be the fault of this server's own network. An
// agent calls in itself, so it shows nothing about that.
func (p *pass) networkUp(ctx context.Context, workspaceID domain.WorkspaceID) (bool, error) {
	if up, known := p.network[workspaceID]; known {
		return up, nil
	}
	for after := resource.ID(""); ; {
		hosts, err := p.sweeper.stores.Hosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: workspaceID, After: after, Limit: resource.MaxPageSize})
		if err != nil {
			return false, err
		}
		for i := range hosts {
			after = hosts[i].Metadata.ID
			if hosts[i].LastAnswer(p.now) == resource.ProbeAnswered && !calledIn(&hosts[i]) {
				p.network[workspaceID] = true
				return true, nil
			}
		}
		if len(hosts) < resource.MaxPageSize {
			p.network[workspaceID] = false
			return false, nil
		}
	}
}

func calledIn(host *resource.Host) bool {
	return slices.ContainsFunc(host.Status.Conditions, func(c resource.Condition) bool {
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
