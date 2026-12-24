package commands_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

const newPassword = "another long passphrase 42"

// passwordFixture is a server with one session, one saved device token and the
// matching saved credentials.
func passwordFixture(t *testing.T) (*authServer, string) {
	t.Helper()
	server := newAuthServer(t, false)
	server.addSession("sess-a")
	server.addToken("mch_pat_dev-0001", "device-mac", "operator")
	expires := time.Now().Add(time.Hour)
	path := seed(t, server.URL,
		cred.Credential{Kind: cred.KindSession, Secret: "sess-a", ExpiresAt: &expires},
		cred.Credential{Kind: cred.KindDeviceToken, Secret: "mch_pat_dev-0001", Name: "device-mac", ExpiresAt: &expires})

	return server, path
}

func sentPasswordChange(t *testing.T, server *authServer) map[string]any {
	t.Helper()
	sent := server.saw("POST", "/api/v1/me/password")
	if len(sent) != 1 || sent[0].Auth != "Bearer sess-a" {
		t.Fatalf("the change must be sent once, with the login session: %+v", server.log())
	}
	var body map[string]any
	if err := json.Unmarshal(sent[0].Body, &body); err != nil {
		t.Fatal(err)
	}

	return body
}

func assertNoPasswords(t *testing.T, got authResult) {
	t.Helper()
	for _, secret := range []string{testPassword, newPassword} {
		if strings.Contains(got.stdout+got.stderr, secret) {
			t.Fatalf("a password was printed: %+v", got)
		}
	}
}

// 128.10
func TestPasswordChange(t *testing.T) {
	server, path := passwordFixture(t)

	got := runAuth(t, authRun{config: path, terminal: true, stdin: "\n", secrets: []string{testPassword, newPassword, newPassword}}, "password")
	if got.code != 0 {
		t.Fatalf("result = %+v", got)
	}
	body := sentPasswordChange(t, server)
	if body["currentPassword"] != testPassword || body["newPassword"] != newPassword || body["revokeTokens"] == true {
		t.Fatal("the request does not carry the answers, or ends the tokens without being asked to")
	}
	if len(got.secretsAsked) != 3 {
		t.Fatalf("hidden prompts = %q", got.secretsAsked)
	}
	for _, want := range []string{"Password changed", "Every login session", "API tokens that still work: 1", "machinarchy login lab",
		"Schedules made with a login session keep running", "machinarchy schedules disable NAME"} {
		if !strings.Contains(got.stdout, want) {
			t.Fatalf("output lacks %q: %+v", want, got)
		}
	}
	assertNoPasswords(t, got)
	entry := savedCredentials(t, path, "lab")
	if entry.Session != nil || entry.Token == nil {
		t.Fatal("the ended session must be forgotten and the working device token kept")
	}
}

func TestPasswordChangeEndingTheTokens(t *testing.T) {
	cases := map[string]struct {
		run  authRun
		args []string
	}{
		"answered on a terminal": {authRun{terminal: true, stdin: "y\n", secrets: []string{testPassword, newPassword, newPassword}}, []string{"password"}},
		"from a script":          {authRun{stdin: testPassword + "\n" + newPassword + "\n"}, []string{"password", "--password-stdin", "--revoke-tokens"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server, path := passwordFixture(t)
			tc.run.config = path
			got := runAuth(t, tc.run, tc.args...)
			if got.code != 0 || !strings.Contains(got.stdout, "API tokens ended: 1") {
				t.Fatalf("result = %+v", got)
			}
			if sentPasswordChange(t, server)["revokeTokens"] != true {
				t.Fatal("revokeTokens was not sent")
			}
			assertNoPasswords(t, got)
			if !savedCredentials(t, path, "lab").Empty() {
				t.Fatal("neither the session nor the ended device token may stay saved")
			}
		})
	}
}

func TestPasswordChangeAsJSON(t *testing.T) {
	_, path := passwordFixture(t)

	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n" + newPassword}, "password", "--password-stdin", "-o", "json")
	var doc map[string]any
	if got.code != 0 || json.Unmarshal([]byte(got.stdout), &doc) != nil || doc["revokedTokens"] != float64(0) || doc["liveTokens"] != float64(1) {
		t.Fatalf("result = %+v", got)
	}
}

