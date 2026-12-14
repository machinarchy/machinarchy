package ha

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSoak runs steady load on the HA topology for MACHINARCHY_HA_SOAK (for
// example 2h) while agents reconnect, and fails when a server process's
// goroutines or memory keep growing (Phase 67.7). It is opt-in and
// never runs in CI:
//
//	MACHINARCHY_HA=1 MACHINARCHY_HA_SOAK=2h go test -v -count=1 -timeout 3h -run '^TestSoak$' ./test/ha/
//
// MACHINARCHY_HA_SOAK_HOSTS=500 runs the same load on that many SSH hosts, all
// assigned a configuration in detect mode, and also fails when a drift check is
// late or incomplete (Phase 90.1).
//
// Only the API replicas and Control Managers serve /metrics; agents do not, so
// their reconnects are judged through the gateway that serves them.
func TestSoak(t *testing.T) {
	enabled(t)
	raw := os.Getenv("MACHINARCHY_HA_SOAK")
	if raw == "" {
		t.Skip("the soak runs only with MACHINARCHY_HA_SOAK=<duration>, for example 2h")
	}
	total, err := time.ParseDuration(raw)
	if err != nil || total < 10*time.Minute {
		t.Fatalf("MACHINARCHY_HA_SOAK=%q: want a duration of at least 10m", raw)
	}
	fleet := hostCount(t, "MACHINARCHY_HA_SOAK_HOSTS")
	var topo *topology
	var assignments []string
	if fleet == 0 {
		topo = newTopology(t, 3, 2, 3)
	} else {
		topo = newTopology(t, scaleServers, fleet/scaleServers, 3)
		assignments = topo.assignDetect()
	}
	// Operations run on a few SSH hosts whatever the size of the fleet.
	sshHosts := topo.sshHosts[:6]

	targets := map[string]int{}
	for i, p := range topo.api {
		targets[fmt.Sprintf("api-%d", i+1)] = apiPort(p)
	}
	for i, port := range topo.cmPorts {
		targets[fmt.Sprintf("cm-%d", i+1)] = port
	}
	series := map[string]*soakSeries{}
	for name := range targets {
		series[name] = &soakSeries{}
	}

	kinds := []map[string]any{
		{"hostIds": topo.agentIDs, "task": map[string]any{"name": "runtime.info", "timeoutSeconds": 20}},
		{"hostIds": sshHosts, "task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 60}, "concurrency": 6},
		{"hostIds": sshHosts, "task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"sleep", "1"}, "detach": true}, "timeoutSeconds": 120}, "concurrency": 6},
	}
	const inFlight = 6
	slots := make(chan struct{}, inFlight)
	var mu sync.Mutex
	var succeeded, failed int
	var wg sync.WaitGroup
	began := time.Now()
	nextSample := began
	nextReconnect := began.Add(10 * time.Minute)
	reconnects := 0
	for n := 0; time.Since(began) < total; n++ {
		if !time.Now().Before(nextSample) {
			for name, port := range targets {
				g := topo.metric(port, "go_goroutines")
				m := topo.memory(port)
				if g >= 0 && m > 0 {
					series[name].goroutines = append(series[name].goroutines, g)
					series[name].memory = append(series[name].memory, m)
				}
			}
			nextSample = nextSample.Add(30 * time.Second)
		}
		if !time.Now().Before(nextReconnect) {
			agent := topo.agents[reconnects%len(topo.agents)]
			if err := agent.stop(30 * time.Second); err != nil {
				t.Logf("soak: %v", err)
			}
			agent.start(t)
			reconnects++
			nextReconnect = nextReconnect.Add(10 * time.Minute)
		}
		slots <- struct{}{}
		wg.Add(1)
		body := kinds[n%len(kinds)]
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			op := topo.waitTerminal(topo.submit(body), 5*time.Minute)
			mu.Lock()
			defer mu.Unlock()
			if op.Status.State == "Succeeded" {
				succeeded++
			} else {
				failed++
			}
		}()
		time.Sleep(time.Second)
	}
	wg.Wait()
	t.Logf("soak: %s, %d Operations succeeded, %d did not, %d agent reconnects", time.Since(began).Round(time.Second), succeeded, failed, reconnects)
	if fleet != 0 {
		topo.checkDriftHistory(assignments, began.Add(total))
	}
	if succeeded == 0 {
		t.Error("no Operation succeeded during the soak")
	}
	for name, s := range series {
		t.Logf("  %-6s %s", name, s.report())
		if err := s.flat(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// soakSeries holds one process's samples, taken at a fixed interval.
// memory is the process's resident memory, or what the Go runtime holds from
// the operating system where that is not exported (macOS); -1 when unreachable.
func (topo *topology) memory(port int) float64 {
	if resident := topo.metric(port, "process_resident_memory_bytes"); resident != 0 {
		return resident
	}
	return topo.metric(port, "go_memstats_sys_bytes")
}

type soakSeries struct {
	goroutines []float64
	memory     []float64
}

// Margins are loose to start (Phase 67.7 risk: flaky margins); tighten them
// with data from real runs. A series passes when the last-quarter average is
// no more than the first-quarter average times the ratio plus the slack.
const (
	soakWarmup         = 0.10 // the first tenth of the samples is start-up, not judged
	soakGoroutineRatio = 1.25
	soakGoroutineSlack = 20.0
	soakMemoryRatio    = 1.50
	soakMemorySlack    = 32 << 20
	soakMinSamples     = 16
)

func (s *soakSeries) report() string {
	if len(s.goroutines) == 0 {
		return "no samples"
	}
	last := len(s.goroutines) - 1
	return fmt.Sprintf("goroutines %.0f -> %.0f, memory %.1f -> %.1f MiB (%d samples)",
		s.goroutines[0], s.goroutines[last], s.memory[0]/(1<<20), s.memory[last]/(1<<20), len(s.goroutines))
}

// flat reports an error when goroutines or memory grew past the margins.
func (s *soakSeries) flat() error {
	var problems []string
	if len(s.goroutines) < soakMinSamples {
		return fmt.Errorf("only %d samples; need %d to judge", len(s.goroutines), soakMinSamples)
	}
	if first, last, ok := quarters(s.goroutines); ok && last > first*soakGoroutineRatio+soakGoroutineSlack {
		problems = append(problems, fmt.Sprintf("goroutines grew from %.0f to %.0f", first, last))
	}
	if first, last, ok := quarters(s.memory); ok && last > first*soakMemoryRatio+soakMemorySlack {
		problems = append(problems, fmt.Sprintf("memory grew from %.1f to %.1f MiB", first/(1<<20), last/(1<<20)))
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

// quarters returns the average of the first and of the last quarter of the
// samples that remain after the warm-up.
func quarters(v []float64) (first, last float64, ok bool) {
	v = v[int(float64(len(v))*soakWarmup):]
	q := len(v) / 4
	if q == 0 {
		return 0, 0, false
	}
	return mean(v[:q]), mean(v[len(v)-q:]), true
}

func mean(v []float64) float64 {
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

// TestSoakJudgement needs no Docker: a series that leaks must fail and a flat
// one must pass (the accept check for 67.7).
func TestSoakJudgement(t *testing.T) {
	build := func(goroutines func(i int) float64, memory func(i int) float64) *soakSeries {
		s := &soakSeries{}
		for i := range 240 {
			s.goroutines = append(s.goroutines, goroutines(i))
			s.memory = append(s.memory, memory(i))
		}
		return s
	}
	const base = 64 << 20
	flat := build(func(i int) float64 { return 90 + float64(i%7) }, func(i int) float64 { return base + float64(i%5)*(1<<20) })
	if err := flat.flat(); err != nil {
		t.Errorf("flat series failed: %v", err)
	}
	warm := build(func(i int) float64 { return min(90, 20+float64(i)*5) }, func(i int) float64 { return min(base, float64(i)*(8<<20)) })
	if err := warm.flat(); err != nil {
		t.Errorf("series that only warms up failed: %v", err)
	}
	leakyGoroutines := build(func(i int) float64 { return 90 + float64(i) }, func(int) float64 { return base })
	if err := leakyGoroutines.flat(); err == nil || !strings.Contains(err.Error(), "goroutines") {
		t.Errorf("leaking goroutines passed: %v", err)
	}
	leakyMemory := build(func(int) float64 { return 90 }, func(i int) float64 { return base + float64(i)*(1<<20) })
	if err := leakyMemory.flat(); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Errorf("leaking memory passed: %v", err)
	}
	if err := (&soakSeries{goroutines: make([]float64, 3), memory: make([]float64, 3)}).flat(); err == nil {
		t.Error("too few samples passed")
	}
}
