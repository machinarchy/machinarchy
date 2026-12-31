package commands_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// A rule schedule whose server strings try to drive the terminal, and one that
// keeps its hosts, suspended and read by someone who cannot run commands.
const (
	nightlySchedule = `{"id":"s1","name":"nightly","spec":{"description":"nigh\u001b[31mtly",` +
		`"timetable":{"cron":"0 3 * * *","timeZone":"UTC","startingDeadlineSeconds":300},` +
		`"task":{"name":"exec.run","input":{"argv":["/opt/backup.sh"]},"timeoutSeconds":60},"concurrency":5,"retry":{"maxAttempts":3,"backoffSeconds":5},` +
		`"targets":{"selector":"tier=web"},"maxTargets":5},"enabled":true,"runsAs":{"userId":7,"apiTokenId":9},` +
		`"status":{"nextFireAt":"2026-12-04T03:00:00Z","lastFiring":{"scheduledFor":"2026-12-03T03:00:00Z","outcome":"refused","reason":"too_many\u001b[2J_targets"}},` +
		`"revision":4,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}`
	pinnedSchedule = `{"id":"s2","name":"pinned","spec":{"timetable":{"cron":"*/15 * * * *","timeZone":"UTC"},` +
		`"task":{"name":"exec.run","input":{},"timeoutSeconds":60},"concurrency":1,"hostIds":["h1"]},"enabled":false,"runsAs":{"userId":7},` +
		`"status":{"suspendedReason":"access_lost"},"revision":2,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}`
)

// schedulesServer is a managed API with the two schedules, web-01 in env
// staging and web-02 in the protected env production. tier=web selects both.
func schedulesServer(t *testing.T) *apiServer {
	t.Helper()
	web01 := hostJSON("h1", "web-01", 2, "p", "Active", "True", "Ready", `{"tier":"web"}`)
	web02 := hostJSON("h2", "web-02", 1, "p", "Active", "True", "Ready", `{"tier":"web"}`)

	// A reader gets no arguments; the list shows them to someone who may run.
	listed := strings.Replace(pinnedSchedule, `"argv":null`, `"argv":["uptime"]`, 1)
	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			_, _ = w.Write([]byte(`[{"id":1,"name":"production","description":"","protected":true},{"id":2,"name":"staging","description":""}]`))
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[` + web01 + "," + web02 + `]}`))
		case "POST /api/v1/managed/operations/preview":
			server.mu.Lock() // newAPIServer has read the body
			body := server.requests[len(server.requests)-1].Body
			server.mu.Unlock()
			hosts := web01 + "," + web02
			switch {
			case strings.Contains(string(body), "environment=staging"), strings.Contains(string(body), `"include":["web-01"]`):
				hosts = web01
			}
			_, _ = w.Write([]byte(`{"hosts":[` + hosts + `],"excluded":[],"unknownIncludes":[],"unknownExcludes":[],"targetsHash":"abc"}`))
		case "GET /api/v1/managed/schedules":
			_, _ = w.Write([]byte(`{"items":[` + listed + "," + nightlySchedule + `]}`))
		case "GET /api/v1/managed/schedules/nightly", "PUT /api/v1/managed/schedules/s1",
			"POST /api/v1/managed/schedules/s1/disable", "POST /api/v1/managed/schedules/s1/enable":
			_, _ = w.Write([]byte(nightlySchedule))
		case "GET /api/v1/managed/schedules/pinned", "POST /api/v1/managed/schedules/s2/enable":
			_, _ = w.Write([]byte(pinnedSchedule))
		case "POST /api/v1/managed/operations":
			// Held for approval, so that the command ends without watching.
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"11111111-1111-7111-8111-111111111111","spec":{},"status":{"state":"PendingApproval","targets":[]}}`))
		case "GET /api/v1/managed/operations/11111111-1111-7111-8111-111111111112":
			_, _ = w.Write([]byte(`{"id":"11111111-1111-7111-8111-111111111112","spec":{"reason":"rotate\u001b[31m logs","task":{"name":"exec.run","input":{"argv":["uptime"]},"timeoutSeconds":60}},"status":{"state":"PendingApproval","targets":[]}}`))
		case "GET /api/v1/managed/schedules/narrow":
			_, _ = w.Write([]byte(strings.Replace(nightlySchedule, `"maxTargets":5`, `"maxTargets":1`, 1)))
		case "GET /api/v1/managed/schedules/paused":
			_, _ = w.Write([]byte(strings.Replace(pinnedSchedule, `"input":{}`, `"input":{"argv":["uptime"]}`, 1)))
		case "GET /api/v1/managed/schedules/orphan":
			_, _ = w.Write([]byte(strings.NewReplacer(`"input":{}`, `"input":{"argv":["uptime"]}`, `["h1"]`, `["h1","gone"]`).Replace(pinnedSchedule)))
		case "POST /api/v1/managed/schedules":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(nightlySchedule))
		case "DELETE /api/v1/managed/schedules/s1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})

	return server
}

