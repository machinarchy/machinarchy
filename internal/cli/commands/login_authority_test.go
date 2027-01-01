package commands_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil/testutil"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// ownAuthority is the authority a test server signs its certificate with.
type ownAuthority struct {
	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
}

func (a ownAuthority) PEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.certificate.Raw})
}

func (a ownAuthority) fingerprint() string {
	sum := sha256.Sum256(a.certificate.Raw)

	return strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":")
}

func sign(t *testing.T, template *x509.Certificate, parent *ownAuthority) ownAuthority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template.SerialNumber = big.NewInt(time.Now().UnixNano())
	if template.NotBefore.IsZero() {
		template.NotBefore, template.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	}
	signer, signerKey := template, key
	if parent != nil {
		signer, signerKey = parent.certificate, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	return ownAuthority{certificate: certificate, key: key}
}

func newOwnAuthority(t *testing.T) ownAuthority {
	t.Helper()

	return sign(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "Test Local Authority"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}, nil)
}

// newOwnServer is the fake server behind a certificate of its own authority,
// which it hands out at /install/ca.crt when offer is not nil.
func newOwnServer(t *testing.T, authority ownAuthority, offer []byte) *authServer {
	t.Helper()

	return startOwnAuthServer(t, authority, offer, &x509.Certificate{IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}})
}

// newNamedServer is newOwnServer with a certificate for a name.
func newNamedServer(t *testing.T, authority ownAuthority, name string) *authServer {
	t.Helper()

	return startOwnAuthServer(t, authority, authority.PEM(), &x509.Certificate{DNSNames: []string{name}})
}

func startOwnAuthServer(t *testing.T, authority ownAuthority, offer []byte, template *x509.Certificate) *authServer {
	t.Helper()
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	leaf := sign(t, template, &authority)

	s := &authServer{sessions: map[string]bool{}, tokens: map[string]*issued{}, nextID: 1}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/install/ca.crt" && offer != nil {
			_, _ = w.Write(offer)

			return
		}
		s.serve(w, r)
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{
		Certificate: [][]byte{leaf.certificate.Raw}, PrivateKey: leaf.key,
	}}}
	ts.Config.ErrorLog = log.New(io.Discard, "", 0)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	s.Server = ts

	return s
}

// nothingSecretSent fails when the server got a password or a token.
func nothingSecretSent(t *testing.T, server *authServer) {
	t.Helper()
	for _, request := range server.log() {
		if request.Auth != "" || len(request.Body) != 0 {
			t.Errorf("the server got %s %s with a credential or a body", request.Method, request.Path)
		}
	}
}

func nothingSaved(t *testing.T, path string) {
	t.Helper()
	for _, file := range []string{path, profile.CredentialsPath(path), filepath.Join(filepath.Dir(path), "ca")} {
		if _, err := os.Stat(file); err == nil {
			t.Errorf("a sign-in that failed saved %s", file)
		}
	}
}

func passwordLogin(url string, extra ...string) []string {
	return append([]string{"login", url, "--name", "lab", "--email", testEmail, "--password-stdin", "--no-stay-signed-in"}, extra...)
}

func wantSavedAuthority(t *testing.T, path string, authority ownAuthority) {
	t.Helper()
	saved := filepath.Join(filepath.Dir(path), "ca", "lab.pem")
	testutil.WantPrivate(t, saved)
	if data, err := os.ReadFile(saved); err != nil || string(data) != string(authority.PEM()) { // #nosec G304 -- test path
		t.Fatalf("saved authority = %q, %v", data, err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "ca-file: "+filepath.Join("ca", "lab.pem")) { // #nosec G304 -- test path
		t.Fatalf("config = %q", data)
	}
}

func TestLoginWithTheFingerprint(t *testing.T) {
	authority := newOwnAuthority(t)
	// Colons and upper case are optional.
	for _, fingerprint := range []string{authority.fingerprint(), strings.ToLower(strings.ReplaceAll(authority.fingerprint(), ":", ""))} {
		server := newOwnServer(t, authority, authority.PEM())
		path := configPath(t)

		got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, passwordLogin(server.URL, "--ca-fingerprint", fingerprint)...)
		if got.code != 0 {
			t.Fatalf("login = %+v", got)
		}
		wantSavedAuthority(t, path, authority)
		if got := runAuth(t, authRun{config: path}, "whoami"); got.code != 0 || !strings.Contains(got.stdout, "maxim") {
			t.Fatalf("whoami = %+v", got)
		}
	}
}

