package hostaccess

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

type testResolver struct {
	request secrets.ResolutionRequest
	err     error
}

func (r *testResolver) Resolve(_ context.Context, request secrets.ResolutionRequest) ([]byte, error) {
	r.request = request
	if r.err != nil {
		return nil, r.err
	}
	return []byte("ssh-test-password"), nil
}

func TestSSHConnectorRunsTheExecutorCommandOverThePinnedSession(t *testing.T) {
	server := sshtest.Start(t, sshtest.Options{Password: "ssh-test-password", ExecStreams: func(_ context.Context, command string, stdout, _ io.Writer) int {
		input, _ := io.ReadAll(stdout.(io.Reader))
		_, _ = io.WriteString(stdout, "command:"+command+" stdin:"+string(input))
		return 2 // the executor reports refusals in its output
	}})
	resolver := &testResolver{}
	policy := netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}}
	connector, err := NewSSHConnector(resolver, policy, 1, 2*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	host, revision := testHostAndRevision(t, server.Addr(), server.Fingerprint)

	output, err := connector.RunExecutor(context.Background(), host, revision, "op-ignored-by-test-resolver", "fixed", strings.NewReader("request"))
	if err != nil || output != "command:fixed stdin:request" {
		t.Fatalf("RunExecutor() = %q, %v", output, err)
	}
	if resolver.request.WorkloadID != secrets.WorkloadDispatcher || resolver.request.OperationID != "op-ignored-by-test-resolver" {
		t.Fatalf("secret resolution was not operation-bound: %+v", resolver.request)
	}
}

func TestSSHConnectorRejectsIncorrectHostKeyBeforeAuthentication(t *testing.T) {
	server := sshtest.Start(t, sshtest.Options{Password: "ssh-test-password"})
	resolver := &testResolver{}
	connector, err := NewSSHConnector(resolver, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}}, 1, time.Second, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	host, revision := testHostAndRevision(t, server.Addr(), "SHA256:incorrect")
	err = connector.Verify(context.Background(), host, revision)
	if err == nil || !strings.Contains(err.Error(), "host key verification") {
		t.Fatalf("Verify() error = %v", err)
	}
	if server.AuthAttempts() != 0 {
		t.Fatalf("authentication attempted before host key validation: %d", server.AuthAttempts())
	}
}

// The Host once showed another Ed25519 key. Its second trusted key still
// matches, but the change is reported at every check, not only at the first.
func TestAChangedKeyStaysReportedNextToASecondTrustedKey(t *testing.T) {
	server := sshtest.Start(t, sshtest.Options{Password: "ssh-test-password", ExtraECDSAHostKey: true})
	connector, err := NewSSHConnector(&testResolver{}, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}},
		1, 5*time.Second, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	host, revision := testHostAndRevision(t, server.Addr(), "SHA256:old-ed25519")
	host.Spec.AccessTarget.Trust = append(host.Spec.AccessTarget.Trust, server.Fingerprints[1])
	enrolled := time.Now().Add(-24 * time.Hour)
	host.Status.ObservedHostKeys = []resource.ObservedHostKey{
		{Algorithm: "ssh-ed25519", Fingerprint: "SHA256:old-ed25519", FirstSeenAt: enrolled},
		{Algorithm: "ecdsa-sha2-nistp256", Fingerprint: server.Fingerprints[1], FirstSeenAt: enrolled},
	}
	for _, check := range []string{"before the scan", "after the scan"} {
		if err := connector.Verify(context.Background(), host, revision); !errors.Is(err, ErrHostKey) {
			t.Fatalf("%s: Verify() error = %v, want a host key error", check, err)
		}
		keys, err := connector.ScanHostKeys(context.Background(), host)
		if err != nil {
			t.Fatal(err)
		}
		for i := range keys {
			if keys[i].Fingerprint == server.Fingerprints[1] {
				keys[i].FirstSeenAt = enrolled // as the store keeps it
			}
		}
		host.Status.ObservedHostKeys = keys
	}
	if server.AuthAttempts() != 0 {
		t.Fatalf("%d logins", server.AuthAttempts())
	}
	host.Spec.AccessTarget.Trust = server.Fingerprints // the owner replaces the trust
	if err := connector.Verify(context.Background(), host, revision); err != nil {
		t.Fatal(err)
	}
}

func TestSSHConnectorHonorsCancellationWhileWaitingForCapacity(t *testing.T) {
	resolver := &testResolver{err: errors.New("secret unavailable")}
	connector, err := NewSSHConnector(resolver, netpolicy.Default(), 1, time.Second, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	connector.slots <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = connector.acquire(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire() error=%v", err)
	}
}

func testHostAndRevision(t *testing.T, endpoint, fingerprint string) (*resource.Host, *resource.AccessProfileRevision) {
	t.Helper()
	profileID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(1, 0, "managed", nil, resource.HostSpec{AccessProfileID: profileID,
		AccessTarget: resource.HostAccessTarget{Endpoint: endpoint, Trust: []string{fingerprint}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	revision := &resource.AccessProfileRevision{ProfileID: profileID, WorkspaceID: 1, Revision: 1,
		Spec: resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy", Authentication: resource.AuthenticationPassword,
			Credential: resource.SecretReference{ID: "secret-id", Version: 2}, Enabled: true}, CreatedAt: time.Now(), CreatedBy: 1}
	return host, revision
}