// written is the body of every request that changed a schedule.
func written(server *apiServer) []string {
	server.mu.Lock()
	defer server.mu.Unlock()
	var bodies []string
	for _, r := range server.requests {
		if r.Method != http.MethodGet && strings.HasPrefix(r.Path, "/api/v1/managed/schedules") {
			bodies = append(bodies, r.Method+" "+strings.TrimPrefix(r.Path, "/api/v1/managed/schedules")+" "+strings.TrimSpace(string(r.Body)))
		}
	}

	return bodies
}

func scheduleCLI(t *testing.T, server *apiServer, args ...string) result {
	t.Helper()

	return execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok"), "--env", "any"}, args...)...)
}

// createBody is what a create sent.
type createBody struct {
	Name               string         `json:"name"`
	Timetable          map[string]any `json:"timetable"`
	Task               map[string]any `json:"task"`
	Concurrency        float64        `json:"concurrency"`
	Retry              map[string]any `json:"retry"`
	HostIDs            []string       `json:"hostIds"`
	Targets            map[string]any `json:"targets"`
	MaxTargets         int            `json:"maxTargets"`
	ExpectTargetsHash  string         `json:"expectTargetsHash"`
	ConfirmEnvironment []string       `json:"confirmEnvironment"`
}

func sentCreate(t *testing.T, server *apiServer) createBody {
	t.Helper()
	sent := written(server)
	if len(sent) != 1 {
		t.Fatalf("writes = %v", sent)
	}
	_, body, _ := strings.Cut(strings.TrimPrefix(sent[0], "POST  "), "{")
	var decoded createBody
	if err := json.Unmarshal([]byte("{"+body), &decoded); err != nil {
		t.Fatalf("%v: %s", err, sent[0])
	}

	return decoded
}

func TestScheduleListAndShow(t *testing.T) {
	server := schedulesServer(t)
	got := scheduleCLI(t, server, "schedules")
	if got.code != 0 || strings.Contains(got.stdout, "\x1b") || !strings.Contains(got.stdout, "suspended: access_lost") ||
		!strings.Contains(got.stdout, local("2026-12-04T03:00:00Z")) || !strings.Contains(got.stdout, "refused: too_many") {
		t.Fatalf("list = %+v", got)
	}
	if got := scheduleCLI(t, server, "schedules", "-q"); got.stdout != "nightly\npinned\n" {
		t.Fatalf("-q = %+v", got)
	}
	got = scheduleCLI(t, server, "schedules", "show", "nightly")
	for _, want := range []string{"enabled", "Next run     " + local("2026-12-04T03:00:00Z"), "refused: too_many", "/opt/backup.sh", "tags tier=web (worked out every time, at most 5)", "up to 3 tries", "API token 9"} {
		if got.code != 0 || !strings.Contains(got.stdout, want) || strings.Contains(got.stdout, "\x1b") {
			t.Fatalf("show lacks %q = %+v", want, got)
		}
	}
	got = scheduleCLI(t, server, "schedules", "show", "pinned")
	if got.code != 0 || !strings.Contains(got.stdout, "these 1 host: web-01") || !strings.Contains(got.stdout, "hidden") {
		t.Fatalf("show pinned = %+v", got)
	}
	if got := scheduleCLI(t, server, "schedules", "show", "nope"); got.code != 6 || !strings.Contains(got.stderr, "no schedule") {
		t.Fatalf("unknown = %+v", got)
	}
}