func TestLoginWithTheFingerprintAndAToken(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	server.addToken("mch_pat_ci-SECRET-0001", "ci", "operator")
	path := configPath(t)

	got := runAuth(t, authRun{stdin: "mch_pat_ci-SECRET-0001\n", config: path},
		"login", server.URL, "--name", "lab", "--with-token", "--no-input", "--ca-fingerprint", authority.fingerprint())
	if got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	wantSavedAuthority(t, path, authority)
}

func TestLoginWithTheFingerprintAndAnInvitation(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	server.addInviteToken("invite-token", "operator")
	path := configPath(t)

	got := runAuth(t, authRun{stdin: "invite-token\n" + testPassword + "\n", config: path},
		"login", server.URL, "--name", "lab", "--invite", "--username", "alice", "--no-stay-signed-in",
		"--ca-fingerprint", authority.fingerprint())
	if got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	wantSavedAuthority(t, path, authority)
}

// "Stay signed in" uses the same connection.
func TestLoginWithTheFingerprintStaysSignedIn(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	path := configPath(t)

	got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, "login", server.URL, "--name", "lab", "--email", testEmail,
		"--password-stdin", "--stay-signed-in", "--ca-fingerprint", authority.fingerprint())
	if got.code != 0 || savedCredentials(t, path, "lab").Token == nil {
		t.Fatalf("login = %+v", got)
	}
}

func TestLoginWithAnotherFingerprintSendsNothing(t *testing.T) {
	authority, other := newOwnAuthority(t), newOwnAuthority(t)
	for name, args := range map[string][]string{
		"password": {"--email", testEmail, "--password-stdin"},
		"token":    {"--with-token"},
		"invite":   {"--invite", "--username", "alice"},
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, authority, authority.PEM())
			path := configPath(t)
			got := runAuth(t, authRun{stdin: testPassword + "\n" + testPassword + "\n", config: path},
				append([]string{"login", server.URL, "--name", "lab", "--ca-fingerprint", other.fingerprint()}, args...)...)
			if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, "not the one with this fingerprint") {
				t.Fatalf("result = %+v", got)
			}
			// A fingerprint beside the command would be pasted unread.
			if strings.Contains(got.stderr, authority.fingerprint()) {
				t.Errorf("the offered fingerprint is shown: %s", got.stderr)
			}
			nothingSecretSent(t, server)
			nothingSaved(t, path)
		})
	}
}

func TestLoginRefusesHalfAFingerprintAndBothFlags(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	full := authority.fingerprint()
	for name, args := range map[string][]string{
		"a part":     {"--ca-fingerprint", full[:47]},
		"not hex":    {"--ca-fingerprint", "ZZ" + full[2:]},
		"too long":   {"--ca-fingerprint", full + ":00"},
		"empty":      {"--ca-fingerprint", ""},
		"SSH style":  {"--ca-fingerprint", "SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWG3hSuFU"},
		"both flags": {"--ca-fingerprint", full, "--ca-file", "ca.pem"},
	} {
		t.Run(name, func(t *testing.T) {
			path := configPath(t)
			got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, passwordLogin(server.URL, args...)...)
			if got.code != clierr.ExitUsage {
				t.Fatalf("result = %+v", got)
			}
			nothingSaved(t, path)
		})
	}
	if len(server.log()) != 0 {
		t.Errorf("the server was asked: %+v", server.log())
	}
}

// Only the authority with the fingerprint counts, also when the computer
// trusts the certificate anyway: here through the CA file saved before.
func TestLoginWithTheFingerprintIgnoresOtherTrust(t *testing.T) {
	authority, other := newOwnAuthority(t), newOwnAuthority(t)
	server := newOwnServer(t, authority, other.PEM())
	path := configPath(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, authority.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, passwordLogin(server.URL, "--ca-file", ca)...); got.code != 0 {
		t.Fatalf("login with the CA file = %+v", got)
	}
	server.reset()

	got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, passwordLogin(server.URL, "--ca-fingerprint", other.fingerprint())...)
	if got.code != clierr.ExitUnavailable {
		t.Fatalf("result = %+v", got)
	}
	nothingSecretSent(t, server)
	wantSavedAuthority(t, path, authority)
}

// trustedByTheComputer stands for a public certificate, or a company's
// authority: requests that name no authority of their own accept this one.
func trustedByTheComputer(t *testing.T, authority ownAuthority) {
	t.Helper()
	transport := http.DefaultTransport.(*http.Transport)
	original := transport.TLSClientConfig
	roots := x509.NewCertPool()
	roots.AddCert(authority.certificate)
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	transport.CloseIdleConnections()
	t.Cleanup(func() {
		transport.TLSClientConfig = original
		transport.CloseIdleConnections()
	})
}

