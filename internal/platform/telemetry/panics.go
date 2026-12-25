package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"

	"github.com/prometheus/client_golang/prometheus"
)

// ErrPanicked is what a job sees of a pass that panicked.
var ErrPanicked = errors.New("the pass panicked")

// JobPanics keeps a panic in one pass of a background job (a bug) from ending
// the process: it is logged with its stack and counted, and the job goes on as
// after any other failure.
type JobPanics struct {
	counter prometheus.Counter
	logger  *slog.Logger
	job     string
}

// NewJobPanics builds the guard of one job. job is a fixed name; registerer may
// be nil.
func NewJobPanics(registerer prometheus.Registerer, logger *slog.Logger, job string) *JobPanics {
	p := &JobPanics{logger: logger, job: job, counter: prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: "machinarchy", Name: "job_panics_total", Help: "Passes of background jobs that ended with a panic.",
		ConstLabels: prometheus.Labels{"job": job}})}
	p.Register(registerer)
	return p
}

// Register exports the counter, for a job built before its registerer is known.
func (p *JobPanics) Register(registerer prometheus.Registerer) { MustRegister(registerer, p.counter) }

// Catch runs one pass and turns its panic into ErrPanicked. The context of the
// pass ends with it, so a transaction or a result set that the panic left open
// gives its locks and its connection back.
//
// The value of a panic can quote a row or a secret, so only its type is logged,
// except for the runtime's own errors.
func (p *JobPanics) Catch(ctx context.Context, pass func(context.Context) error) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		cause := fmt.Sprintf("%T", recovered)
		if own, ok := recovered.(runtime.Error); ok {
			cause = own.Error()
		}
		p.counter.Inc()
		p.logger.Error("background job panicked", "job", p.job, "panic", cause, "stack", string(debug.Stack()))
		err = ErrPanicked
	}()
	return pass(ctx)
}
