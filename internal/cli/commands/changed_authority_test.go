package commands_test

import (
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

const oldToken = "mch_pat_old-SECRET-0001"

// trusted is a config whose server "lab" at url was signed by authority when it
// was saved, with a device token.
func trusted(t *testing.T, url string, authority ownAuthority) string {
	t.Helper()
	path := seed(t, url, cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"})
	if err := os.Mkdir(filepath.Join(filepath.Dir(path), "ca"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(savedAuthorityFile(path), authority.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("version: 2\nactive: lab\nservers:\n  lab:\n    url: %s\n    ca-file: %s\n", url, filepath.Join("ca", "lab.pem"))
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func savedAuthorityFile(config string) string {
	return filepath.Join(filepath.Dir(config), "ca", "lab.pem")
}

// wantAlarm is what every command says about a server that shows another
// authority.
func wantAlarm(t *testing.T, got authResult, server *authServer, now ownAuthority) {
	t.Helper()
	if got.code != clierr.ExitUnavailable {
		t.Fatalf("result = %+v", got)
	}
	for _, want := range []string{
		"not the one you trusted for this server",
		"set up anew, or somebody is in between",
		"openssl x509 -noout -fingerprint -sha256",
		"machinarchy login lab --ca-fingerprint FINGERPRINT",
	} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
		}
	}
	// A fingerprint beside the command would be pasted without a look at the
	// server.
	if strings.Contains(got.stdout+got.stderr, now.fingerprint()) {
		t.Error("the new fingerprint is shown")
	}
	if len(got.secretsAsked) != 0 || strings.Contains(got.stderr, askedForTheFingerprint) {
		t.Errorf("something was asked: %+v", got)
	}
	nothingSecretSent(t, server)
}

func TestAChangedAuthorityStopsEveryCommand(t *testing.T) {
	old, now := newOwnAuthority(t), newOwnAuthority(t)
	for name, args := range map[string][]string{
		"hosts":                            {"hosts"},
		"whoami":                           {"whoami"},
		"login":                            {"login"},
		"login by name":                    {"login", "lab", "--email", testEmail},
		"login, terminal":                  {"login", "lab", "--email", testEmail},
		"a token given in the environment": {"hosts"},
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, now, now.PEM())
			path := trusted(t, server.URL, old)
			run := authRun{config: path, terminal: strings.Contains(name, "terminal"), stdin: "yes\n"}
			if strings.Contains(name, "environment") {
				run.env = map[string]string{"MACHINARCHY_TOKEN": "mch_pat_env-SECRET-0002"}
			}
			got := runAuth(t, run, args...)
			wantAlarm(t, got, server, now)
			if !strings.Contains(got.stderr, old.fingerprint()) {
				t.Errorf("the trusted fingerprint is not named:\n%s", got.stderr)
			}
		})
	}
}

// A server saved with a certificate the computer trusted has no file and no
// fingerprint, and gets the same alarm.
func TestAServerThatHadAPublicCertificateGetsTheSameAlarm(t *testing.T) {
	now := newOwnAuthority(t)
	for _, args := range [][]string{{"hosts"}, {"login", "lab", "--email", testEmail}} {
		server := newOwnServer(t, now, now.PEM())
		path := seed(t, server.URL, cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"})
		wantAlarm(t, runAuth(t, authRun{terminal: true, config: path, stdin: "yes\n"}, args...), server, now)
	}
}

// Another fault of the certificate is not this alarm.
func TestAnotherCertificateFaultIsNotAChangedAuthority(t *testing.T) {
	old := newOwnAuthority(t)
	server := startOwnAuthServer(t, old, nil, &x509.Certificate{DNSNames: []string{"other.lan"}})
	got := runAuth(t, authRun{config: trusted(t, server.URL, old)}, "hosts")
	if got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, "you trusted for this server") {
		t.Fatalf("result = %+v", got)
	}
}

func TestLoginWithTheNewFingerprintReplacesTheAuthority(t *testing.T) {
	old, now := newOwnAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, now, now.PEM())
	path := trusted(t, server.URL, old)

	// A wrong password leaves everything as it was.
	got := runAuth(t, authRun{config: path, stdin: "wrong\n"}, "login", "lab", "--email", testEmail, "--password-stdin",
		"--ca-fingerprint", now.fingerprint())
	if got.code != clierr.ExitAuth {
		t.Fatalf("wrong password = %+v", got)
	}
	if data, err := os.ReadFile(savedAuthorityFile(path)); err != nil || string(data) != string(old.PEM()) { // #nosec G304 -- test path
		t.Fatalf("the saved authority changed: %v", err)
	}
	if token := savedCredentials(t, path, "lab").Token; token == nil || token.Secret != oldToken {
		t.Fatalf("the saved token changed: %+v", token)
	}
	for _, request := range server.log() {
		if strings.Contains(request.Auth, oldToken) {
			t.Fatal("the old token was sent to the new authority")
		}
	}

	got = runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, "login", "lab", "--email", testEmail, "--password-stdin",
		"--no-stay-signed-in", "--ca-fingerprint", now.fingerprint())
	if got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	wantSavedAuthority(t, path, now)
	// The token of the server as it was would be preferred to the new session
	// and sent to the new one.
	entry := savedCredentials(t, path, "lab")
	if entry.Token != nil || entry.Session == nil {
		t.Fatalf("saved = %+v", entry)
	}
	if got := runAuth(t, authRun{config: path}, "whoami"); got.code != 0 {
		t.Fatalf("whoami = %+v", got)
	}
}