// A certificate the computer trusts and that does not lead to what the server
// hands out: the flag would pass without having checked anything, so it stops.
// A Caddy that once had an authority of its own still hands that one out, but so
// does a proxy that opens the encryption: then the flag is not called needless.
func TestLoginWithAFingerprintThatIsNotNeeded(t *testing.T) {
	authority, unused := newOwnAuthority(t), newOwnAuthority(t)
	trustedByTheComputer(t, authority)
	for name, test := range map[string]struct {
		offer []byte
		code  int
		says  string
	}{
		"nothing offered":     {nil, clierr.ExitUsage, "--ca-fingerprint is not needed"},
		"an unused authority": {unused.PEM(), clierr.ExitUnavailable, "opens the encryption"},
	} {
		t.Run(name, func(t *testing.T) {
			// A name that should have a public certificate.
			called(t, "ops.example.com")
			server := startOwnAuthServer(t, authority, test.offer, &x509.Certificate{DNSNames: []string{"ops.example.com"}})
			server.URL = strings.Replace(server.URL, "127.0.0.1", "ops.example.com", 1)
			path := configPath(t)
			got := runAuth(t, authRun{stdin: testPassword + "\n", config: path},
				passwordLogin(server.URL, "--ca-fingerprint", unused.fingerprint())...)
			if got.code != test.code || !strings.Contains(got.stderr, test.says) {
				t.Fatalf("result = %+v", got)
			}
			nothingSecretSent(t, server)
			nothingSaved(t, path)
		})
	}
}

// An authority that the computer trusts as well is compared like any other.
func TestLoginWithTheFingerprintOfAnAuthorityTheComputerTrusts(t *testing.T) {
	authority := newOwnAuthority(t)
	trustedByTheComputer(t, authority)
	server := newOwnServer(t, authority, authority.PEM())
	path := configPath(t)

	got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, passwordLogin(server.URL, "--ca-fingerprint", authority.fingerprint())...)
	if got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	wantSavedAuthority(t, path, authority)
}

func TestLoginWithAFingerprintNeedsHTTPS(t *testing.T) {
	server := newAuthServer(t, false)
	path := configPath(t)
	got := runAuth(t, authRun{stdin: testPassword + "\n", config: path},
		passwordLogin(server.URL, "--ca-fingerprint", newOwnAuthority(t).fingerprint())...)
	if got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "https://") {
		t.Fatalf("plain http = %+v", got)
	}
	nothingSecretSent(t, server)
	nothingSaved(t, path)
}

func TestLoginWithAFingerprintWhenNoAuthorityIsOffered(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, []byte("<!doctype html>"))
	path := configPath(t)

	got := runAuth(t, authRun{stdin: testPassword + "\n", config: path},
		passwordLogin(server.URL, "--ca-fingerprint", authority.fingerprint())...)
	if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, "does not hand out") || !strings.Contains(got.stderr, "--ca-file") {
		t.Fatalf("result = %+v", got)
	}
	nothingSecretSent(t, server)
	nothingSaved(t, path)
}

// The authority is saved only after the sign-in has worked.
func TestLoginWithTheFingerprintSavesNothingAfterAWrongPassword(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	path := configPath(t)

	got := runAuth(t, authRun{stdin: "wrong\n", config: path}, passwordLogin(server.URL, "--ca-fingerprint", authority.fingerprint())...)
	if got.code != clierr.ExitAuth {
		t.Fatalf("result = %+v", got)
	}
	nothingSaved(t, path)
}

// The name becomes the name of a file, so it is checked before one is written.
func TestLoginRefusesANameThatLeavesTheFolder(t *testing.T) {
	authority := newOwnAuthority(t)
	server := newOwnServer(t, authority, authority.PEM())
	path := configPath(t)

	got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, "login", server.URL, "--name", "../../escaped",
		"--email", testEmail, "--password-stdin", "--ca-fingerprint", authority.fingerprint())
	if got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "not a valid server name") {
		t.Fatalf("result = %+v", got)
	}
	nothingSecretSent(t, server)
	if found, _ := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(path)), "escaped*")); len(found) != 0 {
		t.Errorf("a file was written outside the folder: %v", found)
	}
}

