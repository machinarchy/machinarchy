// Package core is what the dispatcher adapters share: target leases, the
// result sink and the execution metrics (ADR-074 §3-§4).
package core

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

// Metrics are the execution metrics. Their names predate the dispatchers and
// are kept.
type Metrics struct {
	InProgress prometheus.Gauge
	Targets    *prometheus.CounterVec
	Duration   prometheus.Histogram
	Panics     prometheus.Counter
	// Detached execution (AUDIT/10b §1.3).
	Launches       *prometheus.CounterVec
	RunningTargets prometheus.Gauge
	Polls          *prometheus.CounterVec
	Lost           prometheus.Counter
	PollDuration   prometheus.Histogram
}

// NewMetrics registers the execution metrics; a nil registerer leaves them
// unexported. The "operationworker" subsystem is the dispatcher's old name,
// kept so that existing metric names do not change.
func NewMetrics(registerer prometheus.Registerer) *Metrics {
	m := &Metrics{
		InProgress: prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "machinarchy", Subsystem: "operationworker",
			Name: "operations_in_progress", Help: "Operations being executed by this process."}),
		Targets: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "operationworker",
			Name: "targets_total", Help: "Operation targets finished, by final state."}, []string{"state"}),
		Duration: prometheus.NewHistogram(prometheus.HistogramOpts{Namespace: "machinarchy", Subsystem: "operationworker",
			Name: "target_duration_seconds", Help: "Time to run a command on one host.", Buckets: prometheus.ExponentialBuckets(0.05, 2.5, 10)}),
		Panics: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "operationworker",
			Name: "panics_total", Help: "Panics recovered in dispatch, relay and polling."}),
	}
	m.Launches = prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "operationworker",
		Name: "detached_launches_total", Help: "Detached launches: confirmed, unconfirmed (the reply was lost; the poller decides), failed."}, []string{"outcome"})
	m.RunningTargets = prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "machinarchy", Subsystem: "operationworker",
		Name: "running_targets", Help: "Detached targets running on hosts, as last listed by the poller."})
	m.Polls = prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "operationworker",
		Name: "polls_total", Help: "Detached status polls: ok or unreachable, one per host session, or unreadable, one per target whose stored state cannot be read."}, []string{"outcome"})
	m.Lost = prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "operationworker",
		Name: "lost_targets_total", Help: "Detached targets that ended Lost (outcome unknown)."})
	m.PollDuration = prometheus.NewHistogram(prometheus.HistogramOpts{Namespace: "machinarchy", Subsystem: "operationworker",
		Name: "poll_duration_seconds", Help: "Time to poll one host's detached targets.", Buckets: prometheus.ExponentialBuckets(0.05, 2.5, 10)})
	telemetry.MustRegister(registerer, m.InProgress, m.Targets, m.Duration, m.Panics, m.Launches, m.RunningTargets, m.Polls, m.Lost, m.PollDuration)
	return m
}