func TestScheduleCreate(t *testing.T) {
	// A rule keeps the active env, is bounded and is bound to the preview.
	server := schedulesServer(t)
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "--env", "staging", "--yes",
		"schedules", "create", "nightly", "--cron", "0 3 * * *", "--on", "tier=web", "--max-targets", "5", "--", "/opt/backup.sh", "--full")
	if got.code != 0 {
		t.Fatalf("create = %+v", got)
	}
	sent := sentCreate(t, server)
	if sent.Name != "nightly" || sent.Targets["selector"] != "environment=staging,tier=web" || sent.MaxTargets != 5 || sent.ExpectTargetsHash != "abc" ||
		sent.HostIDs != nil || sent.ConfirmEnvironment != nil || sent.Task["name"] != "exec.run" || sent.Task["timeoutSeconds"] != 60.0 || sent.Concurrency != 5 || sent.Retry != nil {
		t.Fatalf("sent %+v", sent)
	}
	if !strings.Contains(got.stderr, "at most 5 hosts") || !strings.Contains(got.stderr, "API token") || !strings.Contains(got.stdout, "Next run: "+local("2026-12-04T03:00:00Z")) {
		t.Fatalf("output = %+v", got)
	}

	// Host names are kept as the hosts shown, without a rule.
	server = schedulesServer(t)
	got = scheduleCLI(t, server, "--yes", "schedules", "create", "facts", "--cron", "0 6 * * 1", "--on", "web-01", "--do", "system.facts")
	if got.code != 0 {
		t.Fatalf("create names = %+v", got)
	}
	if sent = sentCreate(t, server); !slices.Equal(sent.HostIDs, []string{"h1"}) || sent.Targets != nil || sent.ExpectTargetsHash != "" || sent.Task["name"] != "system.facts" || sent.Concurrency != 0 {
		t.Fatalf("sent %+v", sent)
	}

	// What can cut the connection is said before it is saved, and stops nothing.
	server = schedulesServer(t)
	got = scheduleCLI(t, server, "--yes", "schedules", "create", "weekly", "--cron", "0 6 * * 1", "--on", "web-01", "--", "sudo", "reboot")
	if got.code != 0 || !strings.Contains(got.stderr, "  Careful   This restarts web-01.") || sentCreate(t, server).Name != "weekly" {
		t.Fatalf("create with a reboot = %+v", got)
	}

	// A protected env needs its own confirmation, which is stored.
	create := []string{"schedules", "create", "n", "--cron", "0 3 * * *", "--on", "tier=web", "--max-targets", "5", "--", "uptime"}
	server = schedulesServer(t)
	if got = scheduleCLI(t, server, append([]string{"--yes"}, create...)...); got.code == 0 || len(written(server)) != 0 {
		t.Fatalf("protected with --yes only = %+v", got)
	}
	if got = scheduleCLI(t, server, append([]string{"--yes", "--confirm-env", "production"}, create...)...); got.code != 0 {
		t.Fatalf("confirmed = %+v", got)
	}
	if sent = sentCreate(t, server); !slices.Equal(sent.ConfirmEnvironment, []string{"production"}) {
		t.Fatalf("sent %+v", sent)
	}

	// Nothing is saved without a yes, with --dry-run, or past the bound.
	for name, args := range map[string][]string{
		"no yes":    {"schedules", "create", "n", "--cron", "0 3 * * *", "--on", "web-01", "--", "uptime"},
		"dry run":   {"--dry-run", "schedules", "create", "n", "--cron", "0 3 * * *", "--on", "web-01", "--", "uptime"},
		"too many":  {"--yes", "--confirm-env", "production", "schedules", "create", "n", "--cron", "0 3 * * *", "--on", "tier=web", "--max-targets", "1", "--", "uptime"},
		"unbounded": {"--yes", "schedules", "create", "n", "--cron", "0 3 * * *", "--on", "tier=web", "--", "uptime"},
	} {
		server := schedulesServer(t)
		got := scheduleCLI(t, server, args...)
		if (got.code == 0) != (name == "dry run") || len(written(server)) != 0 {
			t.Errorf("%s = %+v, writes %v", name, got, written(server))
		}
	}

	for _, args := range [][]string{
		{"n", "--on", "web-01", "--", "uptime"},
		{"n", "--cron", "", "--on", "web-01", "--", "uptime"},
		{"n", "--cron", "0 3 * * *", "--", "uptime"},
		{"n", "--cron", "0 3 * * *", "--on", "", "--group", "web", "--max-targets", "1", "--", "uptime"},
		{"n", "--cron", "0 3 * * *", "--on", "web-01"},
		{"n", "--cron", "0 3 * * *", "--on", "web-01", "--max-targets", "2", "--", "uptime"},
		{"n", "--cron", "0 3 * * *", "--on", "tier=web", "--max-targets", "201", "--", "uptime"},
		{"n", "--cron", "0 3 * * *", "--on", "web-01", "--detach", "--retry", "2", "--", "uptime"},
		{"n", "--cron", "0 3 * * *", "--on", "web-01", "--do", "system.facts", "--concurrency", "2"},
		{"n", "--cron", "0 3 * * *", "--on", "web-01", "--starting-deadline", "1s", "--", "uptime"},
		{"..", "--cron", "0 3 * * *", "--on", "web-01", "--", "uptime"},
	} {
		server := schedulesServer(t)
		if got := scheduleCLI(t, server, append([]string{"--yes", "schedules", "create"}, args...)...); got.code != 2 || len(written(server)) != 0 {
			t.Errorf("%v = %+v", args, got)
		}
	}
}

