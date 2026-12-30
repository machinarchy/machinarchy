// Package slots names the dispatcher work classes and their metrics
// (ADR-074 §2, §4).
package slots

import (
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

// Class is a kind of work with its own reserved slots: no class can take
// another's.
type Class string

const (
	Probe Class = "probe"
	Plan  Class = "plan" // plans and applies
	Run   Class = "run"
)

// Defaults. A run or plan slot holds one Operation's targets in a process. The
// default for probes and the upper bound are in internal/domain, because the
// settings need them too.
const (
	DefaultPlan = 4
	DefaultRun  = 4
)

// Check refuses a slot count outside its range.
func Check(class Class, slots int) error {
	if slots < 1 || slots > domain.MaxDispatchSlots {
		return fmt.Errorf("%s slots is %d, allowed 1 to %d", class, slots, domain.MaxDispatchSlots)
	}
	return nil
}

// Metrics are the per-class dispatcher metrics. One instance serves every
// dispatcher of a process.
type Metrics struct {
	inUse   *prometheus.GaugeVec
	wait    *prometheus.HistogramVec
	refused *prometheus.CounterVec
}

// NewMetrics registers the metrics; a nil registerer leaves them unexported.
func NewMetrics(registerer prometheus.Registerer) *Metrics {
	labels := []string{"class"}
	m := &Metrics{
		inUse: prometheus.NewGaugeVec(prometheus.GaugeOpts{Namespace: "machinarchy", Subsystem: "dispatch",
			Name: "slots_in_use", Help: "Dispatcher slots in use, by work class."}, labels),
		wait: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: "machinarchy", Subsystem: "dispatch",
			Name: "slot_wait_seconds", Help: "Time work waited for a slot of its class.", Buckets: prometheus.ExponentialBuckets(0.01, 3, 10)}, labels),
		refused: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "dispatch",
			Name: "refused_total", Help: "Work refused because its class was full."}, labels),
	}
	for _, class := range []Class{Probe, Plan, Run} {
		m.inUse.WithLabelValues(string(class))
		m.wait.WithLabelValues(string(class))
		m.refused.WithLabelValues(string(class))
	}
	telemetry.MustRegister(registerer, m.inUse, m.wait, m.refused)
	return m
}

// InUse records how many slots of the class are taken.
func (m *Metrics) InUse(class Class, n int) { m.inUse.WithLabelValues(string(class)).Set(float64(n)) }

// Waited records how long work waited for its slot.
func (m *Metrics) Waited(class Class, d time.Duration) {
	m.wait.WithLabelValues(string(class)).Observe(d.Seconds())
}

// Refused counts work turned away from a full class.
func (m *Metrics) Refused(class Class) { m.refused.WithLabelValues(string(class)).Inc() }
