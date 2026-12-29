package commands_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

// plainDigest names revision 2.
var plainDigest = "sha256:" + strings.Repeat("b", 64)

const (
	motdID   = "11111111-1111-4111-8111-111111111111"
	motdJSON = `{"id":"` + motdID + `","workspaceId":1,"name":"motd","latestRevision":2,"createdAt":"2026-12-01T10:00:00Z","createdBy":7}`
	// hidden is a configuration whose text the caller may not read.
	hiddenID = "44444444-4444-4444-8444-444444444444"
	// Revision 1 refers to a secret; revision 2 is plain, with content that
	// tries to drive the terminal.
	secretRevisionJSON = `{"configurationId":"` + motdID + `","number":1,"sha256":"aa","createdAt":"2026-12-01T10:00:00Z","createdBy":7,` +
		`"document":{"apiVersion":"machinarchy.io/config/v1","items":[{"id":"a","type":"file","spec":{"path":"/etc/k","contentFrom":{"secret":{"id":"22222222-2222-4222-8222-222222222222","version":1}}}}]}}`
	plainRevisionJSON = `{"configurationId":"` + motdID + `","number":2,"sha256":"bb","createdAt":"2026-12-02T10:00:00Z","createdBy":7,` +
		`"document":{"apiVersion":"machinarchy.io/config/v1","items":[{"id":"a","type":"file","spec":{"path":"/etc/motd","content":"hi\u001b[2J\u202e"}}]}}`
	webAssignment = `{"id":"a1","workspaceId":1,"name":"web-motd","configurationId":"` + motdID + `","revision":2,"mode":"detect",` +
		`"targets":{"selector":"tier=web"},"maxTargets":5,"resourceVersion":3,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-02T10:00:00Z",` +
		`"createdBy":7,"updatedBy":7,"updatedByTokenId":9}`
	keysAssignment = `{"id":"a2","workspaceId":1,"name":"keys","configurationId":"` + motdID + `","revision":1,"mode":"detect",` +
		`"targets":{"include":["web-01"]},"maxTargets":1,"resourceVersion":1,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z",` +
		`"createdBy":7,"updatedBy":7,"acceptedHosts":[{"hostId":"h1","binding":"cc"}],"acceptanceRequired":["h1"]}`
)

