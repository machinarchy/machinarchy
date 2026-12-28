package commands_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func TestLoginAsksForACodeOnATerminal(t *testing.T) {
	server := newAuthServer(t, false)
	server.code = "123456"
	path := configPath(t)
	got := runAuth(t, authRun{terminal: true, config: path, secrets: []string{testPassword}, stdin: "000000\n123456\n"},
		"login", server.URL, "--name", "lab", "--email", testEmail, "--no-stay-signed-in")
	if got.code != 0 || strings.Count(got.stderr, "Code from your authenticator app, or a recovery code: ") != 2 ||
		!strings.Contains(got.stderr, "wrong or was already used") {
		t.Fatalf("login = %+v", got)
	}
	sent := server.saw("POST", "/api/auth/login")
	if len(sent) != 3 {
		t.Fatalf("%d sign-ins, want 3", len(sent))
	}
	for i, want := range []string{"", "000000", "123456"} {
		var body map[string]string
		if err := json.Unmarshal(sent[i].Body, &body); err != nil || body["code"] != want || body["password"] != testPassword {
			t.Fatalf("sign-in %d = %v, %v", i+1, body, err)
		}
	}
	if savedCredentials(t, path, "lab").Session == nil {
		t.Fatal("the session was not saved")
	}
}

func TestLoginWithoutARightCodeSavesNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		code, stdin string
		terminal    bool
		exit, sent  int
		want        string
	}{
		"no terminal":   {code: "123456", stdin: testPassword + "\n", exit: clierr.ExitAuth, sent: 1, want: "nobody can be asked for it here"},
		"always wrong":  {code: "123456", stdin: "1\n2\n3\n", terminal: true, exit: clierr.ExitAuth, sent: 4, want: "the code is wrong or was already used"},
		"codes stopped": {code: "stopped", stdin: "123456\n", terminal: true, exit: clierr.ExitUnavailable, sent: 2, want: "codes work again in 2 hours"},
	} {
		t.Run(name, func(t *testing.T) {
			server := newAuthServer(t, false)
			server.code = tt.code
			path := configPath(t)
			args := []string{"login", server.URL, "--name", "lab", "--email", testEmail, "--no-stay-signed-in"}
			if !tt.terminal {
				args = append(args, "--password-stdin")
			}
			got := runAuth(t, authRun{terminal: tt.terminal, config: path, secrets: []string{testPassword}, stdin: tt.stdin}, args...)
			if got.code != tt.exit || !strings.Contains(got.stderr, tt.want) {
				t.Fatalf("login = %+v", got)
			}
			if n := len(server.saw("POST", "/api/auth/login")); n != tt.sent {
				t.Fatalf("%d sign-ins, want %d", n, tt.sent)
			}
			if strings.Contains(allText(t, path, got), "sess-") {
				t.Fatal("a session was saved")
			}
		})
	}
}

// A session that can only set up a second factor says so, and does not try to
// save a device token.
func TestLoginToAServerThatRequiresASecondFactor(t *testing.T) {
	server := newAuthServer(t, false)
	server.role, server.setupRequired = "owner", true
	got := runAuth(t, authRun{terminal: true, config: configPath(t), secrets: []string{testPassword}},
		"login", server.URL, "--name", "lab", "--email", testEmail, "--stay-signed-in")
	if got.code != 0 || !strings.Contains(got.stderr, "requires a second factor of its owners") || !strings.Contains(got.stderr, server.URL) {
		t.Fatalf("login = %+v", got)
	}
	if len(server.saw("POST", "/api/v1/tokens")) != 0 {
		t.Fatal("a device token was asked for")
	}
}
