package dispatch_test

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// syncBuffer is a log that is read while it is written.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A detached run whose stored state cannot be read must not hold up the
// others, and it ends at its own deadline.
func TestUnreadableDetachedRunLeavesTheOthersAlone(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]string{
		"progress": `UPDATE operation_targets SET live = 'spoiled-content' WHERE operation_id = ?`,
		// The deadline goes with the handle: only its longest possible run is
		// known, so the Operation starts more than a day ago.
		"launch handle": `UPDATE operation_targets SET launch = '{"pid": "spoiled-content"}' WHERE operation_id = ?`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newDetachedEnv(t)
			registry, logs := prometheus.NewRegistry(), &syncBuffer{}
			e.metrics, e.logger = registry, slog.New(slog.NewTextHandler(logs, nil))
			e.start(nil)
			hosts := e.hosts(2)
			seconds, _ := sleepFor(t, 7)
			bad := e.submit(hosts[:1], 600, 1, "sleep", seconds)
			op := e.waitFor("a running target", 90*time.Second, allLaunched, bad)
			e.stop()
			if _, err := e.stores.DB.ExecContext(e.ctx, spoil, string(bad)); err != nil {
				t.Fatal(err)
			}
			registry = prometheus.NewRegistry()
			e.metrics = registry
			e.start(nil)

			good := e.submit(hosts[1:], 60, 1, "echo", "fine")
			if op := e.waitTerminal(good, 60*time.Second); op.Status.State != resource.OperationSucceeded {
				t.Fatalf("the readable run = %s", op.Status.State)
			}
			state := func() (state string) {
				if err := e.stores.DB.QueryRowContext(e.ctx, `SELECT state FROM operation_targets WHERE operation_id = ?`, string(bad)).Scan(&state); err != nil {
					t.Fatal(err)
				}
				return state
			}
			if got := state(); got != string(resource.TargetRunning) {
				t.Fatalf("the unreadable target ended before its deadline: %s", got)
			}
			if name == "launch handle" {
				dayAgo := time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339Nano)
				if _, err := e.stores.DB.ExecContext(e.ctx, `UPDATE operations SET created_at = ?, started_at = ? WHERE id = ?`, dayAgo, dayAgo, string(bad)); err != nil {
					t.Fatal(err)
				}
			} else {
				handle := *op.Status.Targets[0].Launch
				handle.Deadline = time.Now().Add(-time.Minute)
				if err := e.stores.Operations.(resource.DetachedTargetRepository).RecordTargetLaunch(e.ctx, 1, bad, hosts[0].Metadata.ID, handle); err != nil {
					t.Fatal(err)
				}
			}
			for deadline := time.Now().Add(60 * time.Second); state() == string(resource.TargetRunning); time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the unreadable target did not end at its deadline")
				}
			}
			// It can be read again, so its Operation ends too.
			op = e.waitTerminal(bad, 30*time.Second)
			target := op.Status.Targets[0]
			if target.State != resource.TargetLost || target.Result == nil || target.Result.ErrorClass != resource.ErrorClassOutcomeUnknown {
				t.Fatalf("target = %s %+v", target.State, target.Result)
			}
			if polls := counter(t, registry, "machinarchy_operationworker_polls_total", "unreadable"); polls < 1 {
				t.Fatalf("unreadable polls = %v", polls)
			}
			if text := logs.String(); !strings.Contains(text, string(bad)) || strings.Contains(text, "spoiled-content") {
				t.Fatalf("the log must name the run and not its content:\n%s", text)
			}
		})
	}
}

func counter(t *testing.T, registry *prometheus.Registry, name, label string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if len(metric.GetLabel()) == 1 && metric.GetLabel()[0].GetValue() == label {
				return metric.GetCounter().GetValue()
			}
		}
	}
	return 0
}
