package e2e

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// The other way out of a shared identity: the copy is gone, and the owner lets
// the machine that is left go on. Nothing is done on it (ADR-134 §3).
func TestATrustedAgentTakesWorkAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	t.Parallel()
	monolith, agentBinary := builtBinaries(t)
	f := startOneAgentHost(t, monolith)
	state := filepath.Join(f.work, "agent", "state.json")
	original := start(t, agentBinary, f.agentEnv(state), filepath.Join(f.work, "agent.log"))
	reason := func() string { got, _ := f.ready(); return got }
	waitFor(t, 30*time.Second, "the host to be ready", func() bool { return reason() == "AgentConnected" })

	raw, err := os.ReadFile(state) // #nosec G304 -- the test's own file
	if err != nil {
		t.Fatal(err)
	}
	copyState := filepath.Join(f.work, "copy", "state.json")
	if err := os.MkdirAll(filepath.Dir(copyState), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	clone := start(t, agentBinary, f.agentEnv(copyState), filepath.Join(f.work, "copy.log"))
	t.Cleanup(func() {
		if t.Failed() {
			original.dump(t)
			clone.dump(t)
		}
	})
	waitFor(t, time.Minute, "the copy to be noticed", func() bool { return reason() == "AgentOnTwoMachines" })
	_ = clone.stop(t)
	// The machine that is left may hold a lease that was passed over: its next
	// renewals name it, and after them it renews alone.
	time.Sleep(15 * time.Second)

	trust := func() (status int, code string) {
		var agents struct {
			Items []struct {
				ID      string `json:"id"`
				HostID  string `json:"hostId"`
				Address string `json:"address"`
			} `json:"items"`
		}
		if status := f.client.do(t, http.MethodGet, "/api/v1/agents", nil, &agents); status != http.StatusOK {
			t.Fatalf("list the agents: %d", status)
		}
		var view struct {
			Metadata struct {
				Revision uint64 `json:"revision"`
			} `json:"metadata"`
		}
		if status := f.client.do(t, http.MethodGet, "/api/v1/managed/hosts/"+f.host, nil, &view); status != http.StatusOK {
			t.Fatalf("read the host: %d", status)
		}
		for _, agent := range agents.Items {
			if agent.HostID != f.host {
				continue
			}
			var answer json.RawMessage
			status = f.client.do(t, http.MethodPost, "/api/v1/managed/hosts/"+f.host+"/trust-agent", map[string]any{
				"expectedRevision": view.Metadata.Revision, "agentId": agent.ID, "expectedAddress": agent.Address}, &answer)
			var refused struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(answer, &refused)
			return status, refused.Code
		}
		t.Fatal("the host has no agent")
		return 0, ""
	}
	if status, code := trust(); status != http.StatusConflict || code != "agent_on_two_machines" {
		t.Fatalf("trust right after the copy stopped = %d %q", status, code)
	}

	// The ten minutes alone are the one thing a test cannot wait for: move the
	// last time the other machine was seen back in the database.
	passQuietTime(t, f)
	began := time.Now()
	if status, code := trust(); status != http.StatusOK {
		t.Fatalf("trust = %d %q", status, code)
	}
	waitFor(t, 30*time.Second, "the host to be ready", func() bool { return reason() == "AgentConnected" })
	if op := runCapability(t, f.client, "runtime.info", f.host); op.Status.State != "Succeeded" {
		t.Fatalf("a run after the trust = %+v", op)
	}
	took := time.Since(began)
	if took > 30*time.Second {
		t.Errorf("work was taken again only after %s", took.Round(time.Second))
	}
	t.Logf("a run succeeded %s after the trust", took.Round(time.Second))
}

