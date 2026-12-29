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
	// maxGap is the longest time one pass can count, and how old a probe
	// result may be to count. Silent hosts are probed every few minutes.
	maxGap = 2 * interval
	batch  = 200
)

// silentReasons are the probe results of a server that gave no answer at all.
// A refused login or another host key is an answer, and a probe that could not
// be made says nothing.
var silentReasons = []string{"ConnectionFailed", "ConnectionTimedOut", "ConnectionRefused", "HostNameNotResolved"}

var answeredReasons = []string{"AuthenticationFailed", "HostKeyRejected"}

// Hosts reads and removes hosts.
type Hosts interface {
	GetHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Host, error)
	DeleteHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expectedRevision uint64) error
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
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "join_forget_failures_total",
			Help: "Passes over the joined hosts that failed and will be repeated."}),
		panics: telemetry.NewJobPanics(registerer, logger, "join-forget")}
	telemetry.MustRegister(registerer, s.forgotten, s.failures)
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
	var failed error
	for after := resource.ID(""); ; {
		page, err := s.stores.Joined.ListForgettableHosts(ctx, after, batch)
		if err != nil {
			return errors.Join(failed, err)
		}
		for _, joined := range page {
			after = joined.HostID
			if err := s.look(ctx, joined, now); err != nil {
				failed = errors.Join(failed, fmt.Errorf("host %s: %w", joined.HostID, err))
			}
		}
		if len(page) < batch {
			return failed
		}
	}
}

// look counts what one host's last probe says and removes it when it has been
// silent for too long.
func (s *Sweeper) look(ctx context.Context, joined resource.JoinedHost, now time.Time) error {
	host, err := s.stores.Hosts.GetHost(ctx, joined.WorkspaceID, joined.HostID)
	if errors.Is(err, resource.ErrHostNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	unanswered := joined.Unanswered
	found := probeResult(host, now)
	switch found {
	case answer:
		unanswered = 0
	case noAnswer:
		if joined.CheckedAt != nil {
			if since := now.Sub(*joined.CheckedAt); since > 0 && since <= maxGap {
				unanswered += since
			}
		}
	case nothing:
	}
	if found == noAnswer && unanswered >= joined.ForgetAfter {
		joined.Unanswered = unanswered
		return s.forget(ctx, joined, host)
	}
	return s.stores.Joined.RecordJoinHostCheck(ctx, joined, unanswered, now)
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

type probed int

const (
	nothing probed = iota
	answer
	noAnswer
)

// probeResult is what a recent probe of the host as it is now found.
func probeResult(host *resource.Host, now time.Time) probed {
	observed := host.Status.LastObservedAt
	if host.Status.ObservedGeneration != host.Metadata.Generation || observed == nil || now.Sub(*observed) > maxGap {
		return nothing
	}
	for _, condition := range host.Status.Conditions {
		if condition.Type != "Reachable" {
			continue
		}
		switch {
		case condition.Status == resource.ConditionTrue,
			condition.Status == resource.ConditionFalse && slices.Contains(answeredReasons, condition.Reason):
			return answer
		case condition.Status == resource.ConditionFalse && slices.Contains(silentReasons, condition.Reason):
			return noAnswer
		}
	}
	return nothing
}
