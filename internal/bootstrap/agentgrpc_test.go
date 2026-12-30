package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

type nothingStored struct {
	resource.AgentStore
	resource.AgentDeliveryRepository
}

type noDelivery struct{ delivery.Delivery }

func (noDelivery) Name() string { return "database" }

// An agent that asks for the pinned certificate and one that does not are
// served on one port at the same time, and without files too (ADR-135 §1).
func TestAgentPortServesOldAndNewAgents(t *testing.T) {
	_, signing, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := agentgateway.New(nothingStored{}, agentgateway.Config{Delivery: noDelivery{}, Commands: nothingStored{}, Signer: signing})
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filesCertificate(t)
	for name, tc := range map[string]struct {
		cfg bootconfig.AgentGatewayConfig
		old string // the name the old agent sees
	}{
		"with files":    {bootconfig.AgentGatewayConfig{GRPCCertFile: certFile, GRPCKeyFile: keyFile}, "from.files"},
		"without files": {bootconfig.AgentGatewayConfig{}, "machinarchy-agent-gateway"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.cfg.GRPCAddr = "127.0.0.1:0"
			agent, err := newAgentGRPC(tc.cfg, gateway, time.Second, prometheus.NewRegistry())
			if err != nil {
				t.Fatal(err)
			}
			listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			go func() { _ = agent.server.Serve(listener) }()
			defer agent.server.Stop()
			seen := func(protocols ...string) *x509.Certificate {
				t.Helper()
				// #nosec G402 -- the test reads which certificate is served.
				conn, err := tls.Dial("tcp", listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: protocols, MinVersion: tls.VersionTLS13})
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if got := conn.ConnectionState().NegotiatedProtocol; got != "h2" {
					t.Fatalf("protocol = %q, want h2", got)
				}
				return conn.ConnectionState().PeerCertificates[0]
			}
			if got := seen("h2").Subject.CommonName; got != tc.old {
				t.Fatalf("old agent sees %q, want %q", got, tc.old)
			}
			if got := seen(agentgateway.PinnedServerProtocol, "h2").Subject.CommonName; got != "machinarchy-agent-gateway" {
				t.Fatalf("new agent sees %q", got)
			}
		})
	}
	t.Run("plaintext", func(t *testing.T) {
		agent, err := newAgentGRPC(bootconfig.AgentGatewayConfig{GRPCAddr: "127.0.0.1:0", GRPCPlaintext: true}, gateway, time.Second, nil)
		if err != nil || agent.tls {
			t.Fatalf("plaintext = %+v, %v", agent, err)
		}
	})
}

func filesCertificate(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "from.files"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(t.TempDir(), "tls.crt"), filepath.Join(t.TempDir(), "tls.key")
	for path, block := range map[string]*pem.Block{certFile: {Type: "CERTIFICATE", Bytes: der}, keyFile: {Type: "PRIVATE KEY", Bytes: key}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return certFile, keyFile
}
