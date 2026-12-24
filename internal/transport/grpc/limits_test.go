package grpc_test

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc/codes"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	grpctransport "github.com/machinarchy/machinarchy/internal/transport/grpc"
)

// partial sends a gRPC length prefix of 512 KiB and all of the message but one
// byte, then waits for stop.
type partial struct {
	sent int
	stop <-chan struct{}
	full *atomic.Int64
}

func (p *partial) Read(b []byte) (int, error) {
	const total = 5 + agentv1.MaxResultMessageBytes - 1
	if p.sent >= total {
		if p.sent == total {
			p.full.Add(1)
			p.sent++
		}
		<-p.stop
		return 0, io.EOF
	}
	n := min(len(b), total-p.sent)
	clear(b[:n])
	if p.sent == 0 {
		copy(b, []byte{0, 0, 8, 0, 0})
	}
	p.sent += n
	return n, nil
}

type unfinished struct {
	full, ended atomic.Int64
	stop        chan struct{}
}

// sendUnfinished opens n calls of method that never complete their message.
func (e *env) sendUnfinished(method string, n int) *unfinished {
	e.t.Helper()
	client := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, MaxConnsPerHost: 4,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2"}}}} // #nosec G402 -- test server
	u := &unfinished{stop: make(chan struct{})}
	for range n {
		go func() {
			req, _ := http.NewRequest(http.MethodPost, "https://"+e.conn.Target()+"/"+grpctransport.ServiceName+"/"+method,
				&partial{stop: u.stop, full: &u.full})
			req.Header.Set("Content-Type", "application/grpc")
			req.Header.Set("TE", "trailers")
			if resp, err := client.Do(req); err == nil {
				_ = resp.Body.Close()
			}
			u.ended.Add(1)
		}()
	}
	e.t.Cleanup(func() { close(u.stop); client.CloseIdleConnections() })
	return u
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func heapMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

// limitsEnv serves TLS with a required client certificate, as production does.
func limitsEnv(t *testing.T, mutate func(*grpctransport.Config)) (*env, *env) {
	t.Helper()
	server := selfSigned(t, seedKey(200))
	e := newEnv(t, func(c *grpctransport.Config) {
		c.TLS = &tls.Config{Certificates: []tls.Certificate{server}, MinVersion: tls.VersionTLS13}
		c.RequireClientCert = true
		mutate(c)
	})
	return e, e.dial(seedKey(2))
}

func TestUnfinishedCallsEndAtTheDeadline(t *testing.T) {
	e, _ := limitsEnv(t, func(c *grpctransport.Config) { c.UnaryTimeout = time.Second })
	before := heapMB()
	const calls = 40
	u := e.sendUnfinished("Renew", calls)
	eventually(t, "the calls to end", func() bool { return u.ended.Load() == calls })
	// Without the deadline the messages stay held: 40 of them are over 20 MiB.
	eventually(t, "their memory", func() bool { return heapMB()-before < 10 })
}

func TestCallsWithoutIdentityAreBounded(t *testing.T) {
	registry := prometheus.NewRegistry()
	for _, method := range []string{"Renew", "Commands"} {
		t.Run(method, func(t *testing.T) {
			e, a := limitsEnv(t, func(c *grpctransport.Config) {
				c.MaxPending, c.MaxPendingPerAddress = 8, 4
				c.Registerer = registry
			})
			u := e.sendUnfinished(method, 12)
			eventually(t, "the excess calls to be refused", func() bool { return u.ended.Load() == 8 })
			if _, err := a.unary("Renew", []byte("x")); code(err) != codes.ResourceExhausted {
				t.Fatalf("a call over the limit: %v", err)
			}
		})
	}
	families, err := registry.Gather()
	if err != nil || len(families) != 1 || families[0].GetName() != "machinarchy_agent_gateway_grpc_refused_total" {
		t.Fatalf("refusal metric: %v %v", families, err)
	}
	for _, m := range families[0].GetMetric() {
		if len(m.GetLabel()) != 1 || m.GetLabel()[0].GetName() != "reason" || m.GetLabel()[0].GetValue() != "address_pending" {
			t.Errorf("labels = %v", m.GetLabel())
		}
	}
}

func TestAFinishedCallFreesItsPlace(t *testing.T) {
	_, a := limitsEnv(t, func(c *grpctransport.Config) { c.MaxPending, c.MaxPendingPerAddress = 1, 1 })
	for range 20 {
		eventually(t, "the place of the call before", func() bool {
			_, err := a.unary("Renew", []byte("x"))
			return code(err) != codes.ResourceExhausted
		})
	}
	// An authenticated Commands stream holds no place while it stays open.
	registered := a.mustRegister(2, "web-01")
	_, cancel, err := a.open(registered, registered.leaseID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	eventually(t, "a call beside the stream", func() bool {
		_, err := a.unary("Renew", renewRequest(t, registered))
		return err == nil
	})
}

// An agent that has proven who it is holds no place while its call is served,
// so its other calls, and those of agents beside it, are not refused.
func TestAVerifiedCallHoldsNoPlace(t *testing.T) {
	e, a := limitsEnv(t, func(c *grpctransport.Config) { c.MaxPending, c.MaxPendingPerAddress = 1, 1 })
	registered := a.mustRegister(2, "web-01")
	entered, leave := make(chan struct{}), make(chan struct{})
	e.gateway.SetResultHandler(func(context.Context, agentv1.Result) error {
		close(entered)
		<-leave
		return nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := a.unary("SendResult", registered.result(registered.id, "op-0000000001", registered.key))
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("the result was not served: %v", err)
	}
	_, err := a.unary("Renew", renewRequest(t, registered))
	close(leave)
	if err != nil {
		t.Errorf("a call beside a verified one: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStreamOutlivesTheUnaryTimeout(t *testing.T) {
	_, a := limitsEnv(t, func(c *grpctransport.Config) { c.UnaryTimeout = 200 * time.Millisecond })
	registered := a.mustRegister(2, "web-01")
	stream, cancel, err := a.open(registered, registered.leaseID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- stream.RecvMsg(grpctransport.NewFrame(nil)) }()
	select {
	case err := <-ended:
		t.Fatalf("the stream ended: %v", err)
	case <-time.After(time.Second):
	}
}

func TestFullSizeResultIsStillRead(t *testing.T) {
	_, a := limitsEnv(t, func(*grpctransport.Config) {})
	// Junk of the full size is read and judged, not refused by a limit.
	if _, err := a.unary("SendResult", make([]byte, agentv1.MaxResultMessageBytes)); code(err) != codes.Unauthenticated {
		t.Fatalf("full-size message: %v", err)
	}
	if _, err := a.unary("SendResult", make([]byte, agentv1.MaxResultMessageBytes+1)); code(err) != codes.ResourceExhausted {
		t.Fatalf("oversize message: %v", err)
	}
}

func TestConnectionsAreBounded(t *testing.T) {
	for name, limit := range map[string]func(*grpctransport.Config){
		"in total":    func(c *grpctransport.Config) { c.MaxConnections = 1 },
		"per address": func(c *grpctransport.Config) { c.MaxConnectionsPerAddress = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, limit)
			if _, err := e.unary("Renew", []byte("x")); code(err) == codes.Unavailable {
				t.Fatalf("the first connection: %v", err)
			}
			second := e.redial()
			if _, err := second.unary("Renew", []byte("x")); code(err) != codes.Unavailable {
				t.Fatalf("a connection over the limit: %v", err)
			}
			_ = e.conn.Close()
			eventually(t, "the place of the closed connection", func() bool {
				_, err := e.redial().unary("Renew", []byte("x"))
				return code(err) != codes.Unavailable
			})
		})
	}
}

// A call over the reading bound waits instead of being refused, and only its
// own address waits for it.
func TestMessagesAreReadAFewAtATime(t *testing.T) {
	e, a := limitsEnv(t, func(c *grpctransport.Config) {
		c.MaxReading, c.MaxReadingPerAddress = 2, 2
		c.UnaryTimeout = 2 * time.Second
	})
	registered := a.mustRegister(2, "web-01")
	before := heapMB()
	u := e.sendUnfinished("Renew", 40)
	eventually(t, "two messages", func() bool { return u.full.Load() == 2 })
	if held := heapMB() - before; held > 10 {
		t.Errorf("40 unfinished calls hold %.0f MiB", held)
	}
	eventually(t, "the calls to end", func() bool { return u.ended.Load() == 40 })
	if _, err := a.unary("Renew", renewRequest(t, registered)); err != nil {
		t.Fatalf("a renewal after them: %v", err)
	}
}