// Signing in again with the same authority keeps what is saved.
func TestLoginWithTheSameAuthorityKeepsTheToken(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	path := trusted(t, server.URL, authority)

	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, "login", "lab", "--email", testEmail, "--password-stdin",
		"--no-stay-signed-in", "--ca-fingerprint", authority.fingerprint())
	if got.code != 0 || savedCredentials(t, path, "lab").Token == nil {
		t.Fatalf("login = %+v", got)
	}
}

func TestConfigShowNamesTheFingerprintOfASavedAuthority(t *testing.T) {
	authority := newOwnAuthority(t)
	path := trusted(t, "https://192.0.2.10", authority)

	got := runAuth(t, authRun{config: path}, "config", "show")
	if got.code != 0 || !strings.Contains(got.stdout, "CA fingerprint (SHA-256): "+authority.fingerprint()) {
		t.Fatalf("config show = %+v", got)
	}
	got = runAuth(t, authRun{config: path}, "config", "show", "-o", "json")
	if got.code != 0 || !strings.Contains(got.stdout, `"caFingerprint": "`+authority.fingerprint()+`"`) {
		t.Fatalf("config show -o json = %+v", got)
	}
	// A file that is gone is said, not invented.
	if err := os.Remove(savedAuthorityFile(path)); err != nil {
		t.Fatal(err)
	}
	got = runAuth(t, authRun{config: path}, "config", "show")
	if got.code != 0 || strings.Contains(got.stdout, "CA fingerprint") {
		t.Fatalf("config show without the file = %+v", got)
	}
}

// logout, password and version --remote talk to the server too.
func TestTheOtherCommandsRaiseTheAlarmToo(t *testing.T) {
	old, now := newOwnAuthority(t), newOwnAuthority(t)
	for name, c := range map[string]struct {
		args  []string
		stdin string
	}{
		"logout":           {[]string{"logout"}, ""},
		"password":         {[]string{"password", "--password-stdin"}, testPassword + "\nanother long phrase here\n"},
		"version --remote": {[]string{"version", "--remote"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, now, now.PEM())
			path := trusted(t, server.URL, old)
			if err := cred.NewFile(profile.CredentialsPath(path)).Put("lab",
				cred.Credential{Kind: cred.KindSession, Secret: "sess-old-SECRET", User: "maxim"}); err != nil {
				t.Fatal(err)
			}
			got := runAuth(t, authRun{config: path, stdin: c.stdin}, c.args...)
			if !strings.Contains(got.stdout+got.stderr, "not the one you trusted for this server") {
				t.Fatalf("result = %+v", got)
			}
			if strings.Contains(got.stdout+got.stderr, now.fingerprint()) {
				t.Error("the new fingerprint is shown")
			}
			nothingSecretSent(t, server)
		})
	}
}

// The old token must not reach the new authority, however it was named.
func TestEveryWayOfReplacingTheAuthorityDropsTheOldToken(t *testing.T) {
	old, now := newOwnAuthority(t), newOwnAuthority(t)
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, now.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	// A server saved with a public certificate has no file.
	public := func(t *testing.T, url string) string {
		return seed(t, url, cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"})
	}
	for name, c := range map[string]struct {
		config func(t *testing.T, url string) string
		flags  []string
	}{
		"a file after another file":        {func(t *testing.T, url string) string { return trusted(t, url, old) }, []string{"--ca-file", file}},
		"a file after a public one":        {public, []string{"--ca-file", file}},
		"a fingerprint after a public one": {public, []string{"--ca-fingerprint", now.fingerprint()}},
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, now, now.PEM())
			path := c.config(t, server.URL)
			got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"},
				append([]string{"login", "lab", "--email", testEmail, "--password-stdin", "--no-stay-signed-in"}, c.flags...)...)
			if got.code != 0 {
				t.Fatalf("login = %+v", got)
			}
			if entry := savedCredentials(t, path, "lab"); entry.Token != nil || entry.Session == nil {
				t.Fatalf("saved = %+v", entry)
			}
			for _, request := range server.log() {
				if strings.Contains(request.Auth, oldToken) {
					t.Fatal("the old token was sent to the new authority")
				}
			}
		})
	}
}

// A CA file with several certificates names no fingerprint, and one of them
// named by its fingerprint is not a new authority.
func TestAnAuthorityOfTheSavedFileIsNotANewOne(t *testing.T) {
	authority, another := newOwnAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	path := trusted(t, server.URL, authority)
	if err := os.WriteFile(savedAuthorityFile(path), append(another.PEM(), authority.PEM()...), 0o600); err != nil {
		t.Fatal(err)
	}
	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, "login", "lab", "--email", testEmail, "--password-stdin",
		"--no-stay-signed-in", "--ca-fingerprint", authority.fingerprint())
	if got.code != 0 || savedCredentials(t, path, "lab").Token == nil {
		t.Fatalf("login = %+v", got)
	}
}
