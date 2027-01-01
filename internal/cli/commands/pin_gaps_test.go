package commands_test

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const changedSigner = "not the one you trusted for this server"

func portOf(server *authServer) string { return server.URL[strings.LastIndex(server.URL, ":")+1:] }

// What the connection reads as the pinned address meets the pin, however it is
// written.
func TestAnotherWritingOfTheAddressMeetsThePin(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	called(t, "ops.lan")
	server := startOwnAuthServer(t, proxy, nil, &x509.Certificate{DNSNames: []string{"ops.lan"}})
	server.URL = strings.Replace(server.URL, "127.0.0.1", "ops.lan", 1)
	path := signedInWithFingerprint(t, own, server)
	for _, address := range []string{
		"https://ops.lan:0" + portOf(server), "https://ops。lan:" + portOf(server), "https://ｏｐｓ.lan:" + portOf(server) + "/x",
	} {
		for command, args := range map[string][]string{
			"login": signIn(address, "--name", "two"), "--server": {"whoami", "--server", address},
		} {
			t.Run(command+" "+address, func(t *testing.T) {
				server.reset()
				got := runAuth(t, authRun{config: path, stdin: testPassword + "\n", env: map[string]string{"MACHINARCHY_TOKEN": environmentToken}}, args...)
				nothingSecretSent(t, server)
				if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, changedSigner) {
					t.Fatalf("result = %+v", got)
				}
			})
		}
	}
}

// An address that cannot be compared with the saved ones is not used at all.
func TestAnAddressThatCannotBeReadIsRefused(t *testing.T) {
	path := configPath(t)
	for _, address := range []string{"https://ops.lan:65979", "https://ops.lan:99999999999999999999", "https://a\u200d。lan", "https://xn--é.lan"} {
		for _, args := range [][]string{signIn(address), {"whoami", "--server", address}} {
			got := runAuth(t, authRun{config: path, stdin: testPassword + "\n", env: map[string]string{"MACHINARCHY_TOKEN": environmentToken}}, args...)
			if got.code != clierr.ExitUsage || strings.Contains(got.stderr, "Checking") {
				t.Errorf("%v = %+v", args, got)
			}
		}
	}
}

// Older CLIs could save one address twice. The address then means the server
// with the pin; the other one still has its name.
func TestLoginPrefersThePinnedOneOfTwoSavedServers(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, proxy, nil)
	path := signedInWithFingerprint(t, own, server)
	data, err := os.ReadFile(path) // #nosec G304 -- test path
	if err != nil {
		t.Fatal(err)
	}
	twice := strings.Replace(string(data), "servers:\n", "servers:\n    aaa:\n        url: "+server.URL+"\n", 1)
	if err := os.WriteFile(path, []byte(twice), 0o600); err != nil {
		t.Fatal(err)
	}
	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn(server.URL)...)
	nothingSecretSent(t, server)
	if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, changedSigner) {
		t.Fatalf("by address = %+v", got)
	}
	if got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn("aaa")...); got.code != 0 {
		t.Fatalf("by name = %+v", got)
	}
}

// --ca-fingerprint is what the alarm names, so its own errors do not lead to
// --ca-file either.
func TestTheFingerprintFlagDoesNotLeadAwayFromAPin(t *testing.T) {
	knownAuthority(t)
	own, other := newOwnAuthority(t), newOwnAuthority(t)
	good := func() *x509.Certificate {
		return &x509.Certificate{IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	}
	for name, server := range map[string]*authServer{
		"expired":                              startOwnAuthServer(t, own, own.PEM(), faultyCertificates()["expired"]),
		"expired, nothing offered":             startOwnAuthServer(t, own, nil, faultyCertificates()["expired"]),
		"unknown signer hides the authority":   startOwnAuthServer(t, other, nil, good()),
		"unknown signer relays the authority":  startOwnAuthServer(t, other, own.PEM(), good()),
		"unknown signer offers no certificate": startOwnAuthServer(t, other, []byte("x"), good()),
	} {
		for _, target := range []string{"lab", server.URL + "/x"} {
			t.Run(name+", "+target, func(t *testing.T) {
				path := signedInWithFingerprint(t, own, server)
				server.reset()
				got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn(target, "--ca-fingerprint", own.fingerprint())...)
				nothingSecretSent(t, server)
				if got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, "--ca-file") || !strings.Contains(got.stderr, "Ask the person who runs the server") {
					t.Fatalf("result = %+v", got)
				}
			})
		}
	}
	// Without a pin the file is still the way for an older server.
	server := startOwnAuthServer(t, own, nil, good())
	got := runAuth(t, authRun{config: trusted(t, server.URL, own), stdin: testPassword + "\n"}, signIn("lab", "--ca-fingerprint", own.fingerprint())...)
	if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, "--ca-file") {
		t.Fatalf("without a pin = %+v", got)
	}
}

// The pin of the address does not count for a sign-in with --ca-file, and the
// person hears it before the password goes out.
func TestACAFileForAnotherPathOfAPinnedAddressWarns(t *testing.T) {
	knownAuthority(t)
	own := newOwnAuthority(t)
	server := newOwnServer(t, own, own.PEM())
	path := signedInWithFingerprint(t, own, server)
	got := runAuth(t, authRun{config: path, stdin: testPassword + "\n"}, signIn(server.URL+"/x", "--name", "two", "--ca-file", savedAuthorityFile(path))...)
	warning := strings.Index(got.stderr, "the authority saved for lab")
	if warning < 0 || warning > strings.Index(got.stderr, "Checking") {
		t.Fatalf("result = %+v", got)
	}
}