// passQuietTime dates the last renewal of the other machine back by more than
// the time one machine has to renew alone.
func passQuietTime(t *testing.T, f oneAgentHost) {
	t.Helper()
	driver, source, mark := "", "", ""
	for _, entry := range f.database {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "MACHINARCHY_DATABASE_PATH":
			driver, source, mark = "sqlite", "file:"+value+"?_pragma=busy_timeout(10000)", "?"
		case "MACHINARCHY_DATABASE_URL":
			driver, source, mark = "pgx", value, "$1"
		}
	}
	db, err := sql.Open(driver, source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	result, err := db.ExecContext(t.Context(), "UPDATE agents SET orphan_named_at = "+mark+" WHERE shared_since IS NOT NULL", // #nosec G202 -- a placeholder
		sqldialect.Time(time.Now().Add(-resource.AgentAloneFor-time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		t.Fatalf("moved the quiet time of %d identities (%v)", rows, err)
	}
}

// A host whose clock is five minutes off says so, takes its agent back when the
// clock is set, and needs nothing else (ADR-134, roadmap 161.7).
func TestAHostWithAWrongClockSaysSoAndComesBack(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	t.Parallel()
	monolith, _ := builtBinaries(t)
	agentBinary := skewableAgent(t)
	f := startOneAgentHost(t, monolith)
	skew := filepath.Join(f.work, "clock-skew")
	setSkew := func(value string) {
		if err := os.WriteFile(skew, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	setSkew("0s")
	log := filepath.Join(f.work, "agent.log")
	agent := start(t, agentBinary, append(f.agentEnv(filepath.Join(f.work, "agent", "state.json")), "E2E_CLOCK_SKEW_FILE="+skew), log)
	t.Cleanup(func() {
		if t.Failed() {
			agent.dump(t)
		}
	})
	var message string
	says := func(want string) func() bool {
		return func() bool {
			var reason string
			reason, message = f.ready()
			return reason == want
		}
	}
	waitFor(t, 30*time.Second, "the host to be ready", says("AgentConnected"))

	setSkew("5m")
	began := time.Now()
	waitFor(t, time.Minute, "the host to name the clock", says("AgentClockWrong"))
	if !strings.Contains(message, "ahead of") {
		t.Errorf("message = %q", message)
	}
	t.Logf("after %s: %s", time.Since(began).Round(time.Second), message)
	waitFor(t, 30*time.Second, "the agent to name the clock", func() bool {
		raw, err := os.ReadFile(log) // #nosec G304 -- the test's own file
		return err == nil && strings.Contains(string(raw), "this host's clock is")
	})

	setSkew("0s")
	began = time.Now()
	waitFor(t, 30*time.Second, "the host to be ready again", says("AgentConnected"))
	if op := runCapability(t, f.client, "runtime.info", f.host); op.Status.State != "Succeeded" {
		t.Fatalf("a run after the clock was set = %+v", op)
	}
	t.Logf("ready %s after the clock was set", time.Since(began).Round(time.Second))
}

// skewableAgent builds the agent from its source with one change: the times it
// signs are off by what the file in E2E_CLOCK_SKEW_FILE says. No test can set
// the clock of the machine, and the server judges only the signed times.
func skewableAgent(t *testing.T) string {
	t.Helper()
	source := agentSource(t)
	dir := t.TempDir()
	app := filepath.Join(source, "internal", "app", "app.go")
	raw, err := os.ReadFile(app) // #nosec G304 -- the agent's source under test
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for old, new := range map[string]string{
		"SentAt: time.Now().UTC()":        "SentAt: testClock()",
		"wordWrongClock(err, time.Now())": "wordWrongClock(err, testClock())",
	} {
		if !strings.Contains(text, old) {
			t.Fatalf("%s no longer has %q; adjust this test", app, old)
		}
		text = strings.ReplaceAll(text, old, new)
	}
	clock := `package app

import (
	"os"
	"strings"
	"time"
)

func testClock() time.Time {
	raw, _ := os.ReadFile(os.Getenv("E2E_CLOCK_SKEW_FILE"))
	skew, _ := time.ParseDuration(strings.TrimSpace(string(raw)))
	return time.Now().Add(skew).UTC()
}
`
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{
		app: secretFile(t, dir, "app.go", text),
		filepath.Join(source, "internal", "app", "e2e_clock.go"): secretFile(t, dir, "e2e_clock.go", clock),
	}})
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "machinarchy-agent")
	if err := goBuild(source, "build", "-overlay", secretFile(t, dir, "overlay.json", string(overlay)), "-o", binary, "./cmd/machinarchy-agent"); err != nil {
		t.Fatal(err)
	}
	return binary
}