// configsServer has the configuration motd with its two revisions, a plain
// assignment and a secret-bearing one. web-02 is in the protected env.
func configsServer(t *testing.T) *apiServer {
	t.Helper()
	web01 := hostJSON("h1", "web-01", 2, "p", "Active", "True", "Ready", `{"tier":"web"}`)
	web02 := hostJSON("h2", "web-02", 1, "p", "Active", "True", "Ready", `{"tier":"web"}`)
	const configs, assignments = "/api/v1/managed/configurations", "/api/v1/managed/config-assignments"

	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		write := func(status int, body string) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			write(200, `[{"id":1,"name":"production","description":"","protected":true},{"id":2,"name":"staging","description":""}]`)
		case "GET /api/v1/managed/hosts":
			write(200, `{"items":[`+web01+","+web02+`]}`)
		case "POST /api/v1/managed/operations/preview":
			server.mu.Lock() // newAPIServer has read the body
			body := string(server.requests[len(server.requests)-1].Body)
			server.mu.Unlock()
			hosts := web01 + "," + web02
			if strings.Contains(body, `"include":["web-01"]`) {
				hosts = web01
			}
			if strings.Contains(body, "tier=new") {
				hosts = ""
			}
			write(200, `{"hosts":[`+hosts+`],"excluded":[],"unknownIncludes":[],"unknownExcludes":[],"targetsHash":"abc"}`)
		case "GET " + configs:
			write(200, `{"items":[`+motdJSON+`]}`)
		case "GET " + configs + "/motd", "GET " + configs + "/" + motdID:
			write(200, motdJSON)
		case "POST " + configs:
			write(201, motdJSON)
		case "POST " + configs + "/validate":
			server.mu.Lock()
			body := string(server.requests[len(server.requests)-1].Body)
			server.mu.Unlock()
			if strings.Contains(body, "relative") {
				write(400, `{"error":"invalid configuration: \"/items/0/spec/path\" invalid_value (item a)","code":"invalid_request"}`)
			} else {
				write(200, `{"items":1,"secretReferences":0,"sha256":"bb"}`)
			}
		case "GET " + configs + "/" + motdID + "/revisions":
			write(200, `{"items":[{"configurationId":"`+motdID+`","number":1,"sha256":"aa","createdAt":"2026-12-01T10:00:00Z","createdBy":7}]}`)
		case "POST " + configs + "/" + motdID + "/revisions":
			write(201, plainRevisionJSON)
		case "GET " + configs + "/" + hiddenID:
			write(200, strings.ReplaceAll(strings.ReplaceAll(motdJSON, motdID, hiddenID), `"motd"`, `"hidden"`))
		case "GET " + configs + "/hidden":
			write(200, strings.ReplaceAll(strings.ReplaceAll(motdJSON, motdID, hiddenID), `"motd"`, `"hidden"`))
		case "GET " + configs + "/" + hiddenID + "/revisions/1", "GET " + configs + "/" + hiddenID + "/revisions/2":
			write(200, `{"configurationId":"`+hiddenID+`","number":2,"sha256":"bb","createdAt":"2026-12-02T10:00:00Z","createdBy":7,`+
				`"textHidden":true,"itemNames":[{"id":"conf","type":"file","target":"/etc/motd\u001b[2J"}]}`)
		case "GET " + configs + "/" + motdID + "/revisions/1":
			write(200, secretRevisionJSON)
		case "GET " + configs + "/" + motdID + "/revisions/2", "GET " + configs + "/" + motdID + "/revisions/" + plainDigest:
			write(200, plainRevisionJSON)
		case "DELETE " + configs + "/" + motdID:
			write(409, `{"error":"a config assignment uses this configuration","code":"conflict"}`)
		case "GET " + assignments:
			write(200, `{"items":[`+webAssignment+","+keysAssignment+`]}`)
		case "GET " + assignments + "/web-motd", "PUT " + assignments + "/a1":
			write(200, webAssignment)
		case "GET " + assignments + "/keys", "PUT " + assignments + "/a2":
			write(200, keysAssignment)
		case "POST " + assignments:
			write(201, webAssignment)
		case "POST " + assignments + "/a1/rollback":
			write(200, `{"assignment":`+strings.Replace(webAssignment, `"revision":2`, `"revision":1`, 1)+`,"planError":"the target rule matches no hosts"}`)
		case "POST " + assignments + "/a2/promote":
			write(200, `{"assignment":`+strings.Replace(keysAssignment, `"revision":1`, `"revision":2`, 1)+
				`,"plan":{"id":"33333333-3333-4333-8333-333333333333","assignmentId":"a2","revision":2,"state":"complete","hosts":[]}}`)
		case "POST " + assignments + "/a1/approval":
			write(200, strings.Replace(webAssignment, `"resourceVersion":3`, `"resourceVersion":3,"enforcement":{"state":"active","approvedBy":4}`, 1))
		case "POST " + assignments + "/a1/pauses":
			write(201, `{"id":"p1","kind":"suppression","startsAt":"2027-01-15T01:00:00Z","endsAt":"2027-01-15T06:00:00Z","reason":"kernel upgrade","createdBy":4}`)
		case "DELETE " + assignments + "/a1/pauses/p1":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE " + assignments + "/a1":
			w.WriteHeader(http.StatusNoContent)
		default:
			write(404, `{"error":"no route","code":"not_found"}`)
		}
	})

	return server
}

// configWrites is every request that changes a configuration or an assignment,
// with the credential it was sent with.
func configWrites(server *apiServer) []string {
	server.mu.Lock()
	defer server.mu.Unlock()
	var writes []string
	for _, r := range server.requests {
		if r.Method != http.MethodGet && strings.HasPrefix(r.Path, "/api/v1/managed/config") {
			writes = append(writes, strings.TrimSpace(r.Auth+" "+r.Method+" "+strings.TrimPrefix(r.Path, "/api/v1/managed/")+" "+string(r.Body)))
		}
	}

	return writes
}

// twoCredentials is a config whose session and API token differ.
func twoCredentials(t *testing.T, server *apiServer) string {
	t.Helper()

	return seed(t, server.URL,
		cred.Credential{Kind: cred.KindSession, Secret: "sess", User: "maxim"},
		cred.Credential{Kind: cred.KindToken, Secret: "pat"})
}

func documentFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "doc.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestConfigsCommands(t *testing.T) {
	plain := "apiVersion: machinarchy.io/config/v1\nitems: [{id: a, type: file, spec: {path: /etc/motd, content: hi}}]\n"
	secret := "apiVersion: machinarchy.io/config/v1\nitems: [{id: a, type: file, spec: {path: /etc/k, contentFrom: {secret: {id: x, version: 1}}}}]\n"

	cases := []struct {
		name   string
		args   []string
		code   int
		want   string // in stdout or stderr
		writes []string
	}{
		{name: "list", args: []string{"configs"}, want: "motd"},
		{name: "revisions", args: []string{"configs", "revisions", "motd"}, want: "aa"},
		{name: "show", args: []string{"configs", "show", "motd"}, want: "2 of 2"},
		{name: "show without the text", args: []string{"configs", "show", "hidden"}, want: "conf  file  /etc/motd"},
		{name: "who reads the text", args: []string{"configs", "show", "hidden"}, want: "owners and operators only"},
		{name: "diff without the text", args: []string{"configs", "diff", "hidden"}, code: 3, want: "owners and operators only"},
		{name: "an earlier revision", args: []string{"configs", "show", "motd", "--revision", "1"}, want: "contentFrom"},
		{name: "a revision by digest", args: []string{"configs", "show", "motd", "--revision", plainDigest}, want: "2 of 2"},
		{name: "an unknown digest", args: []string{"configs", "show", "motd", "--revision", "sha256:" + strings.Repeat("c", 64)}, code: 6, want: "no revision of this configuration has that digest"},
		{name: "a shortened digest", args: []string{"configs", "show", "motd", "--revision", "sha256:bbbb"}, code: 2, want: "all 64"},
		{name: "revision zero", args: []string{"configs", "show", "motd", "--revision", "0"}, code: 2, want: "1 or more"},
		{name: "validate", args: []string{"configs", "validate", documentFile(t, plain)}, want: "is valid: 1 item. Nothing was stored.",
			writes: []string{"Bearer pat POST configurations/validate {"}},
		{name: "validate uses the owner session for a secret", args: []string{"configs", "validate", documentFile(t, secret)}, want: "is valid",
			writes: []string{"Bearer sess POST configurations/validate {"}},
		{name: "validate names the line", args: []string{"configs", "validate", documentFile(t, "items:\n  - id: a\n    spec:\n      path: relative\n")}, code: 2,
			want: "see line 4", writes: []string{"Bearer pat POST configurations/validate {"}},
		{name: "validate without a file", args: []string{"configs", "validate", "/does/not/exist"}, code: 2, want: "open /does/not/exist"},
		{name: "diff", args: []string{"configs", "diff", "motd"}, want: "2 lines added, 5 lines removed."},
		{name: "diff names the lines", args: []string{"configs", "diff", "motd", "1", "2"}, want: "-        contentFrom:"},
		{name: "diff the other way", args: []string{"configs", "diff", "motd", "2", "1"}, want: "+        contentFrom:"},
		{name: "diff for a script", args: []string{"configs", "diff", "motd", "-o", "json"}, want: `"same": false`},
		{name: "diff of a revision with itself", args: []string{"configs", "diff", "motd", "2"}, code: 2, want: "two different revisions"},
		{name: "diff of an unknown revision", args: []string{"configs", "diff", "motd", "9"}, code: 6, want: "revision 9"},
		{name: "unknown name", args: []string{"configs", "show", "nothing"}, code: 6, want: "no configuration"},
		{name: "create uses the API token", args: []string{"configs", "create", "motd", "--file", documentFile(t, plain)},
			want: "revision 2", writes: []string{"Bearer pat POST configurations {"}},
		{name: "secret content uses the owner session", args: []string{"configs", "create", "motd", "--file", documentFile(t, secret)},
			want: "Created", writes: []string{"Bearer sess POST configurations {"}},
		{name: "publish names the latest revision", args: []string{"configs", "publish", "motd", "--file", documentFile(t, plain)},
			want: "Published revision 2", writes: []string{`Bearer pat POST configurations/` + motdID + `/revisions {"expectedRevision":2`}},
		{name: "publish with an expected revision", args: []string{"configs", "publish", "motd", "--expected-revision", "1", "--file", documentFile(t, secret)},
			want: "Published", writes: []string{`Bearer sess POST configurations/` + motdID + `/revisions {"expectedRevision":1`}},
		{name: "create needs a document", args: []string{"configs", "create", "motd"}, code: 2, want: "--file"},
		{name: "bad name", args: []string{"configs", "create", "No Name", "--file", "x"}, code: 2, want: "cannot be a configuration name"},
		{name: "document too large", args: []string{"configs", "create", "motd", "--file", documentFile(t, strings.Repeat("a", 256<<10+1))},
			code: 2, want: "larger than"},
		{name: "delete needs a confirmation", args: []string{"configs", "delete", "motd"}, code: 2, want: "--yes"},
		{name: "delete in use", args: []string{"configs", "delete", "motd", "--yes"}, code: 7, want: "uses this configuration",
			writes: []string{"Bearer pat DELETE configurations/" + motdID}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := configsServer(t)
			got := runAuth(t, authRun{config: twoCredentials(t, server)}, c.args...)
			if got.code != c.code || !strings.Contains(got.stdout+got.stderr, c.want) {
				t.Fatalf("result = %+v, want code %d with %q", got.result, c.code, c.want)
			}
			assertWrites(t, server, c.writes)
		})
	}

	t.Run("a document cannot drive the terminal", func(t *testing.T) {
		got := runAuth(t, authRun{config: twoCredentials(t, configsServer(t))}, "configs", "show", "motd")
		if strings.ContainsAny(got.stdout, "\x1b\u202e") {
			t.Fatalf("stdout = %q", got.stdout)
		}
	})
	t.Run("a server without configurations", func(t *testing.T) {
		server := newAPIServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
		got := runAuth(t, authRun{config: twoCredentials(t, server)}, "configs")
		if got.code != 6 || !strings.Contains(got.stderr, "stores no configurations") {
			t.Fatalf("result = %+v", got.result)
		}
	})
	t.Run("secret content without a login session sends nothing", func(t *testing.T) {
		server := configsServer(t)
		path := seed(t, server.URL, cred.Credential{Kind: cred.KindToken, Secret: "pat"})
		got := runAuth(t, authRun{config: path}, "configs", "create", "motd", "--file", documentFile(t, secret))
		if got.code == 0 || len(configWrites(server)) != 0 {
			t.Fatalf("result = %+v, writes %v", got.result, configWrites(server))
		}
	})
}

