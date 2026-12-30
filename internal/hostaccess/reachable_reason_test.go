package hostaccess

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/pkg/sshclient"
)

// A host that took the connection answered, and a check that never dialed says
// nothing about it: neither may read as silence (ADR-129 §5).
func TestReachableReasonTellsSilenceFromOtherFailures(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen on loopback: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close() // as a server that is full does
		}
	}()
	params := sshclient.DialParams{IP: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "deploy",
		AuthMethod: sshclient.AuthPassword, SecretData: "x", ExpectedFingerprint: "SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWG3hSuFU0",
		Dialer: (&net.Dialer{}).DialContext}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if got := reachableReason(classifyStep(sshclient.TestConnection(ctx, params))); got != "HandshakeFailed" {
		t.Errorf("a connection closed by the server = %q, want HandshakeFailed", got)
	}
	unreadable := params
	unreadable.AuthMethod, unreadable.SecretData = sshclient.AuthPrivateKey, "not a key"
	if got := reachableReason(classifyStep(sshclient.TestConnection(ctx, unreadable))); got != "NotDialed" {
		t.Errorf("a key that cannot be read = %q, want NotDialed", got)
	}
	closed := params
	closed.Port = 1
	if got := reachableReason(classifyStep(sshclient.TestConnection(ctx, closed))); got != "ConnectionRefused" {
		t.Errorf("a closed port = %q, want ConnectionRefused", got)
	}
}
