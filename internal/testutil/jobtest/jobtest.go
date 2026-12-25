// Package jobtest checks what every background job owes the process it runs in.
package jobtest

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Every is the interval the job under test must be given.
const Every = 60 * time.Millisecond

// secret stands for what a panic can quote.
const secret = "hunter2-from-the-row"

// SurvivesPanic runs a job whose first pass panics. The job must go on at its
// next interval, count the panic under its name, and log the stack without the
// value of the panic. start builds the job so that each pass calls work once,
// and returns its Start.
func SurvivesPanic(t *testing.T, job string, start func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error) {
	t.Helper()
	var mu sync.Mutex
	var passes []time.Time
	again := make(chan struct{})
	work := func() {
		mu.Lock()
		passes = append(passes, time.Now())
		n := len(passes)
		mu.Unlock()
		switch n {
		case 1:
			panic(secret)
		case 2:
			close(again)
		}
	}
	registry := prometheus.NewRegistry()
	log := &buffer{}
	run := start(registry, slog.New(slog.NewJSONHandler(log, nil)), work)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	select {
	case <-again:
	case err := <-done:
		t.Fatalf("the job ended after a panic: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not run again after a panic")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the job ended with %v", err)
	}

	// A ticker can be a little early for its second tick when the first was late.
	if gap := passes[1].Sub(passes[0]); gap < Every/2 {
		t.Errorf("the job ran again after %v, want its interval of %v", gap, Every)
	}
	if got := Panics(t, registry, job); got != 1 {
		t.Errorf("machinarchy_job_panics_total{job=%q} = %v, want 1", job, got)
	}
	if text := log.String(); !strings.Contains(text, "goroutine ") || !strings.Contains(text, "panicked") {
		t.Errorf("the log has no stack: %s", text)
	} else if strings.Contains(text, secret) {
		t.Errorf("the log holds the value of the panic: %s", text)
	}
}

// Panics reads machinarchy_job_panics_total of job, or -1 when there is none.
func Panics(t *testing.T, registry prometheus.Gatherer, job string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != "machinarchy_job_panics_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "job" && label.GetValue() == job {
					return metric.GetCounter().GetValue()
				}
			}
		}
	}
	return -1
}

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}