// takenOver is a server with a certificate of own, until it has answered last
// (any request when it is empty); then somebody with a certificate of other is
// in between. leaked says whether that one got a password or a token.
func takenOver(t *testing.T, own, other ownAuthority, last string) (server *authServer, between, leaked *atomic.Bool) {
	t.Helper()
	between, leaked = &atomic.Bool{}, &atomic.Bool{}
	certificate := func(authority ownAuthority) tls.Certificate {
		leaf := sign(t, &x509.Certificate{IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, &authority)

		return tls.Certificate{Certificate: [][]byte{leaf.certificate.Raw}, PrivateKey: leaf.key}
	}
	right, wrong := certificate(own), certificate(other)
	server = &authServer{sessions: map[string]bool{}, tokens: map[string]*issued{}, nextID: 1}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if between.Load() && (r.Header.Get("Authorization") != "" || r.Method == http.MethodPost) {
			leaked.Store(true)
		}
		if r.URL.Path == "/install/ca.crt" {
			_, _ = w.Write(own.PEM())
		} else {
			server.serve(w, r)
		}
		if last == "" || r.URL.Path == last {
			between.Store(true)
		}
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS12, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		shown := right
		if between.Load() {
			shown = wrong
		}

		return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{shown}}, nil
	}}
	ts.Config.ErrorLog = log.New(io.Discard, "", 0)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	server.Server = ts

	return server, between, leaked
}

// The clients made right after the sign-in keep the pin: here somebody whose
// authority the computer knows steps in between at that moment.
func TestThePinHoldsRightAfterTheSignIn(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	for name, c := range map[string]struct {
		last, stdin string
		args        []string
	}{
		"password": {"/api/auth/login", testPassword, signIn("lab")},
		"token":    {"", environmentToken, []string{"login", "lab", "--with-token"}},
	} {
		t.Run(name, func(t *testing.T) {
			server, between, leaked := takenOver(t, own, proxy, c.last)
			got := runAuth(t, authRun{config: signedInWithFingerprint(t, own, server), stdin: c.stdin + "\n"}, c.args...)
			if !between.Load() || leaked.Load() {
				t.Fatalf("between = %v, leaked = %v, result = %+v", between.Load(), leaked.Load(), got)
			}
		})
	}
}

// Somebody steps in after the fingerprint was compared: the password stays
// here, and the message leads neither to --ca-file nor blames the right signer.
func TestTakenOverAfterTheFingerprintWasCompared(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	for name, other := range map[string]ownAuthority{"known signer": proxy, "unknown signer": newOwnAuthority(t)} {
		for _, saved := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", saved", false: ", new"}[saved], func(t *testing.T) {
				server, between, leaked := takenOver(t, own, other, "/healthz/ready")
				config, args := configPath(t), passwordLogin(server.URL, "--ca-fingerprint", own.fingerprint())
				if saved {
					config, args = signedInWithFingerprint(t, own, server), signIn("lab", "--ca-fingerprint", own.fingerprint())
				}
				got := runAuth(t, authRun{config: config, stdin: testPassword + "\n"}, args...)
				if !between.Load() || leaked.Load() || got.code != clierr.ExitUnavailable || strings.Contains(got.stderr, "--ca-file") ||
					!strings.Contains(got.stderr, "since its authority was checked") {
					t.Fatalf("between = %v, leaked = %v, result = %+v", between.Load(), leaked.Load(), got)
				}
			})
		}
	}
}

// Systems read 127.1 or 2130706433 as an IP address and Go does not, so such an
// address is refused. A config that holds one still loads.
func TestAnOldWritingOfAnIPAddressIsRefused(t *testing.T) {
	proxy, own := knownAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, proxy, nil)
	path := signedInWithFingerprint(t, own, server)
	data, err := os.ReadFile(path) // #nosec G304 -- test path
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(string(data), "servers:\n", "servers:\n    old:\n        url: https://127.1:"+portOf(server)+"\n", 1)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MACHINARCHY_TOKEN": environmentToken}
	for _, host := range []string{"127.0.0.001", "127.1", "2130706433", "0x7f.0.0.1", "0X7F000001", "127.0.0.1.."} {
		address := "https://" + host + ":" + portOf(server)
		for _, args := range [][]string{signIn(address, "--name", "two"), {"whoami", "--server", address}} {
			if got := runAuth(t, authRun{config: path, stdin: testPassword + "\n", env: env}, args...); got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "cannot be read") {
				t.Errorf("%v = %+v", args, got)
			}
		}
	}
	for _, args := range [][]string{signIn("old"), {"whoami", "--server", "old"}} {
		if got := runAuth(t, authRun{config: path, stdin: testPassword + "\n", env: env}, args...); got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "cannot be read") {
			t.Errorf("%v = %+v", args, got)
		}
	}
	nothingSecretSent(t, server)
	if got := runAuth(t, authRun{config: path}, "switch", "lab"); got.code != 0 {
		t.Errorf("switch = %+v", got)
	}
}
