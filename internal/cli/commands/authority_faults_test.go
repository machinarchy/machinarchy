package commands_test

import (
	"crypto/x509"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

func faultyCertificates() map[string]*x509.Certificate {
	return map[string]*x509.Certificate{
		"expired": {
			IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
			NotBefore:   time.Now().Add(-30 * time.Minute), NotAfter: time.Now().Add(-time.Minute),
		},
		"for another name": {DNSNames: []string{"other.lan"}},
	}
}

// Whoever is in between chooses the certificate, so a second fault must not
// hide that its signer is another one (ADR-136 §5).
func TestASecondFaultDoesNotHideAChangedAuthority(t *testing.T) {
	old, now := newOwnAuthority(t), newOwnAuthority(t)
	for name := range faultyCertificates() {
		for command, args := range map[string][]string{"hosts": {"hosts"}, "login": {"login", "lab", "--email", testEmail}} {
			t.Run(name+", "+command, func(t *testing.T) {
				server := startOwnAuthServer(t, now, now.PEM(), faultyCertificates()[name])
				got := runAuth(t, authRun{terminal: true, config: trusted(t, server.URL, old), stdin: "yes\n"}, args...)
				wantAlarm(t, got, server, now)
				if !strings.Contains(got.stderr, "the certificate ") {
					t.Errorf("the other fault is not named:\n%s", got.stderr)
				}
			})
		}
		t.Run(name+", saved with a public certificate", func(t *testing.T) {
			knownAuthority(t) // the computer's list, without a call to the system
			server := startOwnAuthServer(t, now, nil, faultyCertificates()[name])
			path := seed(t, server.URL, cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"})
			wantAlarm(t, runAuth(t, authRun{config: path}, "hosts"), server, now)
		})
	}
}

// The trusted signer with a bad certificate is a fault of the server, not an
// alarm.
func TestAFaultOfTheTrustedAuthorityIsNoAlarm(t *testing.T) {
	public, own := knownAuthority(t), newOwnAuthority(t)
	for name := range faultyCertificates() {
		for signer, authority := range map[string]ownAuthority{"own": own, "public": public} {
			t.Run(name+", "+signer, func(t *testing.T) {
				server := startOwnAuthServer(t, authority, nil, faultyCertificates()[name])
				token := cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"}
				path := seed(t, server.URL, token)
				if signer == "own" {
					path = signedInWithFingerprint(t, own, server)
				}
				got := runAuth(t, authRun{config: path}, "hosts")
				if got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, "you trusted for this server") {
					t.Fatalf("result = %+v", got)
				}
				nothingSecretSent(t, server)
			})
		}
	}
}

// Another path of a saved address is a server of its own, but the same
// certificate, so nothing is asked (ADR-136 §5). The fingerprint works.
func TestLoginDoesNotAskForAnotherPathOfASavedServer(t *testing.T) {
	old, now := newOwnAuthority(t), newOwnAuthority(t)
	for _, path := range []string{"/x", "/."} {
		server := newOwnServer(t, now, now.PEM())
		config := trusted(t, strings.Replace(server.URL, "127.0.0.1", "[::ffff:127.0.0.1]", 1), old)
		got := runAuth(t, authRun{terminal: true, config: config, stdin: "yes\n"}, "login", server.URL+path, "--email", testEmail)
		if got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, askedForTheFingerprint) ||
			!strings.Contains(got.stderr, "--ca-fingerprint") {
			t.Errorf("%s = %+v", path, got)
		}
		for _, request := range server.log() {
			if strings.HasSuffix(request.Path, "/ca.crt") {
				t.Errorf("%s: the authority was fetched to ask about it", path)
			}
		}
		nothingSecretSent(t, server)
	}
}

// config.yaml is lost and the credentials are not: what is left under the name
// belongs to another server.
func TestANewServerDoesNotGetALeftoverToken(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	path := seed(t, "https://192.0.2.1", cred.Credential{Kind: cred.KindDeviceToken, Secret: oldToken, User: "maxim"})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	login := func(password string) authResult {
		return runAuth(t, authRun{config: path, stdin: password + "\n"},
			passwordLogin(server.URL, "--name", "lab", "--ca-fingerprint", authority.fingerprint())...)
	}
	if got := login("wrong"); got.code != clierr.ExitAuth || savedCredentials(t, path, "lab").Token == nil {
		t.Fatalf("a wrong password removed it: %+v", got)
	}
	if got := login(testPassword); got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	if got := runAuth(t, authRun{config: path}, "whoami"); got.code != 0 {
		t.Errorf("whoami = %+v", got)
	}
	for _, request := range server.log() {
		if strings.Contains(request.Auth, oldToken) {
			t.Fatal("the leftover token was sent to the new server")
		}
	}
}
