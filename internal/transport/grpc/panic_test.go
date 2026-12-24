package grpc_test

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc/codes"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	grpctransport "github.com/machinarchy/machinarchy/internal/transport/grpc"
)

const panicText = "text-from-the-message"

func (s *store) panicNext(value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.panicWith = value
}

// panics returns the panic counter by method.
func panics(t *testing.T, registry *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, f := range families {
		if f.GetName() != "machinarchy_agent_gateway_grpc_panics_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != 1 || m.GetLabel()[0].GetName() != "method" {
				t.Fatalf("labels = %v", m.GetLabel())
			}
			out[m.GetLabel()[0].GetValue()] = m.GetCounter().GetValue()
		}
	}
	return out
}

func panicEnv(t *testing.T) (*env, *prometheus.Registry) {
	t.Helper()
	registry := prometheus.NewRegistry()
	return newEnv(t, func(c *grpctransport.Config) { c.Registerer = registry }), registry
}

// checkPanic checks that the panic was counted for method alone, and logged
// with its stack but without its text.
func (e *env) checkPanic(registry *prometheus.Registry, method string) {
	e.t.Helper()
	if got := panics(e.t, registry); len(got) != 1 || got[method] != 1 {
		e.t.Errorf("panics = %v, want one of %s", got, method)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "agent call panicked") || !strings.Contains(logs, "method="+method) || !strings.Contains(logs, "GetAgent") {
		e.t.Errorf("the panic is not logged with its method and stack:\n%s", logs)
	}
	if strings.Contains(logs, panicText) {
		e.t.Error("the log holds the text of the panic")
	}
}

func TestAPanicEndsOnlyTheUnaryCall(t *testing.T) {
	e, registry := panicEnv(t)
	a := e.mustRegister(2, "web-01")
	raw, err := agentv1.Seal(a.key, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "renew-1", AgentID: a.id, LeaseID: a.leaseID, AgentVersion: "1.0.0", SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	e.store.panicNext(panicText)
	_, err = e.unary("Renew", raw)
	if code(err) != codes.Internal || strings.Contains(err.Error(), panicText) {
		t.Fatalf("a call that panics: %v", err)
	}
	if _, err := e.unary("Renew", raw); err != nil {
		t.Fatalf("the next call: %v", err)
	}
	e.checkPanic(registry, "Renew")
}

func TestAPanicEndsOnlyTheStream(t *testing.T) {
	e, registry := panicEnv(t)
	a := e.mustRegister(2, "web-01")
	e.store.panicNext(panicText)
	stream, _ := e.mustOpen(a)
	if _, err := recv(t, stream, 3*time.Second); code(err) != codes.Internal || strings.Contains(err.Error(), panicText) {
		t.Fatalf("a stream that panics: %v", err)
	}
	e.checkPanic(registry, "Commands")
	stream, _ = e.mustOpen(a)
	id := e.publish(a.id, "op-0000000001")
	if cmd, err := recv(t, stream, 3*time.Second); err != nil || cmd.CommandID != id {
		t.Fatalf("the next stream: %+v, %v", cmd, err)
	}
}

// The process lives on, so a claimed command must go back to the queue: its
// claim would otherwise hold back the agent's queue until it lapses.
func TestAPanicReturnsTheCommandToTheQueue(t *testing.T) {
	for name, arrange := range map[string]func(*env, *agent) string{
		"while it is prepared": func(e *env, a *agent) string {
			e.rows.mu.Lock()
			e.rows.panicOnce = true
			e.rows.mu.Unlock()
			return e.publish(a.id, "op-0000000001")
		},
		"while it waits for the acknowledgement": func(e *env, a *agent) string {
			return e.publish(a.id, "op-0000000001")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, registry := panicEnv(t)
			a := e.mustRegister(2, "web-01")
			stream, _ := e.mustOpen(a)
			id := arrange(e, a)
			_, err := recv(t, stream, 3*time.Second)
			if err == nil { // sent: the next look at the lease panics
				e.store.panicNext(panicText)
				_, err = recv(t, stream, 3*time.Second)
			}
			if code(err) != codes.Internal {
				t.Fatalf("a stream that panics: %v", err)
			}
			stream, _ = e.mustOpen(a)
			if cmd, err := recv(t, stream, 3*time.Second); err != nil || cmd.CommandID != id {
				t.Fatalf("the command was not sent again: %+v, %v", cmd, err)
			}
			if got := panics(t, registry); got["Commands"] != 1 {
				t.Errorf("panics = %v", got)
			}
		})
	}
}
