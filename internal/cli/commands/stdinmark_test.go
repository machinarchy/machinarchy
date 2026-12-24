package commands_test

import (
	"encoding/json"
	"testing"
)

// Windows PowerShell 5.1 can put a byte order mark before what it pipes; it is
// no part of a password or a token.
func TestPipedSecretsWithoutByteOrderMark(t *testing.T) {
	const mark = "\ufeff"

	t.Run("password", func(t *testing.T) {
		server := newAuthServer(t, false)
		got := runAuth(t, authRun{stdin: mark + testPassword + "\r\n", config: configPath(t)},
			"login", server.URL, "--name", "lab", "--email", testEmail, "--password-stdin", "--no-stay-signed-in")
		if got.code != 0 {
			t.Fatalf("login = %+v", got)
		}
	})
	t.Run("token", func(t *testing.T) {
		server := newAuthServer(t, false)
		server.addToken("mch_pat_ci-SECRET-0001", "ci", "operator")
		got := runAuth(t, authRun{stdin: mark + "mch_pat_ci-SECRET-0001\r\n", config: configPath(t)},
			"login", server.URL, "--name", "lab", "--with-token", "--no-input")
		if got.code != 0 {
			t.Fatalf("login = %+v", got)
		}
	})
	t.Run("invitation", func(t *testing.T) {
		server := newAuthServer(t, false)
		server.addInviteToken("tok-2", "reader")
		got := runAuth(t, authRun{stdin: mark + "tok-2\r\nanother password 123\r\n", config: configPath(t)},
			"login", server.URL, "--name", "lab", "--invite", "--username", "Carol", "--no-stay-signed-in")
		if got.code != 0 {
			t.Fatalf("login = %+v", got)
		}
		var body map[string]string
		if err := json.Unmarshal(server.saw("POST", "/api/auth/invitations/accept")[0].Body, &body); err != nil || body["token"] != "tok-2" {
			t.Fatalf("the invitation was sent wrong: %v", err)
		}
	})
	t.Run("password change", func(t *testing.T) {
		server, path := passwordFixture(t)
		got := runAuth(t, authRun{config: path, stdin: mark + testPassword + "\r\n" + newPassword + "\r\n"}, "password", "--password-stdin")
		if got.code != 0 {
			t.Fatalf("password = %+v", got)
		}
		sentPasswordChange(t, server)
	})
}