func TestScheduleChanges(t *testing.T) {
	run := func(args ...string) (result, []string) {
		t.Helper()
		server := schedulesServer(t)
		got := scheduleCLI(t, server, args...)

		return got, written(server)
	}

	// An update keeps what it does not name, confirms protected envs again and
	// carries the revision read. A new program is not assumed safe to repeat.
	got, sent := run("--yes", "--confirm-env", "production", "schedules", "update", "nightly", "--cron", "30 2 * * *")
	if got.code != 0 || len(sent) != 1 || !strings.Contains(sent[0], `"expectedRevision":4`) || !strings.Contains(sent[0], `"cron":"30 2 * * *"`) ||
		!strings.Contains(sent[0], `"maxAttempts":3`) || !strings.Contains(sent[0], `"selector":"tier=web"`) || !strings.Contains(sent[0], `"expectTargetsHash":"abc"`) ||
		!strings.Contains(sent[0], `"confirmEnvironment":["production"]`) {
		t.Fatalf("update = %+v, sent %v", got, sent)
	}
	got, sent = run("--yes", "--confirm-env", "production", "schedules", "update", "nightly", "--", "/opt/other.sh")
	if got.code != 0 || len(sent) != 1 || strings.Contains(sent[0], "retry") || !strings.Contains(sent[0], "/opt/other.sh") {
		t.Fatalf("new program = %+v, sent %v", got, sent)
	}
	if got, sent = run("--yes", "schedules", "update", "nightly", "--cron", "30 2 * * *"); got.code == 0 || len(sent) != 0 {
		t.Fatalf("update without the env confirmed = %+v", got)
	}
	for _, args := range [][]string{{"update", "nightly"}, {"update", "nightly", "--except", "web-01"}} {
		if got, sent = run(append([]string{"--yes", "schedules"}, args...)...); got.code != 2 || len(sent) != 0 {
			t.Errorf("%v = %+v", args, got)
		}
	}

	got, sent = run("--yes", "--confirm-env", "production", "schedules", "enable", "nightly")
	if got.code != 0 || len(sent) != 1 || sent[0] != `POST /s1/enable {"expectedRevision":4,"confirmEnvironment":["production"]}` {
		t.Fatalf("enable = %+v, sent %v", got, sent)
	}
	got, sent = run("--yes", "schedules", "enable", "pinned")
	if got.code != 0 || len(sent) != 1 || sent[0] != `POST /s2/enable {"expectedRevision":2}` {
		t.Fatalf("enable pinned = %+v, sent %v", got, sent)
	}
	if got, sent = run("schedules", "enable", "nightly"); got.code == 0 || len(sent) != 0 {
		t.Fatalf("enable without a yes = %+v", got)
	}
	got, sent = run("schedules", "disable", "nightly")
	if got.code != 0 || len(sent) != 1 || sent[0] != `POST /s1/disable {"expectedRevision":4}` {
		t.Fatalf("disable = %+v, sent %v", got, sent)
	}
	if got, sent = run("schedules", "delete", "nightly"); got.code == 0 || len(sent) != 0 {
		t.Fatalf("delete without a yes = %+v", got)
	}
	if got, sent = run("--yes", "schedules", "delete", "nightly"); got.code != 0 || len(sent) != 1 {
		t.Fatalf("delete = %+v", got)
	}
	if got, sent = run("--dry-run", "schedules", "disable", "nightly"); got.code != 2 || len(sent) != 0 {
		t.Fatalf("disable --dry-run = %+v", got)
	}
}

func TestSchedulesOnAnOlderServer(t *testing.T) {
	old := newAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
	})
	for _, args := range [][]string{
		{"schedules"},
		{"--yes", "schedules", "create", "n", "--cron", "0 3 * * *", "--on", "web-01", "--", "uptime"},
	} {
		got := scheduleCLI(t, old, args...)
		if got.code != 6 || !strings.Contains(got.stderr, "no scheduled runs") {
			t.Errorf("%v = %+v", args, got)
		}
	}
	if got := scheduleCLI(t, old, "schedules", "show", "n"); got.code != 6 || !strings.Contains(got.stderr, "older than scheduled runs") {
		t.Errorf("show = %+v", got)
	}
}

