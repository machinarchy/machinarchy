package http

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
	custommw "github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// ask sends the request for a packed agent and reads nothing.
func ask(t testing.TB, server *httptest.Server, from string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.(*net.TCPConn).SetReadBuffer(4096); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "GET /install/%s HTTP/1.1\r\nHost: x\r\nX-Forwarded-For: %s\r\nConnection: close\r\n\r\n", packedAgent, from); err != nil {
		t.Fatal(err)
	}
	return conn
}

// S1 of the security review: two networks hold every place and the whole queue
// with downloads that take nothing, and a third one still gets the agent.
func TestAFewNetworksCannotKeepTheOthersOut(t *testing.T) {
	for name, from := range map[string]func(network, machine int) string{
		"IPv4": func(network, _ int) string { return fmt.Sprintf("192.0.2.%d", network) },
		// Whoever has a /48 has 65536 networks of the size of one machine's.
		"IPv6 of two /48": func(network, machine int) string { return fmt.Sprintf("2001:db8:%d:%d::1", network, machine) },
	} {
		t.Run(name, func(t *testing.T) {
			limits := testLimits()
			limits.Waiting, limits.Step = 8, time.Second
			server, data := installServer(t, 16<<20, limits, manyRequests)
			for machine := range 12 {
				for network := 1; network <= 2; network++ {
					ask(t, server, from(network, machine))
				}
			}
			time.Sleep(300 * time.Millisecond)
			response, body := fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"X-Forwarded-For": "198.51.100.1"})
			if response.StatusCode != nethttp.StatusOK || !bytes.Equal(body, data) {
				t.Errorf("a machine of another network: %d, %d bytes", response.StatusCode, len(body))
			}
		})
	}
}

// One machine that asks for the script again and again does not use up the
// packed agents of the others at its address.
func TestTheScriptHasRequestsOfItsOwn(t *testing.T) {
	server, _ := installServer(t, 10, testLimits(), custommw.Config{RequestsPerSec: 0.01, Burst: 3})
	from := map[string]string{"X-Forwarded-For": "192.0.2.1"}
	for range 5 {
		fetch(t, server.URL+"/install/agent.sh", from)
	}
	if response, _ := fetch(t, server.URL+"/install/"+packedAgent, from); response.StatusCode != nethttp.StatusOK {
		t.Errorf("the packed agent: %d", response.StatusCode)
	}
}

// attack is one row of the security review: networks that open connections each
// and take almost nothing, which come back as soon as one of them ends.
type attack struct {
	name                 string
	networks, everyOne   int
	from                 func(network, connection int) string
	bytesPerSecond       int
	honestInstallsWithin time.Duration // 0 only measures
}

// TestInstallUnderAttack runs the attacks of the security review against the
// real limits. It opens thousands of connections and takes minutes.
//
//	MACHINARCHY_INSTALL_ATTACK=1 go test -v -timeout 30m -run InstallUnderAttack ./internal/transport/http/
func TestInstallUnderAttack(t *testing.T) {
	if os.Getenv("MACHINARCHY_INSTALL_ATTACK") == "" {
		t.Skip("set MACHINARCHY_INSTALL_ATTACK=1")
	}
	v4 := func(network, _ int) string { return fmt.Sprintf("10.9.%d.%d", network/250, network%250+1) }
	slash64 := func(network, _ int) string { return fmt.Sprintf("2001:db8:7:%x::1", network) }
	for _, a := range []attack{
		{"4 addresses, 600 connections each, stalled", 4, 600, v4, 0, 90 * time.Second},
		{"40 IPv6 /64 of one /56, 64 each, stalled", 40, 64, slash64, 0, 90 * time.Second},
		{"20 IPv6 /64, 64 each, stalled", 20, 64, slash64, 0, 90 * time.Second},
		{"40 addresses, 64 each, stalled", 40, 64, v4, 0, 90 * time.Second},
		{"40 addresses, 64 each, 8 KiB/s", 40, 64, v4, 8 << 10, 90 * time.Second},
		{"40 addresses, 64 each, 40 KiB/s", 40, 64, v4, 40 << 10, 5 * time.Minute},
		{"600 addresses, 4 each, stalled", 600, 4, v4, 0, 5 * time.Minute},
		{"1500 addresses, 2 each, stalled", 1500, 2, v4, 0, 5 * time.Minute},
		// Here the limits end: more networks than places and queue together.
		{"3000 addresses, one each, stalled", 3000, 1, v4, 0, 0},
	} {
		t.Run(a.name, func(t *testing.T) { underAttack(t, a) })
	}
}

