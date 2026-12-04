package bench

// Benchmarks against real hosts through a running control plane's public API.
// Unlike fleet_test.go, remote time (SSH, agent delivery, the command itself)
// is included. scripts/dev/bench-real-hosts.sh sets up a local environment;
// any other control plane works through the same variables:
//
//	MACHINARCHY_BENCH_API_URL         base URL (unset: skipped)
//	MACHINARCHY_BENCH_TOKEN           bearer token of an owner
//	MACHINARCHY_BENCH_SSH_SELECTOR    SSH hosts to measure (unset: skipped)
//	MACHINARCHY_BENCH_AGENT_SELECTOR  agent hosts to measure (unset: skipped)
//	MACHINARCHY_BENCH_PARALLEL        Operations submitted at once (default 8)
//
// It runs "uptime" on the SSH hosts and "system.facts" on the agent hosts, so
// the control plane must allow that program. At most 100 hosts per selector.
//
//	go test -run '^$' -bench RealHosts -benchtime 20x ./test/bench/

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type realAPI struct {
	base, token string
	client      *http.Client
}

// call sends one request, waiting out rate limiting, and decodes a 2xx body.
func (a *realAPI) call(method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for {
		request, err := http.NewRequest(method, a.base+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+a.token)
		request.Header.Set("Content-Type", "application/json")
		response, err := a.client.Do(request)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		switch {
		case err != nil:
			return err
		case response.StatusCode == http.StatusTooManyRequests:
			time.Sleep(time.Second)
			continue
		case response.StatusCode/100 != 2:
			return fmt.Errorf("%s %s: %d %s", method, path, response.StatusCode, data)
		case out == nil:
			return nil
		}
		return json.Unmarshal(data, out)
	}
}