// assertWrites compares the writes by prefix, in order.
func assertWrites(t *testing.T, server *apiServer, want []string) {
	t.Helper()
	got := configWrites(server)
	if len(got) != len(want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("write = %s, want prefix %s", got[i], want[i])
		}
	}
}

func TestAssignmentsCommands(t *testing.T) {
	const post = `Bearer pat POST config-assignments {"name":"web-motd","configurationId":"` + motdID +
		`","revision":2,"mode":"detect","targets":{"selector":"tier=web"},"maxTargets":5,`
	create := []string{"assignments", "create", "web-motd", "--configuration", "motd", "--on", "tier=web", "--env", "any"}
	with := func(extra ...string) []string { return append(append([]string(nil), create...), extra...) }
	fresh := func(extra ...string) []string {
		return append([]string{"assignments", "create", "new", "--configuration", "motd", "--on", "tier=new", "--max-targets", "5", "--yes"}, extra...)
	}

	cases := []struct {
		name   string
		args   []string
		code   int
		want   string
		writes []string
	}{
		{name: "list", args: []string{"assignments"}, want: "web-motd"},
		{name: "show", args: []string{"assignments", "show", "web-motd"}, want: "with API token 9"},
		{name: "show names hosts to accept again", args: []string{"assignments", "show", "keys"}, want: "assignments update keys --accept"},
		{name: "create sends the confirmed env and the preview hash", args: with("--max-targets", "5", "--yes", "--confirm-env", "production"),
			want: "No host is changed", writes: []string{post + `"confirmEnvironment":["production"],"expectTargetsHash":"abc"}`}},
		{name: "create sends the batch limit", args: with("--max-targets", "5", "--max-batch-size", "2", "--yes", "--confirm-env", "production"),
			want: "2 hosts at once", writes: []string{post + `"maxBatchSize":2,"confirmEnvironment":["production"],`}},
		{name: "batch limit out of range", args: with("--max-targets", "5", "--max-batch-size", "-1"), code: 2, want: "--max-batch-size must be"},
		{name: "yes does not confirm a protected env", args: with("--max-targets", "5", "--yes"), code: 2, want: "production"},
		{name: "dry run", args: with("--max-targets", "5", "--dry-run"), want: "nothing was saved"},
		{name: "no host yet", args: fresh("--env", "staging"), code: 6, want: "no hosts match"},
		{name: "waiting for the first host", args: fresh("--env", "staging", "--wait-for-hosts"), want: `waits for the first one in env "staging"`,
			writes: []string{`Bearer pat POST config-assignments {"name":"new","configurationId":"` + motdID +
				`","revision":2,"mode":"detect","targets":{"selector":"environment=staging,tier=new"},"maxTargets":5,"waitForHosts":true,"expectTargetsHash":"abc"}`}},
		{name: "waiting in a protected env", args: fresh("--env", "production", "--wait-for-hosts"), code: 2, want: "production"},
		{name: "waiting needs an env", args: fresh("--env", "any", "--wait-for-hosts"), code: 2, want: "say in which env"},
		{name: "max-targets is required", args: with(), code: 2, want: "--max-targets is required"},
		{name: "more hosts than max-targets", args: with("--max-targets", "1", "--yes"), code: 2, want: "more than --max-targets 1"},
		{name: "empty on", args: []string{"assignments", "create", "x", "--configuration", "motd", "--on", "", "--max-targets", "1"},
			code: 2, want: "--on needs a target"},
		{name: "unknown revision", args: with("--max-targets", "5", "--revision", "9"), code: 6, want: "no revision 9"},
		{name: "update keeps what is not named", args: []string{"assignments", "update", "web-motd", "--max-targets", "6", "--yes", "--confirm-env", "production"},
			want: "Updated", writes: []string{`Bearer pat PUT config-assignments/a1 {"expectedResourceVersion":3,"configurationId":"` + motdID +
				`","revision":2,"mode":"detect","targets":{"selector":"tier=web"},"maxTargets":6,`}},
		{name: "accepting again uses the owner session", args: []string{"assignments", "update", "keys", "--accept", "--yes"},
			want: "Updated", writes: []string{`Bearer sess PUT config-assignments/a2 {"expectedResourceVersion":1,`}},
		{name: "replacing secret content uses the owner session", args: []string{"assignments", "update", "keys", "--revision", "2", "--yes"},
			want: "you accept these exact hosts", writes: []string{`Bearer sess PUT config-assignments/a2 {"expectedResourceVersion":1,`}},
		{name: "update by digest sends the number", args: []string{"assignments", "update", "keys", "--revision", plainDigest, "--yes"},
			want: "Updated", writes: []string{`Bearer sess PUT config-assignments/a2 {"expectedResourceVersion":1,"configurationId":"` + motdID + `","revision":2,`}},
		{name: "create by an unknown digest", args: with("--max-targets", "5", "--revision", "sha256:"+strings.Repeat("c", 64)), code: 6, want: "has that digest"},
		{name: "rollback sends the revision and says when there is no plan",
			args: []string{"assignments", "rollback", "web-motd", "--to", "1", "--yes", "--confirm-env", "production"},
			code: 1, want: "the assignment moved, but no plan was created",
			writes: []string{`Bearer sess POST config-assignments/a1/rollback {"expectedResourceVersion":3,"to":1,"expectTargetsHash":"abc","confirmEnvironment":["production"]}`}},
		{name: "promote shows the plan", args: []string{"assignments", "promote", "keys", "--from", "web-motd", "--yes"},
			want: "moved from revision 1 to 2", writes: []string{`Bearer sess POST config-assignments/a2/promote {"expectedResourceVersion":1,"from":"a1","expectTargetsHash":"abc"}`}},
		{name: "promote dry run", args: []string{"assignments", "promote", "keys", "--from", "web-motd", "--dry-run"}, want: "nothing was saved"},
		{name: "promote needs a confirmation", args: []string{"assignments", "promote", "keys", "--from", "web-motd"}, code: 2, want: "--yes"},
		{name: "promote needs a source", args: []string{"assignments", "promote", "keys"}, code: 2, want: "--from"},
		{name: "promoting the pinned revision", args: []string{"assignments", "promote", "web-motd", "--from", "web-motd"}, code: 2, want: "already pins revision 2"},
		{name: "rolling forward", args: []string{"assignments", "rollback", "keys", "--to", "2"}, code: 2, want: "not a rollback"},
		{name: "rollback needs a revision", args: []string{"assignments", "rollback", "web-motd"}, code: 2, want: "--to"},
		{name: "update needs a change", args: []string{"assignments", "update", "keys"}, code: 2, want: "say what to change"},
		{name: "approving enforcement uses the owner session", args: []string{"assignments", "approve", "web-motd", "--yes"},
			want: "Enforcement of web-motd: active, approved by user 4", writes: []string{`Bearer sess POST config-assignments/a1/approval {"expectedResourceVersion":3}`}},
		{name: "approving needs a confirmation", args: []string{"assignments", "approve", "web-motd"}, code: 2, want: "--yes"},
		{name: "approving needs a name", args: []string{"assignments", "approve"}, code: 2, want: "accepts 1 arg"},
		{name: "pausing sets a suppression", args: []string{"assignments", "pause", "web-motd", "--until", "2027-01-15T06:00:00Z", "--reason", "kernel upgrade"},
			want: "Suppression of web-motd", writes: []string{`Bearer pat POST config-assignments/a1/pauses {"kind":"suppression","endsAt":"2027-01-15T06:00:00Z","reason":"kernel upgrade"}`}},
		{name: "pausing with --from sets a window", args: []string{"assignments", "pause", "web-motd", "--from", "2027-01-15T01:00:00Z", "--until", "2027-01-15T06:00:00Z", "--reason", "kernel upgrade"},
			want: "Suppression of web-motd", writes: []string{`Bearer pat POST config-assignments/a1/pauses {"kind":"window","startsAt":"2027-01-15T01:00:00Z","endsAt":"2027-01-15T06:00:00Z","reason":"kernel upgrade"}`}},
		{name: "a pause needs a reason", args: []string{"assignments", "pause", "web-motd", "--until", "2027-01-15T06:00:00Z"}, code: 2, want: "reason"},
		{name: "a pause needs a time", args: []string{"assignments", "pause", "web-motd", "--until", "tomorrow", "--reason", "x"}, code: 2, want: "RFC 3339"},
		{name: "a window covers the whole assignment", args: []string{"assignments", "pause", "web-motd", "--from", "2027-01-15T01:00:00Z", "--until", "2027-01-15T06:00:00Z", "--host", "web-01", "--reason", "x"}, code: 2, want: "whole assignment"},
		{name: "resuming ends a pause", args: []string{"assignments", "resume", "web-motd", "p1"}, want: "Ended the pause",
			writes: []string{"Bearer pat DELETE config-assignments/a1/pauses/p1"}},
		{name: "delete", args: []string{"assignments", "delete", "web-motd", "--yes"}, want: "Deleted",
			writes: []string{"Bearer pat DELETE config-assignments/a1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := configsServer(t)
			got := runAuth(t, authRun{config: twoCredentials(t, server)}, c.args...)
			if got.code != c.code || !strings.Contains(got.stdout+got.stderr, c.want) {
				t.Fatalf("result = %+v, want code %d with %q", got.result, c.code, c.want)
			}
			assertWrites(t, server, c.writes)
		})
	}
}