func underAttack(t *testing.T, a attack) {
	server, data := installServer(t, 5_300_000, agentinstall.DefaultLimits, archiveRequests)
	stop := make(chan struct{})
	var attackers sync.WaitGroup
	var opened atomic.Int64
	defer attackers.Wait()
	defer close(stop)
	for connection := range a.everyOne {
		for network := range a.networks {
			attackers.Go(func() {
				for {
					opened.Add(1)
					takeSlowly(server.Listener.Addr().String(), a.from(network, connection), a.bytesPerSecond, stop)
					select {
					case <-stop:
						return
					case <-time.After(200 * time.Millisecond):
					}
				}
			})
		}
	}
	time.Sleep(5 * time.Second)
	for machine := range 4 {
		time.Sleep(time.Duration(machine) * 5 * time.Second)
		start := time.Now()
		got, tries, answers := installAsTheScript(server.URL+"/install/"+packedAgent, fmt.Sprintf("198.51.100.%d", machine+1))
		took := time.Since(start)
		t.Logf("machine %d: %d bytes in %s, tries %d, answers %v; %d connections of the attacker so far", machine+1, len(got), took.Round(time.Millisecond), tries, answers, opened.Load())
		if a.honestInstallsWithin > 0 && (!bytes.Equal(got, data) || took > a.honestInstallsWithin) {
			t.Errorf("machine %d did not get the agent within %s", machine+1, a.honestInstallsWithin)
		}
	}
	start := time.Now()
	fetch(t, server.URL+"/page", nil)
	t.Logf("a page took %s", time.Since(start).Round(time.Millisecond))
}

func takeSlowly(address, from string, bytesPerSecond int, stop <-chan struct{}) {
	conn, err := net.Dial("tcp", address)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(4096)
	_, _ = fmt.Fprintf(conn, "GET /install/%s HTTP/1.1\r\nHost: x\r\nX-Forwarded-For: %s\r\nConnection: close\r\n\r\n", packedAgent, from)
	piece := make([]byte, max(bytesPerSecond, 1))
	// The bytes in the buffers hide that the server has ended a slow one, so the
	// attacker, who knows the limits, comes back by the clock.
	over := make(<-chan time.Time)
	if bytesPerSecond < agentinstall.DefaultLimits.Slowest {
		over = time.After(agentinstall.DefaultLimits.Step + time.Second)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-over:
			return
		case <-tick.C:
		}
		_ = conn.SetReadDeadline(time.Now().Add(900 * time.Millisecond))
		if bytesPerSecond == 0 {
			// One byte, so that a connection the server ended is noticed.
			piece = piece[:1]
		}
		if _, err := io.ReadFull(conn, piece); err != nil {
			var timeout net.Error
			if !errors.As(err, &timeout) || !timeout.Timeout() {
				return
			}
		}
	}
}

// installAsTheScript fetches url as install.sh does: five tries, each from where
// the one before stopped, with a pause of two seconds.
func installAsTheScript(url, from string) (got []byte, tries int, answers []int) {
	for tries = 1; tries <= 5; tries++ {
		request, err := nethttp.NewRequest(nethttp.MethodGet, url, nil)
		if err != nil {
			return got, tries, answers
		}
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(got)))
		request.Header.Set("X-Forwarded-For", from)
		if response, err := nethttp.DefaultClient.Do(request); err == nil {
			answers = append(answers, response.StatusCode)
			piece, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if response.StatusCode == nethttp.StatusPartialContent {
				if got = append(got, piece...); err == nil {
					return got, tries, answers
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
	return got, tries, answers
}

// A download below the lowest speed is cut off when others wait, and only then.
func TestASlowDownloadMakesRoom(t *testing.T) {
	limits := testLimits()
	limits.AtOnce, limits.AtOnceFrom, limits.Slowest, limits.SlowFor = 1, 1, 64<<20, 300*time.Millisecond
	server, data := installServer(t, 16<<20, limits, manyRequests)
	read := func(conn net.Conn, n int) error {
		time.Sleep(400 * time.Millisecond)
		_, err := io.ReadFull(conn, make([]byte, n))
		return err
	}
	slow := slowDownload(t, server, "192.0.2.1")
	if err := read(slow, 8<<20); err != nil {
		t.Fatalf("cut off although nobody waits: %v", err)
	}
	done := make(chan int, 1)
	go func() {
		_, body := fetch(t, server.URL+"/install/"+packedAgent, map[string]string{"X-Forwarded-For": "198.51.100.1"})
		done <- len(body)
	}()
	if err := read(slow, 7<<20); err == nil {
		t.Error("a slow download goes on while another waits")
	}
	if n := <-done; n != len(data) {
		t.Errorf("the one that waited got %d bytes", n)
	}
}