func (a *realAPI) hostIDs(b *testing.B, selector string) []string {
	b.Helper()
	var page struct {
		Items []struct {
			Metadata struct {
				ID string `json:"id"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := a.call(http.MethodGet, "/api/v1/managed/hosts?limit=100&selector="+url.QueryEscape(selector), nil, &page); err != nil {
		b.Fatal(err)
	}
	if len(page.Items) == 0 {
		b.Fatalf("selector %q matches no host", selector)
	}
	ids := make([]string, len(page.Items))
	for i, item := range page.Items {
		ids[i] = item.Metadata.ID
	}
	return ids
}

type realResult struct {
	elapsed         time.Duration
	targets, failed int
	errorClasses    []string
}

// operation submits one Operation and waits for it to finish.
func (a *realAPI) operation(body map[string]any) (realResult, error) {
	var op struct {
		ID     string `json:"id"`
		Status struct {
			State   string `json:"state"`
			Targets []struct {
				State  string `json:"state"`
				Result *struct {
					ErrorClass string `json:"errorClass"`
				} `json:"result"`
			} `json:"targets"`
		} `json:"status"`
	}
	began := time.Now()
	if err := a.call(http.MethodPost, "/api/v1/managed/operations", body, &op); err != nil {
		return realResult{}, err
	}
	deadline := began.Add(2 * time.Minute)
	for {
		switch op.Status.State {
		case "Queued", "Running", "CancelRequested", "":
		default:
			out := realResult{elapsed: time.Since(began), targets: len(op.Status.Targets)}
			for _, target := range op.Status.Targets {
				if target.State == "Succeeded" {
					continue
				}
				out.failed++
				if target.Result != nil {
					out.errorClasses = append(out.errorClasses, target.Result.ErrorClass)
				}
			}
			return out, nil
		}
		if time.Now().After(deadline) {
			return realResult{}, fmt.Errorf("operation %s not finished after 2m (%s)", op.ID, op.Status.State)
		}
		time.Sleep(50 * time.Millisecond)
		if err := a.call(http.MethodGet, "/api/v1/managed/operations/"+op.ID, nil, &op); err != nil {
			return realResult{}, err
		}
	}
}

// measure repeats one Operation and requires every target to succeed.
func (a *realAPI) measure(b *testing.B, hosts int, body map[string]any) {
	var runs []time.Duration
	for b.Loop() {
		result, err := a.operation(body)
		if err != nil {
			b.Fatal(err)
		}
		if result.targets != hosts || result.failed != 0 {
			b.Fatalf("%d of %d targets failed %v, want %d targets", result.failed, result.targets, result.errorClasses, hosts)
		}
		runs = append(runs, result.elapsed)
	}
	percentiles(b, "run", runs)
	b.ReportMetric(float64(hosts), "hosts")
}

func BenchmarkRealHosts(b *testing.B) {
	base, token := os.Getenv("MACHINARCHY_BENCH_API_URL"), os.Getenv("MACHINARCHY_BENCH_TOKEN")
	if base == "" || token == "" {
		b.Skip("set MACHINARCHY_BENCH_API_URL and MACHINARCHY_BENCH_TOKEN")
	}
	parallel := 8
	if v := os.Getenv("MACHINARCHY_BENCH_PARALLEL"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			b.Fatalf("MACHINARCHY_BENCH_PARALLEL=%q is not a positive number", v)
		}
		parallel = n
	}
	api := &realAPI{base: strings.TrimRight(base, "/"), token: token, client: &http.Client{Timeout: time.Minute}}
	run := func(selector string) map[string]any {
		return map[string]any{"targets": map[string]any{"selector": selector},
			"task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}, "concurrency": 10}
	}

	if selector := os.Getenv("MACHINARCHY_BENCH_SSH_SELECTOR"); selector != "" {
		b.Run("ssh-check", func(b *testing.B) {
			ids := api.hostIDs(b, selector)
			var checks []time.Duration
			for b.Loop() {
				// Ten checks at a time, as in BenchmarkFleet100/check.
				var mu sync.Mutex
				var wg sync.WaitGroup
				sem := make(chan struct{}, 10)
				for _, id := range ids {
					wg.Add(1)
					sem <- struct{}{}
					go func() {
						defer wg.Done()
						defer func() { <-sem }()
						var check struct {
							Ready  bool   `json:"ready"`
							Reason string `json:"reason"`
						}
						began := time.Now()
						err := api.call(http.MethodPost, "/api/v1/managed/hosts/"+id+"/check", nil, &check)
						elapsed := time.Since(began)
						if err != nil || !check.Ready {
							b.Errorf("check %s: ready=%t reason=%s err=%v", id, check.Ready, check.Reason, err)
						}
						mu.Lock()
						checks = append(checks, elapsed)
						mu.Unlock()
					}()
				}
				wg.Wait()
				if b.Failed() {
					b.FailNow()
				}
			}
			percentiles(b, "check", checks)
			b.ReportMetric(float64(len(ids)), "hosts")
		})
		b.Run("ssh-run", func(b *testing.B) {
			api.measure(b, len(api.hostIDs(b, selector)), run(selector))
		})
		// Several Operations at once: nothing limits SSH sessions across
		// Operations, so failed targets here are the signal for fleet-wide
		// admission. They are reported, not treated as a benchmark failure.
		b.Run("ssh-parallel", func(b *testing.B) {
			var runs []time.Duration
			var targets, failed int
			classes := map[string]int{}
			for b.Loop() {
				var mu sync.Mutex
				var wg sync.WaitGroup
				for range parallel {
					wg.Add(1)
					go func() {
						defer wg.Done()
						result, err := api.operation(run(selector))
						mu.Lock()
						defer mu.Unlock()
						if err != nil {
							b.Error(err)
							return
						}
						runs = append(runs, result.elapsed)
						targets += result.targets
						failed += result.failed
						for _, class := range result.errorClasses {
							classes[class]++
						}
					}()
				}
				wg.Wait()
				if b.Failed() {
					b.FailNow()
				}
			}
			percentiles(b, "run", runs)
			b.ReportMetric(float64(parallel), "operations-at-once")
			b.ReportMetric(float64(targets), "targets")
			b.ReportMetric(float64(failed), "failed-targets")
			if failed > 0 {
				b.Logf("failed targets by error class: %v", classes)
			}
		})
	}

	if selector := os.Getenv("MACHINARCHY_BENCH_AGENT_SELECTOR"); selector != "" {
		b.Run("agent-facts", func(b *testing.B) {
			api.measure(b, len(api.hostIDs(b, selector)), map[string]any{"targets": map[string]any{"selector": selector},
				"task": map[string]any{"name": "system.facts", "timeoutSeconds": 20}})
		})
	}
}
