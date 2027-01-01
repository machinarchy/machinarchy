package http

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	custommw "github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

const packedAgent = "machinarchy-agent_v0.16.0_linux_amd64.tar.gz"

// installServer serves the install routes and a small page behind the time
// limits of a real listener, shortened.
func installServer(t testing.TB, size int, limits agentinstall.Limits, requests custommw.Config) (*httptest.Server, []byte) {
	t.Helper()
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	installer, err := agentinstall.New(agentinstall.Release{
		Script: []byte("#!/bin/bash\nreadonly SERVER_BASE=\"@SERVER_BASE@\"\nreadonly SERVER_SUMS=\"@SERVER_SUMS@\"\n" +
			"readonly SERVER_AGENT_URL=\"@SERVER_AGENT_URL@\"\nreadonly SERVER_KEYS=\"@SERVER_KEYS@\"\n"),
		Archives: []agentinstall.Archive{{Name: packedAgent, SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data}},
	}, agentinstall.Config{AnyHost: true, AgentURL: func(string) string { return "https://ops.example.com:9443" },
		Keys: func() []string {
			return []string{base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))}
		}})
	if err != nil {
		t.Fatal(err)
	}
	requests.Network = agentinstall.Network
	scripts, archives := installLimiter(t, requests), installLimiter(t, requests)
	e := echo.New()
	e.HTTPErrorHandler = httperr.Handler
	e.IPExtractor = echo.ExtractIPFromXFFHeader() // so that a test can be many machines
	e.Use(custommw.Logging())
	(&agentInstall{installer: installer, limits: limits, gate: agentinstall.NewGate(limits)}).register(e, scripts, archives)
	e.GET("/page", func(c echo.Context) error { return c.String(nethttp.StatusOK, "page") })
	server := httptest.NewUnstartedServer(otelhttp.NewHandler(e, "test"))
	server.Config.ReadTimeout, server.Config.WriteTimeout = 300*time.Millisecond, 400*time.Millisecond
	if limits == agentinstall.DefaultLimits { // the measurement, with the times of NewServer
		server.Config.ReadTimeout, server.Config.WriteTimeout = 15*time.Second, WriteTimeoutFor(bootconfig.DefaultHTTPRequestTimeout)
	}
	server.Start()
	t.Cleanup(server.Close)
	return server, data
}

func installLimiter(t testing.TB, requests custommw.Config) *custommw.RateLimiter {
	t.Helper()
	limiter, err := custommw.NewRateLimiter(requests)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limiter.Stop)
	return limiter
}

func testLimits() agentinstall.Limits {
	return agentinstall.Limits{AtOnce: 4, AtOnceFrom: 2, Waiting: 100, WaitingFrom: 50, Wait: 5 * time.Second, Step: 5 * time.Second, Whole: 20 * time.Second}
}

var manyRequests = custommw.Config{RequestsPerSec: 1000, Burst: 1000}

// answered is an answer whose body was read.
type answered struct {
	StatusCode int
	Header     nethttp.Header
}

func fetch(t testing.TB, url string, header map[string]string) (answered, []byte) {
	t.Helper()
	request, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range header {
		request.Header.Set(name, value)
	}
	client := &nethttp.Client{Transport: &nethttp.Transport{DisableCompression: true, DisableKeepAlives: true},
		CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return answered{response.StatusCode, response.Header}, body
}

func TestInstallRoutes(t *testing.T) {
	server, data := installServer(t, 100_000, testLimits(), manyRequests)
	// A client that offers compression gets the packed bytes all the same.
	response, body := fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"Accept-Encoding": "gzip, br, zstd"})
	if response.StatusCode != nethttp.StatusOK || !bytes.Equal(body, data) || response.Header.Get("Content-Encoding") != "" ||
		!strings.Contains(response.Header.Get("Cache-Control"), "no-transform") {
		t.Errorf("archive: %d, %d bytes, %v", response.StatusCode, len(body), response.Header)
	}
	response, body = fetch(t, server.URL+"/install/agent.sh", map[string]string{"Accept-Encoding": "gzip"})
	if response.StatusCode != nethttp.StatusOK || response.Header.Get("Content-Encoding") != "" ||
		!strings.Contains(string(body), "\nreadonly SERVER_BASE=\""+server.URL+"\"\n") || strings.Contains(string(body), "@SERVER") {
		t.Errorf("script: %d %v\n%s", response.StatusCode, response.Header, body)
	}
	// A download that broke off goes on where it stopped.
	response, body = fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"Range": "bytes=60000-"})
	if response.StatusCode != nethttp.StatusPartialContent || !bytes.Equal(body, data[60000:]) {
		t.Errorf("range: %d, %d bytes", response.StatusCode, len(body))
	}
	for _, path := range []string{"/install", "/install/", "/install/other", "/install/ca.crt", "/install/..%2f..%2fetc%2fpasswd", "/install/AGENT.SH",
		"/install/machinarchy-agent_v0.16.0_linux_mips.tar.gz", "/install/" + packedAgent + "/", "/install/agent.sh/x", "/install//agent.sh"} {
		if response, _ := fetch(t, server.URL+path, nil); response.StatusCode != nethttp.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, response.StatusCode)
		}
	}
}