// Without the flag nothing changes: exit code 4, and --yes answers nothing.
// The message names the flag.
func TestLoginToAnUnknownAuthorityWithoutTheFlag(t *testing.T) {
	authority := newOwnAuthority(t)
	for _, extra := range [][]string{nil, {"--yes"}, {"--yes", "--no-input"}} {
		server := newOwnServer(t, authority, authority.PEM())
		path := configPath(t)
		got := runAuth(t, authRun{stdin: testPassword + "\n", config: path}, passwordLogin(server.URL, extra...)...)
		if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, "--ca-fingerprint") || !strings.Contains(got.stderr, "--ca-file ca.pem") {
			t.Fatalf("%v: result = %+v", extra, got)
		}
		if strings.Contains(got.stderr, authority.fingerprint()) {
			t.Error("the offered fingerprint is shown")
		}
		nothingSecretSent(t, server)
		nothingSaved(t, path)
	}
}

// ---- the question at the first sign-in (ADR-136 §3) ---------------------------

// called gives the test server a name: requests to NAME reach 127.0.0.1.
func called(t *testing.T, name string) {
	t.Helper()
	transport := http.DefaultTransport.(*http.Transport)
	dial, proxy := transport.DialContext, transport.Proxy
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(address); err == nil && strings.EqualFold(host, name) {
			address = net.JoinHostPort("127.0.0.1", port)
		}

		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	transport.CloseIdleConnections()
	t.Cleanup(func() {
		transport.DialContext, transport.Proxy = dial, proxy
		transport.CloseIdleConnections()
	})
}

const askedForTheFingerprint = "Type yes if it is the same, or paste the fingerprint from the server: "

// onTerminal signs in with a password that is typed, after answer.
func onTerminal(t *testing.T, path, url, answer string, extra ...string) authResult {
	t.Helper()

	return runAuth(t, authRun{terminal: true, config: path, stdin: answer, secrets: []string{testPassword}},
		append([]string{"login", url, "--name", "lab", "--email", testEmail, "--no-stay-signed-in"}, extra...)...)
}

func TestLoginAsksAboutAnUnknownAuthority(t *testing.T) {
	authority := newOwnAuthority(t)
	for name, answer := range map[string]string{"yes": "yes\n", "the fingerprint": strings.ToLower(authority.fingerprint()) + "\n"} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, authority, authority.PEM())
			path := configPath(t)
			got := onTerminal(t, path, server.URL, answer)
			if got.code != 0 {
				t.Fatalf("login = %+v", got)
			}
			for _, want := range []string{
				"This server signs its own certificate, and this computer does not know it yet.",
				"  Fingerprint of its authority (SHA-256):\n  " + authority.fingerprint() + "\n",
				"somebody else may get your password",
				askedForTheFingerprint,
			} {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
				}
			}
			// Anybody can choose the name in a certificate.
			if strings.Contains(got.stdout+got.stderr, "Test Local Authority") {
				t.Error("the name in the certificate is shown")
			}
			wantSavedAuthority(t, path, authority)
		})
	}
}

// An inner name is asked about like an IP address.
func TestLoginAsksForAnInnerName(t *testing.T) {
	for _, name := range []string{"ops.lan", "ops", "Ops.Home.Arpa"} {
		t.Run(name, func(t *testing.T) {
			authority := newOwnAuthority(t)
			server := newNamedServer(t, authority, name)
			called(t, name)
			got := onTerminal(t, configPath(t), "https://"+name+":"+server.URL[strings.LastIndex(server.URL, ":")+1:], "yes\n")
			if got.code != 0 || !strings.Contains(got.stderr, askedForTheFingerprint) {
				t.Fatalf("login = %+v", got)
			}
		})
	}
}

func TestLoginStopsAtAnyOtherAnswer(t *testing.T) {
	authority, other := newOwnAuthority(t), newOwnAuthority(t)
	for name, answer := range map[string]string{
		"Enter": "\n", "y": "y\n", "no": "no\n", "YES": "YES\n", "end of input": "",
		"another fingerprint": other.fingerprint() + "\n",
		"a part of it":        authority.fingerprint()[:47] + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, authority, authority.PEM())
			path := configPath(t)
			got := onTerminal(t, path, server.URL, answer)
			if got.code == 0 || len(got.secretsAsked) != 0 {
				t.Fatalf("result = %+v", got)
			}
			if name != "end of input" && got.code != clierr.ExitUnavailable {
				t.Errorf("exit code = %d", got.code)
			}
			nothingSecretSent(t, server)
			nothingSaved(t, path)
		})
	}
}

