package api_test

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
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCertificate(t *testing.T, template *x509.Certificate, parent *testCA) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if template.SerialNumber == nil {
		template.SerialNumber = big.NewInt(time.Now().UnixNano())
	}
	if template.NotBefore.IsZero() {
		template.NotBefore = time.Now().Add(-time.Hour)
	}
	if template.NotAfter.IsZero() {
		template.NotAfter = time.Now().Add(time.Hour)
	}
	signer, signerKey := template, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	return testCA{cert: cert, key: key}
}

func authorityTemplate(name string) *x509.Certificate {
	return &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
}

func newAuthority(t *testing.T, name string) testCA {
	return newCertificate(t, authorityTemplate(name), nil)
}

func certificatePEM(certs ...testCA) []byte {
	var out []byte
	for _, c := range certs {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw})...)
	}

	return out
}

// ownServer is a server as Caddy makes it: a certificate of an intermediate
// authority, sent with it but without the root. answer serves /install/ca.crt.
type ownServer struct {
	url      string
	mu       sync.Mutex
	requests []*http.Request
	bodies   []string
}

func (s *ownServer) seen() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]*http.Request(nil), s.requests...)
}

func startOwnServer(t *testing.T, root testCA, leaf *x509.Certificate, answer http.HandlerFunc) *ownServer {
	t.Helper()
	intermediate := newCertificate(t, authorityTemplate("intermediate"), &root)
	if leaf == nil {
		leaf = &x509.Certificate{IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	}
	leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	server := newCertificate(t, leaf, &intermediate)

	own := &ownServer{}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		own.mu.Lock()
		own.requests = append(own.requests, r.Clone(context.Background()))
		own.bodies = append(own.bodies, string(body))
		own.mu.Unlock()
		if r.URL.Path == "/install/ca.crt" {
			answer(w, r)
		}
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{
		Certificate: [][]byte{server.cert.Raw, intermediate.cert.Raw}, PrivateKey: server.key,
	}}}
	ts.Config.ErrorLog = discardLog()
	ts.StartTLS()
	t.Cleanup(ts.Close)
	own.url = ts.URL

	return own
}

func serve(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
}

func TestFetchAuthorityGivesTheOfferedRoot(t *testing.T) {
	root := newAuthority(t, "root")
	// With and without the newline at the end: Caddy drops it.
	for _, answer := range [][]byte{certificatePEM(root), []byte(strings.TrimSpace(string(certificatePEM(root))))} {
		server := startOwnServer(t, root, nil, serve(answer))

		authority, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url + "/"})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(root.cert.Raw)
		want := strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":")
		if authority.Fingerprint() != want {
			t.Errorf("fingerprint = %s, want %s", authority.Fingerprint(), want)
		}
		block, _ := pem.Decode(authority.PEM())
		if block == nil || string(block.Bytes) != string(root.cert.Raw) {
			t.Error("PEM() is not the offered certificate")
		}
		// The certificate itself is enough to reach the server.
		if err := api.Ping(context.Background(), api.Endpoint{URL: server.url, Authority: authority}); err != nil {
			t.Errorf("Ping with the authority: %v", err)
		}
	}
}

func TestOnlyTheGivenAuthorityCounts(t *testing.T) {
	root := newAuthority(t, "root")
	server := startOwnServer(t, root, nil, serve(certificatePEM(root)))
	authority, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url})
	if err != nil {
		t.Fatal(err)
	}
	other := startOwnServer(t, newAuthority(t, "other"), nil, serve(nil))
	if err := api.Ping(context.Background(), api.Endpoint{URL: other.url, Authority: authority}); err == nil {
		t.Fatal("a server of another authority was accepted")
	}
}

