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

// PanicCause is what a log may say about a recovered panic. Its value can quote
// a row or a secret, so this is only its type, except for the runtime's own
// errors, which name types and numbers.
func PanicCause(recovered any) string {
	if own, ok := recovered.(runtime.Error); ok {
		return own.Error()
	}
	return fmt.Sprintf("%T", recovered)
}

// Report counts and logs a recovered panic, for a job that recovers by itself.
// Call it in the deferred function, so that the stack is that of the panic.
func (p *JobPanics) Report(recovered any, args ...any) {
	p.counter.Inc()
	p.logger.Error("background job panicked", append([]any{"job", p.job, "panic", PanicCause(recovered), "stack", string(debug.Stack())}, args...)...)
}

// Catch runs one pass and turns its panic into ErrPanicked. The context of the
// pass ends with it, so a transaction or a result set that the panic left open
// gives its locks and its connection back.
func (p *JobPanics) Catch(ctx context.Context, pass func(context.Context) error) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			p.Report(recovered)
			err = ErrPanicked
		}
	}()
	return pass(ctx)
}