// A command flag with the name of a global flag would take its value.
func TestConfigurationCommandsShadowNoGlobalFlag(t *testing.T) {
	isolate(t)
	root := cli.NewRootCommand(cli.Options{Groups: commands.DefaultGroups()})
	for _, group := range []string{"configs", "assignments"} {
		command, _, err := root.Find([]string{group})
		if err != nil {
			t.Fatal(err)
		}
		for _, child := range command.Commands() {
			child.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
				if root.PersistentFlags().Lookup(flag.Name) != nil {
					t.Errorf("%s %s --%s shadows a global flag", group, child.Name(), flag.Name)
				}
			})
		}
	}
}

func TestSecretCreatePurpose(t *testing.T) {
	server := newAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"s1","name":"key","currentVersion":1}`))
	})
	run := func(args ...string) result {
		return execute(t, nil, "value\n", append([]string{"--config", writeConfig(t, server.URL, "tok"),
			"secret", "create", "key", "--value-stdin"}, args...)...)
	}
	if got := run("--purpose", "agent-signing-key"); got.code != 2 || len(server.requests) != 0 {
		t.Fatalf("result = %+v, requests %d", got, len(server.requests))
	}
	for _, args := range [][]string{nil, {"--purpose", "configuration-item"}} {
		if got := run(args...); got.code != 0 {
			t.Fatalf("%v = %+v", args, got)
		}
	}
	for i, want := range []string{`"purpose":"ssh-credential"`, `"purpose":"configuration-item"`} {
		if body := string(server.requests[i].Body); !strings.Contains(body, want) {
			t.Errorf("request %d = %s, want %s", i, body, want)
		}
	}
}
