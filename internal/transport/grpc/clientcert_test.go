package grpc_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	grpctransport "github.com/machinarchy/machinarchy/internal/transport/grpc"
)

// selfSigned is a throwaway certificate for key, expired on purpose: only the
// key is compared.
func selfSigned(t *testing.T, key ed25519.PrivateKey) tls.Certificate {
	t.Helper()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Unix(0, 0), NotAfter: time.Unix(60, 0)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func tlsEnv(t *testing.T, required bool) *env {
	t.Helper()
	server := selfSigned(t, seedKey(200))
	return newEnv(t, func(c *grpctransport.Config) {
		c.TLS = &tls.Config{Certificates: []tls.Certificate{server}, MinVersion: tls.VersionTLS13}
		c.RequireClientCert = required
		c.CallsPerSecond, c.CallBurst = 1000, 1000
	})
}

// dial returns e talking over TLS, with a client certificate for key when set.
func (e *env) dial(key ed25519.PrivateKey) *env {
	e.t.Helper()
	config := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true} // #nosec G402 -- test server
	if key != nil {
		config.Certificates = []tls.Certificate{selfSigned(e.t, key)}
	}
	conn, err := grpc.NewClient(e.conn.Target(), grpc.WithTransportCredentials(credentials.NewTLS(config)),
		grpc.WithDefaultCallOptions(grpctransport.Codec()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	clone := *e
	clone.conn = conn
	return &clone
}

func renewRequest(t *testing.T, a *agent) []byte {
	t.Helper()
	raw, err := agentv1.Seal(a.key, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "renew-1", AgentID: a.id, LeaseID: a.leaseID, AgentVersion: "1.0.0", SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// openCode opens a command stream and reports how it ended; OK means it was
// still open after a short wait.
func (e *env) openCode(a *agent) codes.Code {
	e.t.Helper()
	// Not a context deadline: gRPC would send it to the server, whose timer can
	// end the stream with DeadlineExceeded before ctx.Err() is set here.
	// Cancellation starts on this side, so ctx.Err() is always set first.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer time.AfterFunc(500*time.Millisecond, cancel).Stop()
	stream, err := e.conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, "/"+grpctransport.ServiceName+"/Commands")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := stream.SendMsg(grpctransport.NewFrame(a.openRequest(a.leaseID, time.Now()))); err != nil {
		e.t.Fatal(err)
	}
	err = stream.RecvMsg(grpctransport.NewFrame(nil))
	if ctx.Err() != nil {
		return codes.OK
	}
	return code(err)
}

// calls makes the three calls of an enrolled agent and returns their codes.
func (e *env) calls(a *agent) map[string]codes.Code {
	e.t.Helper()
	_, renewErr := e.unary("Renew", renewRequest(e.t, a))
	if renewErr == nil { // the renewal replaced the lease the other calls name
		current, err := e.store.GetAgent(context.Background(), a.id)
		if err != nil {
			e.t.Fatal(err)
		}
		a.leaseID = current.LeaseID
	}
	_, resultErr := e.unary("SendResult", a.result(a.id, "op-0000000001", a.key))
	return map[string]codes.Code{"Renew": code(renewErr), "SendResult": code(resultErr), "Commands": e.openCode(a)}
}

func expect(t *testing.T, name string, got map[string]codes.Code, want codes.Code) {
	t.Helper()
	for method, c := range got {
		if c != want {
			t.Errorf("%s: %s = %s, want %s", name, method, c, want)
		}
	}
}

func (e *env) usesClientCert(id string) bool {
	e.t.Helper()
	stored, err := e.store.GetAgent(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return stored.ClientCert
}

func TestClientCertificate(t *testing.T) {
	for name, required := range map[string]bool{"optional": false, "required": true} {
		t.Run(name, func(t *testing.T) {
			base := tlsEnv(t, required)
			key, other := seedKey(2), seedKey(3)
			own := base.dial(key)
			a := own.mustRegister(2, "web-01")
			if !own.usesClientCert(a.id) {
				t.Error("registration with a certificate was not recorded")
			}
			expect(t, "own certificate", own.calls(a), codes.OK)

			// A certificate for another enrolled agent or an unknown key.
			b := base.dial(other).mustRegister(3, "web-02")
			for label, wrong := range map[string]ed25519.PrivateKey{"other agent's key": b.key, "unregistered key": seedKey(9)} {
				expect(t, label, base.dial(wrong).calls(a), codes.Unauthenticated)
			}

			// No certificate.
			bare := base.dial(nil)
			want := codes.OK
			if required {
				want = codes.Unauthenticated
			}
			expect(t, "no certificate", bare.calls(a), want)
			if got := own.usesClientCert(a.id); got != required {
				t.Errorf("after a bare renewal ClientCert = %v, want %v", got, required)
			}

			// A revoked agent still gets a signed lease_revoked.
			if err := base.gateway.Revoke(context.Background(), a.id); err != nil {
				t.Fatal(err)
			}
			reply, err := own.unary("Renew", renewRequest(t, a))
			if err != nil {
				t.Fatalf("revoked renew: %v", err)
			}
			var response agentv1.RenewResponse
			if err := agentv1.Open(base.signer.Public().(ed25519.PublicKey), agentv1.KindRenewResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil ||
				response.Error == nil || response.Error.Code != agentv1.ErrorLeaseRevoked {
				t.Fatalf("revoked renew = %+v, %v", response.Error, err)
			}
		})
	}
}

func TestClientCertificateOnRegister(t *testing.T) {
	for name, tc := range map[string]struct {
		required bool
		cert     ed25519.PrivateKey
	}{"wrong key, optional": {false, seedKey(9)}, "wrong key, required": {true, seedKey(9)}, "none, required": {true, nil}} {
		t.Run(name, func(t *testing.T) {
			e := tlsEnv(t, tc.required).dial(tc.cert)
			request := &agentv1.RegisterRequest{ProtocolVersion: agentv1.ProtocolVersion, RequestID: "req-1", EnrollmentToken: sharedToken,
				AgentPublicKey: seedKey(2).Public().(ed25519.PublicKey), Hostname: "web-01", AgentVersion: "1.0.0", OS: "linux",
				Architecture: "amd64", Capabilities: []string{agentv1.CapabilityRuntimeInfo}, SentAt: time.Now().UTC()}
			raw, err := agentv1.Seal(seedKey(2), agentv1.KindRegisterRequest, request)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.unary("Register", raw); code(err) != codes.Unauthenticated {
				t.Fatalf("register = %v, want Unauthenticated", err)
			}
			if len(e.store.agents) != 0 {
				t.Fatal("a refused registration stored an agent")
			}
		})
	}
}

func TestRequiringClientCertificatesNeedsTLS(t *testing.T) {
	e := newEnv(t, nil)
	if _, err := grpctransport.New(grpctransport.Config{Gateway: e.gateway, RequireClientCert: true}); err == nil {
		t.Fatal("required client certificates without TLS were accepted")
	}
}

// redial returns e over another plaintext connection.
func (e *env) redial() *env {
	e.t.Helper()
	conn, err := grpc.NewClient(e.conn.Target(), grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpctransport.Codec()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	clone := *e
	clone.conn = conn
	return &clone
}
