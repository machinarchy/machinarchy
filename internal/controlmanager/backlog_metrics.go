package controlmanager

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	// backlogMaxAge spares the database: /metrics can be public, and many
	// scrapes must not mean as many queries.
	backlogMaxAge  = 10 * time.Second
	backlogTimeout = 5 * time.Second
)

var (
	backlogOK = prometheus.NewDesc("machinarchy_backlog_collection_success",
		"1 when the last read of what waits succeeded.", nil, nil)
	approvalsPending = prometheus.NewDesc("machinarchy_approvals_pending",
		"Runs that wait for an approval.", nil, nil)
	hostsByState = prometheus.NewDesc("machinarchy_hosts",
		"Hosts by state.", []string{"state"}, nil)
	schedulesSuspended = prometheus.NewDesc("machinarchy_schedules_suspended",
		"Suspended schedules.", nil, nil)
	oldestQueuedAge = prometheus.NewDesc("machinarchy_oldest_queued_run_age_seconds",
		"Time the oldest queued run has waited; 0 when none waits.", nil, nil)
	oldestUndeliveredAge = prometheus.NewDesc("machinarchy_oldest_undelivered_event_age_seconds",
		"Age of the oldest event the Control Manager has not handled; 0 when none waits.", nil, nil)
)

// BacklogCollector reports what waits, read from the database. Every process
// reports the same numbers, so they must not be summed over processes.
type BacklogCollector struct {
	source resource.BacklogReader
	logger *slog.Logger
	now    func() time.Time

	mu     sync.Mutex
	readAt time.Time
	last   resource.Backlog
	failed bool
}

// NewBacklogCollector reads from source when scraped.
func NewBacklogCollector(source resource.BacklogReader, logger *slog.Logger) *BacklogCollector {
	return &BacklogCollector{source: source, logger: logger, now: time.Now}
}

// Describe implements prometheus.Collector.
func (c *BacklogCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{backlogOK, approvalsPending, hostsByState, schedulesSuspended, oldestQueuedAge, oldestUndeliveredAge} {
		ch <- desc
	}
}

// Collect implements prometheus.Collector. A failed read reports only the
// failure: old or zero counts would say that all is well.
func (c *BacklogCollector) Collect(ch chan<- prometheus.Metric) {
	backlog, ok, now := c.read()
	gauge := func(desc *prometheus.Desc, value float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, labels...)
	}
	if !ok {
		gauge(backlogOK, 0)
		return
	}
	age := func(since time.Time) float64 {
		if since.IsZero() {
			return 0
		}
		return max(now.Sub(since).Seconds(), 0)
	}
	gauge(backlogOK, 1)
	gauge(approvalsPending, float64(backlog.PendingApprovals))
	gauge(schedulesSuspended, float64(backlog.SuspendedSchedules))
	for _, state := range resource.HostCountStates() {
		gauge(hostsByState, float64(backlog.Hosts[state]), state)
	}
	gauge(oldestQueuedAge, age(backlog.OldestQueued))
	gauge(oldestUndeliveredAge, age(backlog.OldestUndelivered))
}

// read returns the backlog, at most backlogMaxAge old. The ages are worked
// out from it at every scrape, so they keep growing in between.
func (c *BacklogCollector) read() (resource.Backlog, bool, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.readAt.IsZero() || now.Sub(c.readAt) >= backlogMaxAge {
		ctx, cancel := context.WithTimeout(context.Background(), backlogTimeout)
		defer cancel()
		backlog, err := c.source.Backlog(ctx)
		if err != nil {
			c.logger.Warn("read what waits for /metrics", "error", err)
		}
		c.last, c.failed, c.readAt = backlog, err != nil, now
	}
	return c.last, !c.failed, now
}
