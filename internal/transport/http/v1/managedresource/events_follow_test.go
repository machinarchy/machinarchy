package managedresource_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// follower follows one run as a browser's EventSource does: it reconnects a
// second after a stream ends, with the last event id it saw, until "done".
type follower struct {
	mu         sync.Mutex
	operation  resource.Operation
	text       map[string]string // by host/stream
	events     map[string]int
	outputs    int // in the current stream
	streams    int
	bytes      int64
	status     int
	lastID     string
	done       bool
	streamEnds chan struct{} // told of each end
}

func newFollower() *follower {
	return &follower{text: map[string]string{}, events: map[string]int{}, streamEnds: make(chan struct{}, 100)}
}

func (w *follower) follow(ctx context.Context, server *httptest.Server, role domain.Role, id resource.ID) {
	for ctx.Err() == nil {
		w.one(ctx, server, role, id)
		w.streamEnds <- struct{}{}
		if w.see(func() bool { return w.done || w.status != http.StatusOK }) {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func (w *follower) see(f func() bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return f()
}

func (w *follower) one(ctx context.Context, server *httptest.Server, role domain.Role, id resource.ID) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/managed/operations/"+string(id)+"/events", nil)
	if err != nil {
		return
	}
	request.Header.Set("X-Role", string(role))
	w.mu.Lock()
	if w.lastID != "" {
		request.Header.Set("Last-Event-ID", w.lastID)
	}
	w.streams, w.outputs = w.streams+1, 0
	w.mu.Unlock()
	answer, err := server.Client().Do(request)
	if err != nil {
		return
	}
	defer func() { _ = answer.Body.Close() }()
	w.mu.Lock()
	w.status = answer.StatusCode
	w.mu.Unlock()
	reader := bufio.NewReaderSize(answer.Body, 1<<16)
	var name, data string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		w.mu.Lock()
		w.bytes += int64(len(line))
		switch line = strings.TrimSuffix(line, "\n"); {
		case strings.HasPrefix(line, "id: "):
			w.lastID = line[4:]
		case strings.HasPrefix(line, "event: "):
			name = line[7:]
		case strings.HasPrefix(line, "data: "):
			data = line[6:]
		case line == "" && data != "":
			w.take(name, data)
			name, data = "", ""
		}
		w.mu.Unlock()
	}
}

func (w *follower) take(name, data string) {
	w.events[name]++
	switch name {
	case "operation":
		w.operation = resource.Operation{}
		_ = json.Unmarshal([]byte(data), &w.operation)
	case "output":
		var output resource.TargetOutput
		_ = json.Unmarshal([]byte(data), &output)
		w.outputs++
		w.text[string(output.HostID)+"/"+string(output.Stream)] = output.Text
	case "done":
		w.done = true
	}
}

// followedRun is a running Operation on n hosts: all have finished with full
// output but the last, which runs detached.
type followedRun struct {
	f     *apiFixture
	id    resource.ID
	hosts []resource.ID
	live  resource.LiveOutput
}

const fullStream = resource.CaptureHeadBytes + resource.CaptureTailBytes

func (f *apiFixture) followedRun(n int) *followedRun {
	f.t.Helper()
	ctx := context.Background()
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	profile, err := f.stores.ResourceProfiles.GetAccessProfile(ctx, 1, f.profile.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	run := &followedRun{f: f}
	var targets []resource.OperationTargetSpec
	for i := range n {
		host, err := f.app.CreateHost(ctx, owner, fmt.Sprintf("follow-%03d", i), nil, resource.HostSpec{AccessProfileID: f.profile.ID,
			AccessTarget: resource.HostAccessTarget{Endpoint: fmt.Sprintf("10.1.0.%d:22", i+1)}})
		if err != nil {
			f.t.Fatal(err)
		}
		run.hosts = append(run.hosts, host.Metadata.ID)
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: f.profile.ID, AccessProfileRevision: profile.CurrentRevision})
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{Targets: targets,
		Task: resource.ExecTask([]string{"secret-argument"}, true, 3600), Concurrency: n}, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
		f.t.Fatal(err)
	}
	revision := op.Revision
	if err := op.Start(time.Now()); err != nil {
		f.t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, op, revision); err != nil {
		f.t.Fatal(err)
	}
	run.id = op.ID
	for i, hostID := range run.hosts {
		if err := f.stores.Operations.RecordTargetLaunch(ctx, 1, op.ID, hostID, resource.LaunchHandle{Mode: "setsid", PID: 1,
			Endpoint: "10.1.0.1:22", LaunchedAt: time.Now(), Deadline: time.Now().Add(time.Hour)}); err != nil {
			f.t.Fatal(err)
		}
		if i < n-1 {
			run.finish(i, fmt.Sprintf("full-%03d-", i)+strings.Repeat("x", fullStream-9))
		}
	}
	return run
}