// The connection without a check carries nothing secret, follows no redirect
// and asks for one path only.
func TestFetchAuthoritySendsNothing(t *testing.T) {
	root := newAuthority(t, "root")
	server := startOwnServer(t, root, nil, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	withUser, err := url.Parse(server.url)
	if err != nil {
		t.Fatal(err)
	}
	withUser.User = url.UserPassword("admin", "secret")

	_, err = api.FetchAuthority(context.Background(), api.Endpoint{URL: withUser.String()})
	if !errors.Is(err, api.ErrNoAuthority) {
		t.Fatalf("err = %v, want ErrNoAuthority", err)
	}
	seen := server.seen()
	if len(seen) != 1 {
		t.Fatalf("%d requests, want 1: a redirect was followed", len(seen))
	}
	request := seen[0]
	if request.Method != http.MethodGet || request.URL.Path != "/install/ca.crt" || server.bodies[0] != "" {
		t.Errorf("request = %s %s with body %q", request.Method, request.URL, server.bodies[0])
	}
	for name := range request.Header {
		if name != "User-Agent" && name != "Accept-Encoding" && name != "Connection" {
			t.Errorf("the request carries %s", name)
		}
	}
}

func TestFetchAuthorityRefuses(t *testing.T) {
	root := newAuthority(t, "root")
	other := newAuthority(t, "other")

	expired := authorityTemplate("expired")
	expired.NotBefore, expired.NotAfter = time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour)
	early := authorityTemplate("early")
	early.NotBefore, early.NotAfter = time.Now().Add(24*time.Hour), time.Now().Add(48*time.Hour)
	noAuthority := newCertificate(t, &x509.Certificate{Subject: pkix.Name{CommonName: "leaf"}}, nil)
	signedByOther := newCertificate(t, authorityTemplate("signed by other"), &root)

	headers := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Headers: map[string]string{"a": "b"}, Bytes: root.cert.Raw})

	for name, answer := range map[string]http.HandlerFunc{
		"nothing":               serve(nil),
		"a web page":            serve([]byte("<!doctype html><title>Machinarchy</title>")),
		"not found":             http.NotFound,
		"an error with a body":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500); _, _ = w.Write(certificatePEM(root)) },
		"two certificates":      serve(certificatePEM(root, other)),
		"a broken block before": serve(append([]byte("-----BEGIN CERTIFICATE-----\nhello\n"), certificatePEM(root)...)),
		"text before":           serve(append([]byte("hello\n"), certificatePEM(root)...)),
		"text after":            serve(append(certificatePEM(root), "hello"...)),
		"PEM headers":           serve(headers),
		"another kind of block": serve(pem.EncodeToMemory(&pem.Block{Type: "TRUSTED CERTIFICATE", Bytes: root.cert.Raw})),
		"no authority":          serve(certificatePEM(noAuthority)),
		"not signed by itself":  serve(certificatePEM(signedByOther)),
		"expired":               serve(certificatePEM(newCertificate(t, expired, nil))),
		"not valid yet":         serve(certificatePEM(newCertificate(t, early, nil))),
		"more than 64 KiB":      serve(append(certificatePEM(root), []byte(strings.Repeat(" ", 64<<10))...)),
	} {
		t.Run(name, func(t *testing.T) {
			server := startOwnServer(t, root, nil, answer)
			_, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url})
			if !errors.Is(err, api.ErrNoAuthority) {
				t.Errorf("err = %v, want ErrNoAuthority", err)
			}
		})
	}
}

func TestFetchAuthorityStopsAtTheTimeLimit(t *testing.T) {
	release := make(chan struct{})
	server := startOwnServer(t, newAuthority(t, "root"), nil, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-release
	})
	t.Cleanup(func() { close(release) })

	start := time.Now()
	_, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url, Timeout: 200 * time.Millisecond})
	if err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

func TestFetchAuthorityHonoursCancellation(t *testing.T) {
	server := startOwnServer(t, newAuthority(t, "root"), nil, serve(nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := api.FetchAuthority(ctx, api.Endpoint{URL: server.url}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestFetchAuthorityNeedsHTTPS(t *testing.T) {
	root := newAuthority(t, "root")
	plain := httptest.NewServer(serve(certificatePEM(root)))
	t.Cleanup(plain.Close)
	if _, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: plain.URL}); !errors.Is(err, api.ErrNoAuthority) {
		t.Fatalf("err = %v, want ErrNoAuthority", err)
	}
}

// Somebody in between, such as a proxy that opens the encryption, has another
// authority than the one the server hands out: the CLI stops.
func TestFetchAuthorityRefusesOneTheServerDoesNotUse(t *testing.T) {
	root := newAuthority(t, "root")
	server := startOwnServer(t, root, nil, serve(certificatePEM(newAuthority(t, "the server's"))))

	_, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url})
	if err == nil || errors.Is(err, api.ErrNoAuthority) || !strings.Contains(err.Error(), "does not lead to the authority") {
		t.Fatalf("err = %v", err)
	}
	if clierr.ExitCode(err) != clierr.ExitUnavailable {
		t.Errorf("exit code = %d", clierr.ExitCode(err))
	}
}

