package controlmanager

import (
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

// Every controller label is a registered controller's name, a handful of
// fixed values (ADR-044).
type engineMetrics struct {
	reconciles *prometheus.CounterVec
	duration   *prometheus.HistogramVec
	queueWait  *prometheus.HistogramVec
	dropped    *prometheus.CounterVec
	deliveries *prometheus.CounterVec
}

// enginePanics guards the engine's own loops, one job name each.
type enginePanics struct{ dispatch, prune, resync, reconcile *telemetry.JobPanics }

func newEnginePanics(registerer prometheus.Registerer, logger *slog.Logger) enginePanics {
	return enginePanics{
		dispatch:  telemetry.NewJobPanics(registerer, logger, "outbox-dispatch"),
		prune:     telemetry.NewJobPanics(registerer, logger, "outbox-prune"),
		resync:    telemetry.NewJobPanics(registerer, logger, "resync"),
		reconcile: telemetry.NewJobPanics(registerer, logger, "reconcile"),
	}
}

func newEngineMetrics(registerer prometheus.Registerer, queueDepths func() map[string]int) *engineMetrics {
	m := &engineMetrics{
		reconciles: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "controlmanager",
			Name: "reconciles_total", Help: "Reconciliations by controller and outcome (success, retry, permanent_error)."}, []string{"controller", "outcome"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: "machinarchy", Subsystem: "controlmanager",
			Name: "reconcile_duration_seconds", Help: "Reconciliation duration by controller.", Buckets: prometheus.ExponentialBuckets(0.005, 2.5, 10)},
			[]string{"controller"}),
		queueWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: "machinarchy", Subsystem: "controlmanager",
			Name: "queue_wait_seconds", Help: "Time from enqueue (or a retry falling due) to step start by controller.",
			Buckets: []float64{0.005, 0.025, 0.1, 0.5, 1, 5, 15, 30, 60, 120, 300, 900}}, []string{"controller"}),
		dropped: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "controlmanager",
			Name: "queue_dropped_total", Help: "Keys refused by a full queue, by controller; each is offered again later."}, []string{"controller"}),
		deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "controlmanager",
			Name: "outbox_deliveries_total", Help: "Outbox deliveries handled by the dispatcher, by outcome."}, []string{"outcome"}),
	}
	telemetry.MustRegister(registerer, m.reconciles, m.duration, m.queueWait, m.dropped, m.deliveries,
		queueDepthCollector{depths: queueDepths, desc: prometheus.NewDesc("machinarchy_controlmanager_queue_depth",
			"Resource keys waiting in a controller's work queue.", []string{"controller"}, nil)})
	return m
}

type queueDepthCollector struct {
	desc   *prometheus.Desc
	depths func() map[string]int
}

func (c queueDepthCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

func (c queueDepthCollector) Collect(ch chan<- prometheus.Metric) {
	for controller, depth := range c.depths() {
		ch <- prometheus.MustNewConstMetric(c.desc, prometheus.GaugeValue, float64(depth), controller)
	}
}