// submitted is the body of every run that was sent.
func submitted(server *apiServer) []string {
	server.mu.Lock()
	defer server.mu.Unlock()
	var bodies []string
	for _, r := range server.requests {
		if r.Method == http.MethodPost && r.Path == "/api/v1/managed/operations" {
			bodies = append(bodies, string(r.Body))
		}
	}

	return bodies
}

func TestScheduleRunNow(t *testing.T) {
	// The schedule's command, rule and limits, sent as an ordinary run by the
	// person who asks; the schedule itself is not written.
	server := schedulesServer(t)
	got := scheduleCLI(t, server, "--yes", "--confirm-env", "production", "schedules", "run", "nightly")
	sent := submitted(server)
	if got.code != clierr.ExitApprovalPending || len(sent) != 1 || len(written(server)) != 0 {
		t.Fatalf("run = %+v, sent %v, wrote %v", got, sent, written(server))
	}
	for _, want := range []string{`"selector":"tier=web"`, `"expectTargetsHash":"abc"`, `"argv":["/opt/backup.sh"]`, `"timeoutSeconds":60`, `"concurrency":5`, `"maxAttempts":3`} {
		if !strings.Contains(sent[0], want) {
			t.Errorf("sent lacks %s: %s", want, sent[0])
		}
	}
	if !strings.Contains(got.stderr, "production (protected)") && !strings.Contains(got.stderr, "production 1 (protected)") {
		t.Errorf("no preview: %s", got.stderr)
	}

	// The stored confirmation of the schedule is not the person's.
	for name, args := range map[string][]string{
		"protected env":  {"--yes", "schedules", "run", "nightly"},
		"no yes":         {"schedules", "run", "paused"},
		"over the bound": {"--yes", "--confirm-env", "production", "schedules", "run", "narrow"},
		"a host is gone": {"--yes", "schedules", "run", "orphan"},
		"hidden command": {"--yes", "schedules", "run", "pinned"},
		"unknown":        {"--yes", "schedules", "run", "nope"},
	} {
		server = schedulesServer(t)
		if got := scheduleCLI(t, server, args...); got.code == 0 || len(submitted(server)) != 0 {
			t.Errorf("%s = %+v, sent %v", name, got, submitted(server))
		}
	}

	server = schedulesServer(t)
	if got := scheduleCLI(t, server, "--dry-run", "--confirm-env", "production", "schedules", "run", "nightly"); got.code != 0 || len(submitted(server)) != 0 {
		t.Fatalf("dry run = %+v", got)
	}

	// A chosen env is not passed over.
	server = schedulesServer(t)
	got = execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "--env", "staging", "--yes", "--confirm-env", "production", "schedules", "run", "nightly")
	if got.code == 0 || len(submitted(server)) != 0 || !strings.Contains(got.stderr, "--env any") {
		t.Fatalf("other env = %+v", got)
	}

	// A schedule that does not fire says so before it asks.
	server = schedulesServer(t)
	got = scheduleCLI(t, server, "schedules", "run", "paused")
	if !strings.Contains(got.stderr, "suspended: access_lost") || !strings.Contains(got.stderr, "stays as it is") {
		t.Fatalf("suspended = %+v", got)
	}
}

// With no environment chosen a stored rule keeps "default" and never picks up
// the hosts of another environment, on a terminal either: `run` alone does.
func TestScheduleRuleKeepsDefaultWhenNoEnvIsChosen(t *testing.T) {
	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			_, _ = w.Write([]byte(`[{"id":1,"name":"default","description":""},{"id":2,"name":"staging","description":""}]`))
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "POST /api/v1/managed/operations/preview":
			server.mu.Lock() // newAPIServer has read the body
			body := server.requests[len(server.requests)-1].Body
			server.mu.Unlock()
			hosts := hostJSON("h1", "web-01", 2, "p", "Active", "True", "Ready", `{"tier":"web"}`)
			if strings.Contains(string(body), "environment=default") {
				hosts = ""
			}
			_, _ = w.Write([]byte(`{"hosts":[` + hosts + `],"excluded":[],"unknownIncludes":[],"unknownExcludes":[],"targetsHash":"abc"}`))
		case "GET /api/v1/managed/schedules":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "schedules", "create", "nightly", "--cron", "0 3 * * *",
		"--on", "tier=web", "--max-targets", "5", "--yes", "--", "uptime")
	if got.code != clierr.ExitNotFound || len(written(server)) != 0 || !strings.Contains(got.stderr, `no hosts match in environment "default"; they are in: staging 1`) {
		t.Fatalf("schedule = %+v", got)
	}
}
