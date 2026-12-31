package commands_test

import (
	"net"
	"os"
	"strings"
	"testing"

	"crypto/x509"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const environmentToken = "mch_pat_env-SECRET-0002"

func signIn(target string, extra ...string) []string {
	return append([]string{"login", target, "--email", testEmail, "--password-stdin", "--no-stay-signed-in"}, extra...)
}

// The authority belongs to the address: another path, or --server with the
// address, does not go past it.
func TestAPinCountsForTheAddress(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, proxy, own.PEM())
	path := signedInWithFingerprint(t, own, server)
	spelled := strings.Replace(server.URL, "127.0.0.1", "[::ffff:127.0.0.1]", 1)
	for name, args := range map[string][]string{
		"login, another path":       signIn(server.URL+"/x", "--name", "two"),
		"login, another spelling":   signIn(spelled+"/x", "--name", "two"),
		"--server ADDRESS":          {"whoami", "--server", server.URL},
		"--server, another path":    {"whoami", "--server", server.URL + "/x"},
		"--server, another writing": {"whoami", "--server", spelled},
	} {
		t.Run(name, func(t *testing.T) {
			got := runAuth(t, authRun{config: path, stdin: testPassword + "\n", env: map[string]string{"MACHINARCHY_TOKEN": environmentToken}}, args...)
			nothingSecretSent(t, server)
			if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, "not the one you trusted for this server") ||
				!strings.Contains(got.stderr, "machinarchy login lab --ca-fingerprint") {
				t.Fatalf("result = %+v", got)
			}
		})
	}
}

// With the right server the pin of the address makes both work.
func TestThePinnedServerWorksByItsAddress(t *testing.T) {
	knownAuthority(t)
	own := newOwnAuthority(t)
	server := newOwnServer(t, own, own.PEM())
	server.addToken(environmentToken, "ci", "operator")
	path := signedInWithFingerprint(t, own, server)
	got := runAuth(t, authRun{config: path, env: map[string]string{"MACHINARCHY_TOKEN": environmentToken}}, "whoami", "--server", server.URL)
	if got.code != 0 {
		t.Fatalf("--server ADDRESS = %+v", got)
	}
	// The saved token is still not sent to an address.
	server.reset()
	if got := runAuth(t, authRun{config: path}, "whoami", "--server", server.URL); got.code != clierr.ExitAuth {
		t.Fatalf("without a token = %+v", got)
	}
	nothingSecretSent(t, server)
}

// A server saved under another path of a pinned address has the authority in a
// file of its own.
func TestAnotherPathSavesThePin(t *testing.T) {
	knownAuthority(t)
	own := newOwnAuthority(t)
	server := newOwnServer(t, own, own.PEM())
	path := signedInWithFingerprint(t, own, server)
	server.addToken(environmentToken, "ci", "operator")
	// The fake server knows no other path, so the saved one gets the path.
	data, err := os.ReadFile(path) // #nosec G304 -- test path
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), server.URL, server.URL+"/x")), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := runAuth(t, authRun{config: path, stdin: environmentToken + "\n"}, "login", server.URL, "--name", "two", "--with-token"); got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	got := runAuth(t, authRun{config: path}, "config", "show")
	if strings.Count(got.stdout, "(only this one is trusted)") != 2 || !strings.Contains(got.stdout, "two.pem") ||
		strings.Count(got.stdout, own.fingerprint()) != 2 {
		t.Fatalf("config show:\n%s", got.stdout)
	}
}

// Whoever is in between can answer that there is no authority, so the flag is
// called needless only where a public certificate is what one expects.
func TestAFingerprintIsNotCalledNeedlessWhenNothingIsOffered(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, proxy, nil)
	for name, c := range map[string]struct{ config, target string }{
		"a new server with an IP address":   {configPath(t), server.URL},
		"saved by an older CLI":             {trusted(t, server.URL, own), "lab"},
		"another path of one with a pin":    {signedInWithFingerprint(t, own, server), server.URL + "/x"},
		"another path of one without a pin": {trusted(t, server.URL, own), server.URL + "/x"},
	} {
		t.Run(name, func(t *testing.T) {
			got := runAuth(t, authRun{config: c.config, stdin: testPassword + "\n"}, signIn(c.target, "--ca-fingerprint", own.fingerprint())...)
			if got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, "not needed") || !strings.Contains(got.stderr, "opens the encryption") ||
				strings.Contains(got.stderr, "machinarchy login") {
				t.Fatalf("result = %+v", got)
			}
			nothingSecretSent(t, server)
		})
	}
}

// No message leads from a pinned server to --ca-file, which ends the pin: an
// old certificate of the right server can be shown by anybody.
func TestNoMessageLeadsAwayFromAPin(t *testing.T) {
	knownAuthority(t)
	own := newOwnAuthority(t)
	expired := startOwnAuthServer(t, own, nil, &x509.Certificate{IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-30 * time.Minute), NotAfter: time.Now().Add(-time.Minute)})
	good := newOwnServer(t, own, own.PEM())
	for name, c := range map[string]struct {
		server *authServer
		damage func(t *testing.T, path string)
		says   string
	}{
		"expired": {expired, func(*testing.T, string) {}, "Ask the person who runs the server"},
		"file is gone": {good, func(t *testing.T, path string) {
			if err := os.Remove(savedAuthorityFile(path)); err != nil {
				t.Fatal(err)
			}
		}, "--ca-fingerprint"},
		"file is damaged": {good, func(t *testing.T, path string) {
			if err := os.WriteFile(savedAuthorityFile(path), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "--ca-fingerprint"},
		"no path is saved": {good, func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("version: 2\nactive: lab\nservers:\n  lab:\n    url: "+good.URL+"\n    ca-only: true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "--ca-fingerprint"},
	} {
		t.Run(name, func(t *testing.T) {
			path := signedInWithFingerprint(t, own, c.server)
			c.damage(t, path)
			c.server.reset()
			got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn("lab")...)
			if got.code == 0 || strings.Contains(got.stderr, "--ca-file") || !strings.Contains(got.stderr, c.says) {
				t.Fatalf("result = %+v", got)
			}
			nothingSecretSent(t, c.server)
		})
	}
}

// --ca-file ends a pin, says so before anything is sent, and the old token goes.
func TestACAFileSaysThatThePinEnds(t *testing.T) {
	knownAuthority(t)
	own := newOwnAuthority(t)
	server := newOwnServer(t, own, own.PEM())
	path := signedInWithFingerprint(t, own, server)
	file := path + ".authority"
	if err := os.WriteFile(file, own.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	const warning = "no longer the only one that counts"
	if got := runAuth(t, authRun{config: path, stdin: "wrong\n"}, signIn("lab", "--ca-file", file)...); got.code != clierr.ExitAuth ||
		!strings.Contains(got.stderr, warning) || strings.Index(got.stderr, warning) > strings.Index(got.stderr, "Checking") {
		t.Fatalf("wrong password = %+v", got)
	}
	if savedCredentials(t, path, "lab").Token == nil {
		t.Fatal("a sign-in that failed removed the token")
	}
	if got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn("lab", "--ca-file", file)...); got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	if savedCredentials(t, path, "lab").Token != nil {
		t.Error("the old token is still saved")
	}
	// The pin is gone, so there is nothing left to say.
	if got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn("lab", "--ca-file", file)...); got.code != 0 || strings.Contains(got.stderr, warning) {
		t.Fatalf("again = %+v", got)
	}
}