// finish ends a target with text as both of its streams.
func (r *followedRun) finish(i int, text string) {
	r.f.t.Helper()
	exit := 0
	var live resource.LiveOutput
	live.Stdout.Apply(0, int64(len(text)), []byte(text))
	live.Stderr.Apply(0, int64(len(text)), []byte(text))
	r.store(i, live)
	if err := r.f.stores.Operations.UpdateOperationTarget(context.Background(), resource.UpdateOperationTargetCommand{WorkspaceID: 1,
		OperationID: r.id, HostID: r.hosts[i], State: resource.TargetSucceeded, Result: live.Result(&exit, "")}); err != nil {
		r.f.t.Fatal(err)
	}
}

func (r *followedRun) store(i int, live resource.LiveOutput) {
	r.f.t.Helper()
	if err := r.f.stores.Operations.UpdateTargetLive(context.Background(), 1, r.id, r.hosts[i], live); err != nil {
		r.f.t.Fatal(err)
	}
}

// progress adds text to what the running last target wrote, as one poll does.
func (r *followedRun) progress(text string) {
	r.f.t.Helper()
	at := r.live.Stdout.Next
	r.live.Stdout.Apply(at, at+int64(len(text)), []byte(text))
	r.live.Polls++
	now := time.Now().UTC()
	r.live.LastContactAt = &now
	r.store(len(r.hosts)-1, r.live)
}

// end makes the Operation final; its targets are.
func (r *followedRun) end() {
	r.f.t.Helper()
	ctx := context.Background()
	op, err := r.f.stores.Operations.GetOperation(ctx, 1, r.id)
	if err != nil {
		r.f.t.Fatal(err)
	}
	revision := op.Revision
	op.Revision++
	now := time.Now().UTC()
	op.Status.State, op.FinishedAt = resource.OperationSucceeded, &now
	if err := r.f.stores.Operations.UpdateOperation(ctx, op, revision); err != nil {
		r.f.t.Fatal(err)
	}
}

// TestMeasureFollowing measures what following a run costs: 100 hosts with
// full output, 5 viewers, 25 seconds with one reconnect. Opt-in, so that its
// numbers are taken on a quiet machine: MACHINARCHY_MEASURE_EVENTS=1.
func TestMeasureFollowing(t *testing.T) {
	if os.Getenv("MACHINARCHY_MEASURE_EVENTS") == "" {
		t.Skip("set MACHINARCHY_MEASURE_EVENTS=1 to measure")
	}
	const viewers = 5
	f := newAPI(t)
	run := f.followedRun(100)
	server := httptest.NewServer(f.server)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var usage [2]syscall.Rusage
	var memory [2]runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memory[0])
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage[0])
	var wg sync.WaitGroup
	followers := make([]*follower, viewers)
	for i := range followers {
		followers[i] = newFollower()
		wg.Go(func() { followers[i].follow(ctx, server, domain.RoleOwner, run.id) })
	}
	poll := time.NewTicker(5 * time.Second)
	defer poll.Stop()
	for ctx.Err() == nil {
		select {
		case <-poll.C:
			run.progress("one more line\n")
		case <-ctx.Done():
		}
	}
	wg.Wait()
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage[1])
	runtime.ReadMemStats(&memory[1])
	cpu := func(u syscall.Rusage) time.Duration { return time.Duration(u.Utime.Nano() + u.Stime.Nano()) }
	var bytes int64
	for i, w := range followers {
		bytes += w.bytes
		t.Logf("viewer %d: %d streams, events %v, %.1f MB", i, w.streams, w.events, float64(w.bytes)/1e6)
	}
	t.Logf("together: %.1f MB sent, %.1f s CPU (server and clients), %.0f MB allocated", float64(bytes)/1e6,
		(cpu(usage[1]) - cpu(usage[0])).Seconds(), float64(memory[1].TotalAlloc-memory[0].TotalAlloc)/1e6)
}