// A server that predates 128.9 ignores revokeTokens and counts nothing.
func TestPasswordChangeOnAnOlderServer(t *testing.T) {
	server, path := passwordFixture(t)
	server.oldPasswordRoute = true

	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n" + newPassword}, "password", "--password-stdin", "--revoke-tokens")
	if got.code != 0 || !strings.Contains(got.stdout+got.stderr, "did not say what happened to your API tokens") ||
		strings.Contains(got.stdout, "API tokens ended") {
		t.Fatalf("result = %+v", got)
	}
	if savedCredentials(t, path, "lab").Token == nil {
		t.Fatal("a token that may still work must not be forgotten")
	}

	server.addSession("sess-a")
	path = seed(t, server.URL, cred.Credential{Kind: cred.KindSession, Secret: "sess-a"})
	got = runAuth(t, authRun{config: path, stdin: testPassword + "\n" + newPassword}, "password", "--password-stdin", "-o", "json")
	if got.code != 0 || !strings.Contains(got.stderr, "did not say what happened to your API tokens") || !json.Valid([]byte(got.stdout)) {
		t.Fatalf("as JSON = %+v", got)
	}
}

func TestPasswordChangeRefusals(t *testing.T) {
	cases := map[string]struct {
		run  authRun
		code int
		want string
		sent int
	}{
		"the two new passwords differ": {authRun{terminal: true, secrets: []string{testPassword, newPassword, "something else 123"}},
			clierr.ExitUsage, "the two new passwords differ", 0},
		"an empty current password": {authRun{terminal: true, secrets: []string{""}}, clierr.ExitUsage, "the password is empty", 0},
		"nothing can be asked":      {authRun{}, clierr.ExitUsage, "--password-stdin", 0},
		"a wrong current password": {authRun{terminal: true, stdin: "n\n", secrets: []string{"not the password", newPassword, newPassword}},
			clierr.ExitAuth, "the current password is not right", 1},
		"a new password the server refuses": {authRun{terminal: true, stdin: "n\n", secrets: []string{testPassword, "short", "short"}},
			clierr.ExitUsage, "between 12 and 72 bytes", 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server, path := passwordFixture(t)
			tc.run.config = path
			got := runAuth(t, tc.run, "password")
			if got.code != tc.code || !strings.Contains(got.stderr, tc.want) {
				t.Fatalf("result = %+v", got)
			}
			if sent := server.saw("POST", "/api/v1/me/password"); len(sent) != tc.sent {
				t.Fatalf("sent = %+v", sent)
			}
			assertNoPasswords(t, got)
			if savedCredentials(t, path, "lab").Session == nil {
				t.Fatal("a refused change must keep the session")
			}
		})
	}
}

func TestPasswordNeedsALoginSession(t *testing.T) {
	server := newAuthServer(t, false)
	server.addToken("mch_pat_ci-0009", "ci", "operator")
	path := seed(t, server.URL, cred.Credential{Kind: cred.KindToken, Secret: "mch_pat_ci-0009"})

	got := runAuth(t, authRun{config: path, terminal: true}, "password")
	if got.code != clierr.ExitAuth || !strings.Contains(got.stderr, "login session") || len(got.secretsAsked) != 0 || len(server.log()) != 0 {
		t.Fatalf("result = %+v, log = %+v", got, server.log())
	}
}

// R1: a password is never a flag or an argument.
func TestPasswordTakesNoPasswordOnTheCommandLine(t *testing.T) {
	server, path := passwordFixture(t)
	for _, args := range [][]string{{"password", newPassword}, {"password", "--password", newPassword}, {"password", "--new-password", newPassword}} {
		got := runAuth(t, authRun{config: path}, args...)
		if got.code != clierr.ExitUsage {
			t.Fatalf("%q = %+v", args[:2], got)
		}
	}
	if len(server.log()) != 0 {
		t.Fatalf("log = %+v", server.log())
	}
}