func TestInstallRoutesAreOffWithoutAgents(t *testing.T) {
	limiter := installLimiter(t, manyRequests)
	e := echo.New()
	e.HTTPErrorHandler = httperr.Handler
	(&agentInstall{}).register(e, limiter, limiter)
	for _, path := range []string{"/install/agent.sh", "/install/" + packedAgent} {
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequest(nethttp.MethodGet, path, nil))
		if recorder.Code != nethttp.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, recorder.Code)
		}
	}
}

// slowDownload opens a download and reads nothing more until the test does.
func slowDownload(t *testing.T, server *httptest.Server, from string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// Small, so that most of the file stays with the server, but not smaller: with
	// 4 KiB Linux sends a few bytes at a time, and the client is slow even while
	// it reads.
	if err := conn.(*net.TCPConn).SetReadBuffer(64 << 10); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "GET /install/%s HTTP/1.1\r\nHost: x\r\nX-Forwarded-For: %s\r\nConnection: close\r\n\r\n", packedAgent, from); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// The time limit of normal answers is too short for 5 MB on a slow line, and
// one that takes nothing at all is ended.
func TestADownloadHasItsOwnTimeLimit(t *testing.T) {
	limits := testLimits()
	limits.Step = time.Second
	server, data := installServer(t, 16<<20, limits, manyRequests)
	conn := slowDownload(t, server, "192.0.2.1")
	got := 100
	piece := make([]byte, 1<<20)
	for range 8 { // past the listener's 400 ms
		time.Sleep(150 * time.Millisecond)
		n, err := io.ReadFull(conn, piece)
		got += n
		if err != nil {
			t.Fatalf("ended after %d bytes: %v", got, err)
		}
	}
	rest, err := io.Copy(io.Discard, conn)
	if err != nil || got+int(rest) < len(data) {
		t.Fatalf("got %d of %d bytes: %v", got+int(rest), len(data), err)
	}

	stuck := slowDownload(t, server, "192.0.2.2")
	time.Sleep(2500 * time.Millisecond)
	if rest, _ := io.Copy(io.Discard, stuck); int(rest) >= len(data)-100 {
		t.Errorf("a client that took nothing for longer than the limit still got all %d bytes", rest)
	}
}

func TestDownloadsWaitForTheirTurn(t *testing.T) {
	limits := testLimits()
	server, data := installServer(t, 16<<20, limits, manyRequests)
	first, second := slowDownload(t, server, "192.0.2.1"), slowDownload(t, server, "192.0.2.1")
	// The third from the same network waits, past the listener's limits.
	done := make(chan int, 1)
	go func() {
		_, body := fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"X-Forwarded-For": "192.0.2.1"})
		done <- len(body)
	}()
	select {
	case n := <-done:
		t.Fatalf("a third download of one network ran at once: %d bytes", n)
	case <-time.After(700 * time.Millisecond):
	}
	// Another network does not wait for them, and neither do pages.
	if response, body := fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"X-Forwarded-For": "198.51.100.1"}); response.StatusCode != nethttp.StatusOK || len(body) != len(data) {
		t.Errorf("another network: %d, %d bytes", response.StatusCode, len(body))
	}
	if response, _ := fetch(t, server.URL+"/page", nil); response.StatusCode != nethttp.StatusOK {
		t.Errorf("page: %d", response.StatusCode)
	}
	_ = first.Close()
	select {
	case n := <-done:
		if n != len(data) {
			t.Errorf("the one that waited got %d bytes", n)
		}
	case <-time.After(10 * time.Second):
		t.Error("the one that waited never got its turn")
	}
	_ = second.Close()
}

