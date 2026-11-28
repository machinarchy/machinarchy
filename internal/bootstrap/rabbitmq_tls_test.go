package bootstrap

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/broker"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq/rabbitmqtest"
	"github.com/machinarchy/machinarchy/internal/config"
)

// tlsProxy listens with TLS (a certificate for 127.0.0.1 signed by a fresh CA)
// and forwards every connection to the plain RabbitMQ listener, so the
// amqps:// path runs against a real broker. It returns the listen address and
// the CA certificate in PEM.
func tlsProxy(t *testing.T, upstream string) (addr string, caPEM []byte) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "machinarchy test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = client.Close() }()
				server, err := net.Dial("tcp", upstream)
				if err != nil {
					return
				}
				defer func() { _ = server.Close() }()
				go func() { _, _ = io.Copy(server, client) }()
				_, _ = io.Copy(client, server)
			}()
		}
	}()
	return listener.Addr().String(), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
}

// TestRabbitMQOverTLS proves the amqps:// path of newRabbitMQBroker against a
// real RabbitMQ (ADR-065): the configured CA file connects and carries a
// message; a server certificate the client does not trust is refused, both
// with the system roots and with another CA.
func TestRabbitMQOverTLS(t *testing.T) {
	plain := rabbitmqtest.URL(t)
	parsed, err := url.Parse(plain)
	if err != nil {
		t.Fatal(err)
	}
	addr, caPEM := tlsProxy(t, parsed.Host)
	secure := url.URL{Scheme: "amqps", Host: addr, Path: parsed.Path, User: parsed.User}
	// The configuration forbids credentials in the URL; the adapter dials with
	// the broker's default guest account, as the e2e test does.
	secure.User = nil
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	_, otherPEM := tlsProxy(t, parsed.Host)
	otherFile := filepath.Join(dir, "other.pem")
	if err := os.WriteFile(otherFile, otherPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	serve := func(t *testing.T, caFile string) (broker.Broker, error) {
		t.Helper()
		b, err := newRabbitMQBroker(config.RabbitMQConfig{URL: secure.String(), CAFile: caFile})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() { done <- b.Serve(ctx, broker.Handlers{}) }()
		deadline := time.After(5 * time.Second)
		for !b.Ready() {
			select {
			case err := <-done:
				return b, err
			case <-deadline:
				cancel()
				return b, context.DeadlineExceeded
			case <-time.After(20 * time.Millisecond):
			}
		}
		return b, nil
	}

	t.Run("trusted CA carries a message", func(t *testing.T) {
		b, err := serve(t, caFile)
		if err != nil {
			t.Fatalf("amqps with the right CA: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.EnsureAgent(ctx, "agent-tls"); err != nil {
			t.Fatal(err)
		}
		if err := b.Publish(ctx, "agent-tls", "m1", []byte("hello")); err != nil {
			t.Fatal(err)
		}
		delivery, ok, err := b.Next(ctx, "agent-tls", 5*time.Second)
		if err != nil || !ok || string(delivery.Payload) != "hello" {
			t.Fatalf("Next = %q, %v, %v", delivery.Payload, ok, err)
		}
		delivery.Ack()
	})
	t.Run("untrusted CA is refused", func(t *testing.T) {
		if b, err := serve(t, otherFile); err == nil || b.Ready() {
			t.Fatalf("amqps with another CA: err=%v ready=%v, want a refusal", err, b.Ready())
		}
	})
	t.Run("system roots do not trust the test CA", func(t *testing.T) {
		if b, err := serve(t, ""); err == nil || b.Ready() {
			t.Fatalf("amqps without a CA file: err=%v ready=%v, want a refusal", err, b.Ready())
		}
	})
}
