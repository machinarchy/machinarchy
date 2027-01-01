package commands_test

import (
	"crypto/x509"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

var known struct {
	once      sync.Once
	authority ownAuthority
}

// knownAuthority is an authority in this computer's own list, such as that of a
// company proxy. The list can be replaced only once in a process.
func knownAuthority(t *testing.T) ownAuthority {
	t.Helper()
	known.once.Do(func() {
		known.authority = newOwnAuthority(t)
		roots := x509.NewCertPool()
		roots.AddCert(known.authority.certificate)
		t.Setenv("GODEBUG", "x509usefallbackroots=1")
		x509.SetFallbackRoots(roots)
	})
	trustedByTheComputer(t, known.authority)

	return known.authority
}

// signedInWithFingerprint is a config whose server "lab" was saved by a sign-in
// with the fingerprint of authority, and then moved to the address of now.
func signedInWithFingerprint(t *testing.T, authority ownAuthority, now *authServer) string {
	t.Helper()
	before := newOwnServer(t, authority, authority.PEM())
	path := configPath(t)
	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"},
		passwordLogin(before.URL, "--name", "lab", "--ca-fingerprint", authority.fingerprint())...)
	if got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- test path
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), before.URL, now.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cred.NewFile(profile.CredentialsPath(path)).Put("lab", cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"}); err != nil {
		t.Fatal(err)
	}

	return path
}

// ADR-136 §5: a proxy whose authority the computer knows is another signer than
// the one whose fingerprint was given.
func TestAKnownAuthorityDoesNotReplaceASavedFingerprint(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	for name, args := range map[string][]string{
		"hosts": {"hosts"}, "whoami": {"whoami"},
		"login":    {"login", "lab", "--email", testEmail},
		"password": {"password"}, "sessions": {"sessions"},
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, proxy, own.PEM())
			path := signedInWithFingerprint(t, own, server)
			got := runAuth(t, authRun{config: path, terminal: name == "password", stdin: "yes\n", secrets: []string{"a", "b", "b"}}, args...)
			nothingSecretSent(t, server)
			if got.code == 0 || !strings.Contains(got.stdout+got.stderr, "not the one you trusted for this server") {
				t.Fatalf("result = %+v", got)
			}
		})
	}
	t.Run("home", func(t *testing.T) {
		server := newOwnServer(t, proxy, own.PEM())
		got := runHome(t, signedInWithFingerprint(t, own, server), nil)
		nothingSecretSent(t, server)
		if got.code == 0 || !strings.Contains(got.stdout+got.stderr, "not the one you trusted for this server") {
			t.Fatalf("result = %+v", got)
		}
	})
	t.Run("logout", func(t *testing.T) {
		server := newOwnServer(t, proxy, own.PEM())
		runAuth(t, authRun{config: signedInWithFingerprint(t, own, server)}, "logout")
		nothingSecretSent(t, server)
	})
}

// --ca-file adds to what the computer knows, as before, and ends the pin.
func TestACAFileIsNoPin(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, proxy, nil)
	path := signedInWithFingerprint(t, own, server)
	ca := path + ".ca"
	if err := os.WriteFile(ca, own.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"login", "lab", "--email", testEmail, "--password-stdin", "--no-stay-signed-in", "--ca-file", ca},
		{"login", "lab", "--email", testEmail, "--password-stdin", "--no-stay-signed-in"},
	} {
		if got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, args...); got.code != 0 {
			t.Fatalf("%v = %+v", args, got)
		}
	}
}

// A server that got a certificate the computer trusts by itself: only
// --forget-ca lets go of the saved authority, and the old token goes with it.
func TestForgetCA(t *testing.T) {
	public, own := knownAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, public, nil)
	path := signedInWithFingerprint(t, own, server)
	login := func(stdin string, extra ...string) authResult {
		return runAuth(t, authRun{config: path, stdin: stdin + "\n"},
			append([]string{"login", "lab", "--email", testEmail, "--password-stdin", "--no-stay-signed-in"}, extra...)...)
	}

	// A wrong password leaves the pin.
	if got := login("wrong", "--forget-ca"); got.code != clierr.ExitAuth {
		t.Fatalf("wrong password = %+v", got)
	}
	if got := login(testPassword); got.code != clierr.ExitUnavailable {
		t.Fatalf("the pin is gone: %+v", got)
	}
	if got := login(testPassword, "--forget-ca"); got.code != 0 {
		t.Fatalf("--forget-ca = %+v", got)
	}
	if entry := savedCredentials(t, path, "lab"); entry.Token != nil || entry.Session == nil {
		t.Errorf("saved = %+v", entry)
	}
	if got := runAuth(t, authRun{config: path}, "whoami"); got.code != 0 {
		t.Errorf("whoami = %+v", got)
	}
	if got := runAuth(t, authRun{config: path}, "config", "show"); strings.Contains(got.stdout, "CA f") {
		t.Errorf("an authority is still saved:\n%s", got.stdout)
	}
}

func TestForgetCARefuses(t *testing.T) {
	own := newOwnAuthority(t)
	server := newOwnServer(t, own, own.PEM())
	for name, args := range map[string][]string{
		"a server that is not saved": {"--forget-ca"},
		"with a fingerprint":         {"--forget-ca", "--ca-fingerprint", own.fingerprint()},
		"with a file":                {"--forget-ca", "--ca-file", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			got := runAuth(t, authRun{stdin: testPassword + "\n"}, passwordLogin(server.URL, args...)...)
			if got.code != clierr.ExitUsage {
				t.Fatalf("result = %+v", got)
			}
			nothingSecretSent(t, server)
		})
	}
}

// The flag for a saved server whose signer the computer knows must not advise
// to go on without it: a proxy that opens the encryption looks the same.
func TestAFingerprintIsNotCalledNeedlessForASavedOne(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	for name, offer := range map[string][]byte{"nothing offered": nil, "the real one passed on": own.PEM()} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, proxy, offer)
			path := signedInWithFingerprint(t, own, server)
			got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, "login", "lab", "--email", testEmail, "--password-stdin",
				"--ca-fingerprint", own.fingerprint())
			if got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, "not needed") || !strings.Contains(got.stderr, "opens the encryption") {
				t.Fatalf("result = %+v", got)
			}
			nothingSecretSent(t, server)
		})
	}
}
