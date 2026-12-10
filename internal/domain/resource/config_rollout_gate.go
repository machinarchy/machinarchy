package resource

import (
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// A health gate checks the Hosts of a batch before the next one is released
// (ADR-086 §3, §4).

const (
	// DefaultRolloutGateDelaySeconds is the wait before a gate checks, when the
	// request names none; MaxRolloutGateDelaySeconds bounds it.
	DefaultRolloutGateDelaySeconds = 60
	MaxRolloutGateDelaySeconds     = 3600
	// ConfigRolloutGateTimeout is how long after a gate's Operations are
	// created their results are due.
	ConfigRolloutGateTimeout = 20 * time.Minute
)

// ConfigRolloutHealthGate turns the gate on.
type ConfigRolloutHealthGate struct {
	// DelaySeconds is how long to wait after a batch before checking it, 0 to
	// 3600. A request that leaves it out means 60.
	DelaySeconds *int `json:"delaySeconds,omitempty"`
}

// ConfigRolloutGateState is where the gate after one batch is.
type ConfigRolloutGateState string

const (
	RolloutGateWaiting  ConfigRolloutGateState = "waiting"
	RolloutGateChecking ConfigRolloutGateState = "checking"
	RolloutGatePassed   ConfigRolloutGateState = "passed"
	RolloutGateFailed   ConfigRolloutGateState = "failed"
)

// ConfigRolloutGate is the stored state of the gate after one batch.
type ConfigRolloutGate struct {
	Batch int                    `json:"batch"`
	State ConfigRolloutGateState `json:"state" swaggertype:"string" enums:"waiting,checking,passed,failed"`
	// CheckAt is when the Hosts may be checked.
	CheckAt time.Time `json:"checkAt"`
	// DueAt is when a missing result counts as failed; set while checking.
	DueAt *time.Time `json:"dueAt,omitempty"`
	// OperationIDs are the config.observe Operations of the check.
	OperationIDs []ID `json:"operationIds,omitempty"`
	// FailedHosts says which Hosts failed the check, and why.
	FailedHosts []ConfigRolloutGateFailure `json:"failedHosts,omitempty"`
}

// ConfigRolloutGateFailure is one Host that did not pass a gate.
type ConfigRolloutGateFailure struct {
	HostID     ID     `json:"hostId"`
	ErrorClass string `json:"errorClass"`
}

// newRolloutHealthGate resolves the requested gate for a rollout of batches
// batches.
func newRolloutHealthGate(requested *ConfigRolloutHealthGate, batches int) (*ConfigRolloutHealthGate, error) {
	if requested == nil {
		return nil, nil
	}
	delay := DefaultRolloutGateDelaySeconds
	if requested.DelaySeconds != nil {
		delay = *requested.DelaySeconds
	}
	if delay < 0 || delay > MaxRolloutGateDelaySeconds {
		return nil, fmt.Errorf("%w: healthGate.delaySeconds is 0 to %d", domain.ErrInvalidInput, MaxRolloutGateDelaySeconds)
	}
	if batches < 2 {
		return nil, fmt.Errorf("%w: a health gate needs more than one batch", domain.ErrInvalidInput)
	}
	return &ConfigRolloutHealthGate{DelaySeconds: &delay}, nil
}

// LastBatch is the number of the last batch.
func (r *ConfigRollout) LastBatch() int { return r.Hosts[len(r.Hosts)-1].Batch }

// Gate returns the gate after batch, nil if it has not started.
func (r *ConfigRollout) Gate(batch int) *ConfigRolloutGate {
	for i := range r.Gates {
		if r.Gates[i].Batch == batch {
			return &r.Gates[i]
		}
	}
	return nil
}

// AwaitsGate reports whether the last released batch has a gate to pass before
// the next may be released. The last batch has none.
func (r *ConfigRollout) AwaitsGate() bool {
	if r.HealthGate == nil || r.ReleasedBatch == 0 || r.ReleasedBatch >= r.LastBatch() {
		return false
	}
	gate := r.Gate(r.ReleasedBatch)
	return gate == nil || gate.State != RolloutGatePassed
}

// DropGate forgets the gate after batch, so that it runs again.
func (r *ConfigRollout) DropGate(batch int) {
	r.Gates = slices.DeleteFunc(r.Gates, func(g ConfigRolloutGate) bool { return g.Batch == batch })
}

// validGates checks that the gates fit the settings and released batches.
func (r *ConfigRollout) validGates() bool {
	if r.HealthGate == nil {
		return len(r.Gates) == 0
	}
	delay := r.HealthGate.DelaySeconds
	if delay == nil || *delay < 0 || *delay > MaxRolloutGateDelaySeconds || r.LastBatch() < 2 {
		return false
	}
	previous := 0
	for _, gate := range r.Gates {
		if gate.Batch <= previous || gate.Batch > r.ReleasedBatch || gate.Batch >= r.LastBatch() {
			return false
		}
		previous = gate.Batch
		switch gate.State {
		case RolloutGateWaiting, RolloutGatePassed, RolloutGateFailed:
		case RolloutGateChecking:
			if gate.DueAt == nil || len(gate.OperationIDs) == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