func TestATurnThatNeverComesIsRefused(t *testing.T) {
	limits := testLimits()
	limits.Wait = 600 * time.Millisecond
	server, _ := installServer(t, 16<<20, limits, manyRequests)
	slowDownload(t, server, "192.0.2.1")
	slowDownload(t, server, "192.0.2.1")
	response, _ := fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"X-Forwarded-For": "192.0.2.1"})
	if response.StatusCode != nethttp.StatusServiceUnavailable || response.Header.Get("Retry-After") == "" {
		t.Errorf("%d %v, want 503 with Retry-After", response.StatusCode, response.Header)
	}
}

func TestInstallRequestsAreLimited(t *testing.T) {
	server, _ := installServer(t, 10, testLimits(), custommw.Config{RequestsPerSec: 0.01, Burst: 3})
	var got []int
	for range 4 {
		response, _ := fetch(t, server.URL+"/install/agent.sh", map[string]string{"X-Forwarded-For": "192.0.2.1"})
		got = append(got, response.StatusCode)
	}
	if fmt.Sprint(got) != "[200 200 200 429]" {
		t.Errorf("answers %v", got)
	}
	if response, _ := fetch(t, server.URL+"/install/agent.sh", map[string]string{"X-Forwarded-For": "198.51.100.1"}); response.StatusCode != nethttp.StatusOK {
		t.Errorf("another network: %d", response.StatusCode)
	}
}

// download fetches url as the installer does: up to five tries, each from where
// the one before stopped. A computer that is both sides of 1 GB runs out of
// network buffers, which breaks some of them off.
func download(url string) (got []byte, tries int, err error) {
	for tries = 1; tries <= 5; tries++ {
		var request *nethttp.Request
		if request, err = nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, url, nil); err != nil {
			return got, tries, err
		}
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(got)))
		var response *nethttp.Response
		if response, err = nethttp.DefaultClient.Do(request); err != nil {
			continue
		}
		var piece []byte
		piece, err = io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != nethttp.StatusPartialContent {
			err = fmt.Errorf("answer %d", response.StatusCode)
			continue
		}
		if got = append(got, piece...); err == nil {
			return got, tries, nil
		}
	}
	return got, tries, err
}

// TestTwoHundredMachines measures what roadmap 162.4 asks for: 200 machines
// behind one address fetch the agent at once while somebody uses the web UI.
//
//	MACHINARCHY_INSTALL_LOAD=1 go test -v -run TwoHundredMachines ./internal/transport/http/
func TestTwoHundredMachines(t *testing.T) {
	if os.Getenv("MACHINARCHY_INSTALL_LOAD") == "" {
		t.Skip("set MACHINARCHY_INSTALL_LOAD=1")
	}
	server, data := installServer(t, 5_300_000, agentinstall.DefaultLimits, archiveRequests)
	page := func() time.Duration {
		start := time.Now()
		if response, _ := fetch(t, server.URL+"/page", nil); response.StatusCode != nethttp.StatusOK {
			t.Errorf("page: %d", response.StatusCode)
		}
		return time.Since(start)
	}
	median := func(times []time.Duration) (time.Duration, time.Duration) {
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		return times[len(times)/2], times[len(times)-1]
	}
	var before, during []time.Duration
	for range 50 {
		before = append(before, page())
	}
	start := time.Now()
	var machines sync.WaitGroup
	var resumed atomic.Int64
	for range 200 {
		machines.Go(func() {
			got, tries, err := download(server.URL + "/install/" + packedAgent)
			resumed.Add(int64(tries - 1))
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("machine: %d bytes after %d tries: %v", len(got), tries, err)
			}
		})
	}
	done := make(chan struct{})
	go func() { machines.Wait(); close(done) }()
	for running := true; running; {
		during = append(during, page())
		select {
		case <-done:
			running = false
		case <-time.After(10 * time.Millisecond):
		}
	}
	took := time.Since(start)
	beforeMedian, beforeMax := median(before)
	duringMedian, duringMax := median(during)
	t.Logf("200 downloads of %d bytes in %s, %d of them broken off and gone on; a page before: median %s, slowest %s; meanwhile (%d): median %s, slowest %s",
		len(data), took, resumed.Load(), beforeMedian, beforeMax, len(during), duringMedian, duringMax)
	if duringMedian > time.Second {
		t.Errorf("a page takes %s while 200 machines install", duringMedian)
	}
}