func TestFetchAuthorityRefusesACertificateForAnotherAddress(t *testing.T) {
	root := newAuthority(t, "root")
	server := startOwnServer(t, root, &x509.Certificate{DNSNames: []string{"other.lan"}}, serve(certificatePEM(root)))

	_, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url})
	if err == nil || errors.Is(err, api.ErrNoAuthority) {
		t.Fatalf("err = %v", err)
	}
}

func TestOnlyAnUnknownAuthorityLeadsToTheQuestion(t *testing.T) {
	root := newAuthority(t, "root")
	for name, tc := range map[string]struct {
		leaf *x509.Certificate
		want bool
	}{
		"unknown authority": {nil, true},
		"wrong name":        {&x509.Certificate{DNSNames: []string{"other.lan"}}, false},
		"expired": {&x509.Certificate{
			IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
			NotBefore:   time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-24 * time.Hour),
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			server := startOwnServer(t, root, tc.leaf, serve(nil))
			err := api.Ping(context.Background(), api.Endpoint{URL: server.url})
			if err == nil {
				t.Fatal("the certificate was accepted")
			}
			if !strings.Contains(err.Error(), "is not trusted") {
				t.Errorf("err = %v, want it named a certificate that is not trusted", err)
			}
			if got := api.UnknownAuthority(server.url, err); got != tc.want {
				t.Errorf("UnknownAuthority = %t, want %t (%v)", got, tc.want, err)
			}
		})
	}
	if api.UnknownAuthority("https://127.0.0.1:1", errors.New("connection refused")) {
		t.Error("another failure counts as an unknown authority")
	}
}

// A name and password in the address are sent on neither connection.
func TestFetchAuthoritySendsNoPasswordOfTheAddress(t *testing.T) {
	root := newAuthority(t, "root")
	server := startOwnServer(t, root, nil, serve(certificatePEM(root)))
	withUser, err := url.Parse(server.url)
	if err != nil {
		t.Fatal(err)
	}
	withUser.User = url.UserPassword("admin", "secret")

	if _, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: withUser.String()}); err != nil {
		t.Fatal(err)
	}
	for _, request := range server.seen() {
		if request.Header.Get("Authorization") != "" {
			t.Errorf("%s carries the password of the address", request.URL.Path)
		}
	}
}

// Go gives the connection to an https:// proxy the same TLS settings as the one
// to the server, so the proxy would not be checked either and would be sent its
// password. Nothing is sent to it at all.
func TestFetchAuthorityRefusesAnHTTPSProxy(t *testing.T) {
	var mu sync.Mutex
	asked := 0
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked++
	}))
	proxy.Config.ErrorLog = discardLog()
	proxy.StartTLS()
	t.Cleanup(proxy.Close)
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyURL.User = url.UserPassword("proxy-user", "proxy-secret")

	transport := http.DefaultTransport.(*http.Transport)
	original := transport.Proxy
	transport.Proxy = http.ProxyURL(proxyURL)
	t.Cleanup(func() { transport.Proxy = original })

	_, err = api.FetchAuthority(context.Background(), api.Endpoint{URL: "https://192.0.2.10"})
	if err == nil || !strings.Contains(err.Error(), "https:// proxy") || strings.Contains(err.Error(), "proxy-secret") {
		t.Fatalf("err = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if asked != 0 {
		t.Errorf("the proxy got %d requests", asked)
	}
}

// Both connections go through the proxy of the environment, as every request
// does.
func TestFetchAuthorityUsesTheProxy(t *testing.T) {
	root := newAuthority(t, "root")
	server := startOwnServer(t, root, nil, serve(certificatePEM(root)))

	var mu sync.Mutex
	connects := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		connects++
		mu.Unlock()
		upstream, err := net.Dial("tcp", r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			_ = upstream.Close()
			return
		}
		_, _ = client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		go func() { _, _ = io.Copy(upstream, client); _ = upstream.Close() }()
		_, _ = io.Copy(client, upstream)
		_ = client.Close()
	}))
	t.Cleanup(proxy.Close)
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}

	// ProxyFromEnvironment reads the environment once and leaves 127.0.0.1
	// out, so the test sets the default transport's choice itself.
	transport := http.DefaultTransport.(*http.Transport)
	original := transport.Proxy
	transport.Proxy = http.ProxyURL(proxyURL)
	t.Cleanup(func() { transport.Proxy = original })

	if _, err := api.FetchAuthority(context.Background(), api.Endpoint{URL: server.url}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if connects != 2 {
		t.Errorf("%d connections through the proxy, want 2", connects)
	}
}

func discardLog() *log.Logger { return log.New(io.Discard, "", 0) }
