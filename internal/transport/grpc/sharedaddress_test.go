package grpc_test

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	grpctransport "github.com/machinarchy/machinarchy/internal/transport/grpc"
)

// Every test client has the address 127.0.0.1, as agents behind one NAT do.

// flood sends junk calls over connections of its own until the test ends, and
// returns once the address has spent its limit.
func (e *env) flood(method string, payload []byte) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	limited := make(chan struct{})
	var once sync.Once
	var wg sync.WaitGroup
	for range 4 {
		junk := e.redial()
		wg.Go(func() {
			for ctx.Err() == nil {
				err := junk.conn.Invoke(ctx, "/"+grpctransport.ServiceName+"/"+method, grpctransport.NewFrame(payload), grpctransport.NewFrame(nil))
				if code(err) == codes.ResourceExhausted {
					once.Do(func() { close(limited) })
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	e.t.Cleanup(func() { cancel(); wg.Wait() })
	select {
	case <-limited:
	case <-time.After(10 * time.Second):
		e.t.Fatal("the flood was never refused")
	}
}

func TestJunkFromASharedAddressDoesNotBlockItsAgents(t *testing.T) {
	junkToken := func(e *env) []byte {
		key := seedKey(9)
		raw, err := agentv1.Seal(key, agentv1.KindRegisterRequest, &agentv1.RegisterRequest{ProtocolVersion: agentv1.ProtocolVersion,
			RequestID: "req-junk", EnrollmentToken: "guessed-enrollment-token-0123456789abcdef", AgentPublicKey: key.Public().(ed25519.PublicKey),
			Hostname: "web-09", AgentVersion: "1.0.0", OS: "linux", Architecture: "amd64",
			Capabilities: []string{agentv1.CapabilityRuntimeInfo}, SentAt: time.Now().UTC()})
		if err != nil {
			e.t.Fatal(err)
		}
		return raw
	}
	for name, junk := range map[string]struct {
		method  string
		payload func(*env) []byte
	}{
		"calls without an identity": {"Renew", func(*env) []byte { return []byte("x") }},
		"guessed enrolment tokens":  {"Register", junkToken},
		"an unknown method":         {"Nothing", func(*env) []byte { return []byte("x") }},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, nil)
			a := e.mustRegister(2, "web-01")
			e.flood(junk.method, junk.payload(e))

			for i := range 30 {
				if _, err := e.unary("Renew", renewRequest(t, a)); err != nil {
					t.Fatalf("renewal %d: %v", i, err)
				}
			}
			// An agent that comes back, and one that enrols, pass as well.
			again := e.redial()
			if _, err := again.unary("SendResult", a.result(a.id, "op-0000000001", a.key)); err != nil {
				t.Fatalf("a result over a new connection: %v", err)
			}
			b := e.redial().mustRegister(3, "web-02")
			stream, _ := again.mustOpen(b)
			id := e.publish(b.id, "op-0000000002")
			if cmd, err := recv(t, stream, 3*time.Second); err != nil || cmd.CommandID != id {
				t.Fatalf("command = %+v, %v", cmd, err)
			}
		})
	}
}

// A proxy that ends the agents' connections and calls over one of its own
// hides them from the service, so junk through it does count against them.
func TestJunkOnTheSameConnectionCountsAgainstIt(t *testing.T) {
	e := newEnv(t, func(c *grpctransport.Config) { c.CallsPerSecond, c.CallBurst = 0.001, 2 })
	a := e.mustRegister(2, "web-01")
	eventually(t, "the connection to be refused", func() bool {
		_, err := e.unary("Renew", []byte("x"))
		return code(err) == codes.ResourceExhausted
	})
	if _, err := e.unary("Renew", renewRequest(t, a)); code(err) != codes.ResourceExhausted {
		t.Fatalf("a call over the spent connection: %v", err)
	}
	if _, err := e.redial().unary("Renew", renewRequest(t, a)); err != nil {
		t.Fatalf("a call over a new connection: %v", err)
	}
}

func TestEachAgentHasItsOwnLimit(t *testing.T) {
	e := newEnv(t, func(c *grpctransport.Config) { c.CallsPerSecond, c.CallBurst = 0.001, 3 })
	a, b := e.mustRegister(2, "web-01"), e.mustRegister(3, "web-02")
	calls := map[string]func(*env, *agent) error{
		"Renew": func(e *env, a *agent) error {
			reply, err := e.unary("Renew", renewRequest(t, a))
			if err != nil {
				return err
			}
			var renewed agentv1.RenewResponse
			if err := agentv1.Open(e.signer.Public().(ed25519.PublicKey), agentv1.KindRenewResponse, reply, agentv1.MaxControlMessageBytes, &renewed); err != nil {
				return err
			}
			a.leaseID = renewed.Lease.LeaseID
			return nil
		},
		"Commands": func(e *env, a *agent) error {
			stream, cancel, err := e.open(a, a.leaseID, time.Now())
			if err != nil {
				return err
			}
			defer cancel()
			if _, err := recv(t, stream, 200*time.Millisecond); code(err) == codes.ResourceExhausted {
				return err
			}
			return nil
		},
	}
	for _, method := range []string{"Renew", "Commands"} {
		for i := range 3 {
			if err := calls[method](e, a); err != nil {
				t.Fatalf("%s %d within the limit: %v", method, i, err)
			}
		}
		if err := calls[method](e, a); code(err) != codes.ResourceExhausted {
			t.Errorf("%s over the agent's limit: %v", method, err)
		}
		if err := calls[method](e, b); err != nil {
			t.Errorf("%s of another agent at the address: %v", method, err)
		}
	}
}

// 500 agents behind one address renew about 33 times a second at the default
// heartbeat, and all at once when they come back together.
func TestAFleetBehindOneAddressReconnectsAtOnce(t *testing.T) {
	const fleet = 500
	server, _ := limitsEnv(t, func(*grpctransport.Config) {})
	agents, conns := make([]*agent, fleet), make([]*env, fleet)
	for i := range fleet {
		seed := make([]byte, ed25519.SeedSize)
		binary.BigEndian.PutUint32(seed, uint32(i)+1000) // #nosec G115 -- a small index
		agents[i] = &agent{key: ed25519.NewKeyFromSeed(seed), hostname: fmt.Sprintf("web-%03d", i)}
		conns[i] = server.dial(agents[i].key)
	}
	// together runs call for every agent at the same moment.
	together := func(what string, call func(i int) error) {
		t.Helper()
		start, failed := make(chan struct{}), make([]error, fleet)
		var wg sync.WaitGroup
		for i := range fleet {
			wg.Go(func() {
				<-start
				failed[i] = call(i)
			})
		}
		close(start)
		wg.Wait()
		if err := errors.Join(failed...); err != nil {
			first, _, _ := strings.Cut(err.Error(), "\n")
			t.Fatalf("%s: %d of %d failed, first: %s", what, strings.Count(err.Error(), "\n")+1, fleet, first)
		}
	}
	invoke := func(i int, method string, payload []byte) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out := grpctransport.NewFrame(nil)
		err := conns[i].conn.Invoke(ctx, "/"+grpctransport.ServiceName+"/"+method, grpctransport.NewFrame(payload), out)
		return out.Bytes(), err
	}
	renew := func(i int) error {
		_, err := invoke(i, "Renew", renewRequest(t, agents[i]))
		return err
	}
	together("registrations", func(i int) error {
		a := agents[i]
		raw, err := agentv1.Seal(a.key, agentv1.KindRegisterRequest, &agentv1.RegisterRequest{ProtocolVersion: agentv1.ProtocolVersion,
			RequestID: "req-" + a.hostname, EnrollmentToken: sharedToken, AgentPublicKey: a.key.Public().(ed25519.PublicKey),
			Hostname: a.hostname, AgentVersion: "1.0.0", OS: "linux", Architecture: "amd64",
			Capabilities: []string{agentv1.CapabilityRuntimeInfo}, SentAt: time.Now().UTC()})
		if err != nil {
			return err
		}
		reply, err := invoke(i, "Register", raw)
		if err != nil {
			return err
		}
		var response agentv1.RegisterResponse
		if err := agentv1.Open(server.signer.Public().(ed25519.PublicKey), agentv1.KindRegisterResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil {
			return err
		}
		if response.Error != nil {
			return errors.New(string(response.Error.Code))
		}
		a.id, a.leaseID = response.AgentID, response.Lease.LeaseID
		return nil
	})
	together("renewals over open connections", renew)
	for i := range fleet {
		_ = conns[i].conn.Close()
		conns[i] = server.dial(agents[i].key)
	}
	together("renewals over new connections", renew)
}