func TestLoginDoesNotAsk(t *testing.T) {
	authority := newOwnAuthority(t)
	notAsked := func(t *testing.T, got authResult, server *authServer) {
		t.Helper()
		if got.code == 0 || strings.Contains(got.stderr, askedForTheFingerprint) || len(got.secretsAsked) != 0 {
			t.Fatalf("result = %+v", got)
		}
		nothingSecretSent(t, server)
	}

	// A public name should have a public certificate, also when it leads to a
	// private address.
	t.Run("a public name", func(t *testing.T) {
		server := newNamedServer(t, authority, "ops.example.com")
		called(t, "ops.example.com")
		path := configPath(t)
		got := onTerminal(t, path, "https://ops.example.com:"+server.URL[strings.LastIndex(server.URL, ":")+1:], "yes\n")
		notAsked(t, got, server)
		if got.code != clierr.ExitUnavailable || !strings.Contains(got.stderr, "--ca-fingerprint") {
			t.Fatalf("result = %+v", got)
		}
		nothingSaved(t, path)
	})
	t.Run("a saved server", func(t *testing.T) {
		server := newOwnServer(t, authority, authority.PEM())
		notAsked(t, onTerminal(t, seed(t, server.URL), server.URL, "yes\n"), server)
	})
	// The same server, typed another way, is not a new one.
	for name, forms := range map[string][2]string{
		"with a trailing dot": {"ops.lan", "ops.lan."},
		"in capitals":         {"ops.lan", "OPS.LAN"},
		"as IPv6 of its IPv4": {"127.0.0.1", "[::ffff:127.0.0.1]"},
	} {
		t.Run("a saved server "+name, func(t *testing.T) {
			server := newOwnServer(t, authority, authority.PEM())
			port := server.URL[strings.LastIndex(server.URL, ":")+1:]
			path := seed(t, "https://"+forms[0]+":"+port)
			got := runAuth(t, authRun{terminal: true, config: path, stdin: "yes\n"}, "login", "https://"+forms[1]+":"+port, "--email", testEmail)
			notAsked(t, got, server)
		})
	}
	// Only an unknown signer is a question: not another name, not an old one.
	for name, template := range map[string]*x509.Certificate{
		"a certificate for another name": {DNSNames: []string{"other.lan"}},
		"an expired certificate": {
			IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
			NotBefore:   time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-24 * time.Hour),
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := startOwnAuthServer(t, authority, authority.PEM(), template)
			path := configPath(t)
			notAsked(t, onTerminal(t, path, server.URL, "yes\n"), server)
			nothingSaved(t, path)
		})
	}
	t.Run("--yes on a terminal answers nothing", func(t *testing.T) {
		server := newOwnServer(t, authority, authority.PEM())
		path := configPath(t)
		got := onTerminal(t, path, server.URL, "\n", "--yes")
		if got.code != clierr.ExitUnavailable || len(got.secretsAsked) != 0 {
			t.Fatalf("result = %+v", got)
		}
		nothingSecretSent(t, server)
		nothingSaved(t, path)
	})
	for name, args := range map[string][]string{"--no-input": {"--no-input"}, "--yes without a terminal": {"--yes", "--password-stdin"}} {
		t.Run(name, func(t *testing.T) {
			server := newOwnServer(t, authority, authority.PEM())
			path := configPath(t)
			got := runAuth(t, authRun{terminal: name == "--no-input", config: path, stdin: "yes\n"},
				append([]string{"login", server.URL, "--name", "lab", "--email", testEmail}, args...)...)
			notAsked(t, got, server)
			if got.code != clierr.ExitUnavailable {
				t.Errorf("exit code = %d", got.code)
			}
			nothingSaved(t, path)
		})
	}
	t.Run("no authority offered", func(t *testing.T) {
		server := newOwnServer(t, authority, []byte("<!doctype html>"))
		path := configPath(t)
		got := onTerminal(t, path, server.URL, "yes\n")
		notAsked(t, got, server)
		if !strings.Contains(got.stderr, "is not trusted (certificate signed by unknown authority)") {
			t.Fatalf("result = %+v", got)
		}
		nothingSaved(t, path)
	})
	t.Run("a CA file", func(t *testing.T) {
		server := newOwnServer(t, authority, authority.PEM())
		ca := filepath.Join(t.TempDir(), "ca.pem")
		if err := os.WriteFile(ca, newOwnAuthority(t).PEM(), 0o600); err != nil {
			t.Fatal(err)
		}
		notAsked(t, onTerminal(t, configPath(t), server.URL, "yes\n", "--ca-file", ca), server)
	})
}
