package commands_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

const (
	phoneSession = "aaaa1111bbbb2222cccc3333dddd4444"
	ciSession    = "aaaa2222bbbb2222cccc3333dddd4444"
)

// sessionsFixture is passwordFixture with two more sign-ins of the account.
func sessionsFixture(t *testing.T) (*authServer, string) {
	t.Helper()
	server, path := passwordFixture(t)
	server.otherSessions = map[string]string{
		phoneSession: `{"id":"` + phoneSession + `","current":false,"createdAt":"2026-12-24T09:00:00Z","expiresAt":"2027-12-25T09:00:00Z",` +
			`"clientIp":"203.0.113.7","userAgent":"Mozilla/5.0 (iPhone) \u001b[31mevil","client":"Safari on iPhone"}`,
		// An older server sends no words for the client.
		ciSession: `{"id":"` + ciSession + `","current":false,"createdAt":"2026-12-24T09:00:00Z","expiresAt":"2027-12-25T09:00:00Z",` +
			`"clientIp":"203.0.113.8","userAgent":"machinarchy-cli/0.60.0 \u001b[31m(linux/amd64)"}`,
	}

	return server, path
}

// 135.2
func TestSessionsList(t *testing.T) {
	server, path := sessionsFixture(t)

	got := runAuth(t, authRun{config: path}, "sessions")
	if got.code != 0 {
		t.Fatalf("result = %+v", got)
	}
	since := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04")
	for _, want := range []string{"SIGNED IN WITH", "ADDRESS", "SINCE", "Safari on iPhone", "203.0.113.7", since, "machinarchy-cli/0.60.0", "this one"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "\x1b[31m") || strings.Contains(got.stdout, "sess-a") {
		t.Fatalf("the output repeats what a client sent, or the credential: %q", got.stdout)
	}
	// The device token is saved too, but only the session may ask.
	if sent := server.saw("GET", "/api/v1/sessions"); len(sent) != 1 || sent[0].Auth != "Bearer sess-a" {
		t.Fatalf("requests = %+v", server.log())
	}

	got = runAuth(t, authRun{config: path}, "sessions", "-o", "json")
	var docs []map[string]any
	if got.code != 0 || json.Unmarshal([]byte(got.stdout), &docs) != nil || len(docs) != 3 {
		t.Fatalf("as JSON = %+v", got)
	}
}

func TestSessionsEndAnother(t *testing.T) {
	server, path := sessionsFixture(t)

	// Both others begin with aaaa: nothing is ended by a guess.
	if got := runAuth(t, authRun{config: path}, "sessions", "end", "aaaa"); got.code != 2 || !strings.Contains(got.stderr, "2 of your sign-ins") {
		t.Fatalf("an ID that fits two = %+v", got)
	}
	if got := runAuth(t, authRun{config: path}, "sessions", "end", "ffff"); got.code != 6 {
		t.Fatalf("an ID that fits none = %+v", got)
	}
	if got := runAuth(t, authRun{config: path}, "sessions", "end", ""); got.code != 2 {
		t.Fatalf("an empty ID = %+v", got)
	}
	if len(server.otherSessions) != 2 {
		t.Fatal("a refused command ended a session")
	}

	got := runAuth(t, authRun{config: path}, "sessions", "end", phoneSession[:8])
	if got.code != 0 || !strings.Contains(got.stdout, "Safari on iPhone") {
		t.Fatalf("result = %+v", got)
	}
	if len(server.saw("DELETE", "/api/v1/sessions/"+phoneSession)) != 1 || len(server.saw("DELETE", "/api/v1/sessions")) != 0 {
		t.Fatalf("requests = %+v", server.log())
	}
	if entry := savedCredentials(t, path, "lab"); entry.Session == nil || entry.Token == nil {
		t.Fatal("ending another sign-in must leave this computer signed in")
	}
}

// Ending the sign-in the CLI uses is signing out: the device token goes too.
func TestSessionsEndThisOneSignsOut(t *testing.T) {
	server := newAuthServer(t, false)
	server.addSession("sess-a")
	device := server.addToken("mch_pat_dev-0001", "device-mac", "operator")
	path := seed(t, server.URL,
		cred.Credential{Kind: cred.KindSession, Secret: "sess-a"},
		cred.Credential{Kind: cred.KindDeviceToken, Secret: device.Secret, Name: device.Name, TokenID: device.ID})

	got := runAuth(t, authRun{config: path}, "sessions", "end", "s1")
	if got.code != 0 || !strings.Contains(got.stdout, "Signed out of lab") {
		t.Fatalf("result = %+v", got)
	}
	if !savedCredentials(t, path, "lab").Empty() {
		t.Fatal("this computer is still signed in")
	}
	if kind, _ := server.identify("sess-a"); kind != "" {
		t.Fatal("the session still works on the server")
	}
	if kind, _ := server.identify("mch_pat_dev-0001"); kind != "" {
		t.Fatal("the device token still works on the server")
	}
}

func TestSessionsNeedALoginSession(t *testing.T) {
	server := newAuthServer(t, false)
	server.addToken("mch_pat_ci-0001", "ci", "operator")
	path := seed(t, server.URL, cred.Credential{Kind: cred.KindToken, Secret: "mch_pat_ci-0001", Name: "ci"})
	for _, args := range [][]string{{"sessions"}, {"sessions", "end", "s1"}} {
		got := runAuth(t, authRun{config: path}, args...)
		if got.code != 3 || !strings.Contains(got.stderr, "needs a login session") || !strings.Contains(got.stderr, "machinarchy login lab") {
			t.Errorf("%v = %+v", args, got)
		}
	}
	if len(server.log()) != 0 {
		t.Fatalf("a refused command asked the server: %+v", server.log())
	}
}
