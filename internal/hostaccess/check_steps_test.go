package hostaccess_test

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// names answers DNS from a map; any other name does not exist.
type names map[string]netip.Addr

func (n names) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if host == "broken.test" {
		return nil, &net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}
	}
	if addr, ok := n[host]; ok {
		return []netip.Addr{addr}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

type executorState struct{ record *resource.HostExecutor }

func (s executorState) GetHostExecutor(context.Context, domain.WorkspaceID, resource.ID) (*resource.HostExecutor, error) {
	if s.record == nil {
		return nil, resource.ErrHostExecutorNotFound
	}
	return s.record, nil
}

// told is a check's steps in short: "address ok, port failed ConnectionRefused, …".
func told(steps []resource.CheckStep) string {
	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		parts = append(parts, strings.TrimSpace(string(step.Name)+" "+string(step.State)+" "+step.Reason))
	}
	return strings.Join(parts, ", ")
}

// The check stops at the first step that failed, explains it, and gives nothing
// away beyond its reason: no credential, no address behind a name, no key. It
// sends no command and trusts nothing.
func TestCheckHostSteps(t *testing.T) {
	private, public := clientKey(t)
	stranger, _ := clientKey(t)
	server := sshtest.Start(t, sshtest.Options{AuthorizedKeys: []ssh.PublicKey{public}})
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen on loopback: %v", err)
	}
	closedAddr := closed.Addr().(*net.TCPAddr)
	_ = closed.Close()
	e := newTrustEnv(t, resource.HostKeyPolicyApprove, server)
	loopback := netip.MustParseAddr("127.0.0.1")
	connector, err := hostaccess.NewSSHConnector(e.secrets, netpolicy.Policy{AllowLoopback: true,
		AllowedPorts: []uint16{uint16(server.Port), uint16(closedAddr.Port)},
		Resolver:     names{"web.test": loopback, "metadata.test": netip.MustParseAddr("169.254.169.254")},
	}, 4, 5*time.Second, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	pinned := func(s *resource.AccessProfileSpec) { s.HostKeyPolicy = resource.HostKeyPolicyPinned }
	good := e.profile("good-key", resource.AuthenticationPrivateKey, private, pinned)
	bad := e.profile("bad-key", resource.AuthenticationPrivateKey, stranger, pinned)
	approve := e.profile("approve-key", resource.AuthenticationPrivateKey, private, nil)
	_, port, err := net.SplitHostPort(server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	stale := "SHA256:" + strings.Repeat("A", 43)
	ran := time.Now().Add(-3 * time.Hour).UTC()

	const unchecked = ", hostKey notChecked, login notChecked, executor notChecked"
	for name, tc := range map[string]struct {
		profile  resource.ID
		endpoint string
		trust    []string
		executor resource.ExecutorState
		ready    bool
		steps    string
		summary  string // of the failed step
	}{
		"ready, nothing has run": {profile: good, endpoint: "web.test:" + port, trust: []string{server.Fingerprint}, ready: true,
			steps: "address ok, port ok, hostKey ok, login ok, executor notChecked"},
		"ready, a run has worked": {profile: good, endpoint: server.Addr(), trust: []string{server.Fingerprint}, ready: true, executor: resource.ExecutorInstalled,
			steps: "address ok, port ok, hostKey ok, login ok, executor ok ExecutorInstalled"},
		"ready, but commands cannot run": {profile: good, endpoint: server.Addr(), trust: []string{server.Fingerprint}, ready: true, executor: resource.ExecutorToolMissing,
			steps: "address ok, port ok, hostKey ok, login ok, executor failed ExecutorToolMissing", summary: "Commands cannot run on this host yet."},
		"unknown name": {profile: good, endpoint: "typo.test:" + port, trust: []string{server.Fingerprint}, executor: resource.ExecutorInstalled,
			steps: "address failed HostNameNotResolved, port notChecked" + unchecked, summary: "No machine has this name in DNS."},
		"DNS fails": {profile: good, endpoint: "broken.test:" + port, trust: []string{server.Fingerprint},
			steps: "address failed ConnectionFailed, port notChecked" + unchecked, summary: "The server could not look up the host's name."},
		"closed port": {profile: good, endpoint: "web.test:" + closedPort(closedAddr), trust: []string{server.Fingerprint},
			steps: "address ok, port failed ConnectionRefused" + unchecked, summary: "The host refused the connection."},
		"address not allowed": {profile: good, endpoint: "metadata.test:" + port, trust: []string{server.Fingerprint},
			steps: "address notChecked, port failed TargetNotAllowed" + unchecked, summary: "This server's network rules do not allow that address or port."},
		"port not allowed": {profile: good, endpoint: "typo.test:1", trust: []string{server.Fingerprint},
			steps: "address notChecked, port failed TargetNotAllowed" + unchecked, summary: "This server's network rules do not allow that address or port."},
		"changed key": {profile: good, endpoint: server.Addr(), trust: []string{stale},
			steps:   "address ok, port ok, hostKey failed HostKeyChanged, login notChecked, executor notChecked",
			summary: "The host shows a different SSH key than the one you trusted."},
		"first key": {profile: approve, endpoint: server.Addr(),
			steps:   "address ok, port ok, hostKey failed HostKeyPendingApproval, login notChecked, executor notChecked",
			summary: "The host answered for the first time and waits for you."},
		"no key to compare with": {profile: good, endpoint: server.Addr(),
			steps:   "address notChecked, port notChecked, hostKey failed HostKeyNotTrusted, login notChecked, executor notChecked",
			summary: "The host's SSH key is not trusted."},
		"refused sign-in": {profile: bad, endpoint: server.Addr(), trust: []string{server.Fingerprint}, executor: resource.ExecutorInstalled,
			steps: "address ok, port ok, hostKey ok, login failed AuthenticationFailed, executor notChecked", summary: "The host refused the sign-in."},
	} {
		t.Run(name, func(t *testing.T) {
			created, err := e.app.CreateHost(e.ctx, e.owner, strings.ReplaceAll(strings.ReplaceAll(name, " ", "-"), ",", ""), nil,
				resource.HostSpec{AccessProfileID: tc.profile, AccessTarget: resource.HostAccessTarget{Endpoint: tc.endpoint, Trust: tc.trust}})
			if err != nil {
				t.Fatal(err)
			}
			var record *resource.HostExecutor
			if tc.executor != "" {
				record = &resource.HostExecutor{State: tc.executor, HostGeneration: created.Metadata.Generation, CheckedAt: ran}
			}
			checker, err := hostaccess.NewAccessChecker(e.stores.ResourceProfiles, connector, hostaccess.WithExecutorRecords(executorState{record}))
			if err != nil {
				t.Fatal(err)
			}
			e.setChecker(checker)

			got, err := e.app.CheckHost(e.ctx, e.owner, created.Metadata.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Ready != tc.ready || told(got.Steps) != tc.steps {
				t.Fatalf("ready %v, steps %s\nwant %v, %s", got.Ready, told(got.Steps), tc.ready, tc.steps)
			}
			for _, step := range got.Steps {
				if (step.State == resource.CheckStepFailed) != (step.Explanation != nil) {
					t.Errorf("%s is %s and has the explanation %+v", step.Name, step.State, step.Explanation)
				}
				if step.Explanation != nil && (step.Explanation.Summary != tc.summary || step.Explanation.Next == "") {
					t.Errorf("%s says %+v, want %q", step.Name, step.Explanation, tc.summary)
				}
				if known := step.Name == resource.CheckStepExecutor && step.State != resource.CheckStepNotChecked; known != (step.LastKnownAt != nil) {
					// "first key" may reuse the scan of the controller, which runs too.
					if tc.profile != approve {
						t.Errorf("%s: last known at %v", step.Name, step.LastKnownAt)
					}
				}
			}
			if !got.Ready && (got.Explanation == nil || got.Explanation.Summary != tc.summary) {
				t.Errorf("explanation = %+v, want that of the failed step", got.Explanation)
			}
			steps, err := json.Marshal(got.Steps)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"PRIVATE KEY", "127.0.0.1", "169.254", server.Fingerprint, stale, "deploy", "good-key", "bad-key"} {
				if strings.Contains(string(steps), secret) {
					t.Errorf("the steps give away %q: %s", secret, steps)
				}
			}
			after, err := e.stores.ResourceHosts.GetHost(e.ctx, 1, created.Metadata.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Metadata.Generation != created.Metadata.Generation || strings.Join(after.Spec.AccessTarget.Trust, ",") != strings.Join(tc.trust, ",") {
				t.Errorf("the check changed the Host: %+v", after.Spec)
			}
		})
	}
	if server.Execs() != 0 {
		t.Fatalf("the checks ran %d commands", server.Execs())
	}
}

func closedPort(addr *net.TCPAddr) string {
	_, port, _ := net.SplitHostPort(addr.String())
	return port
}

// Only someone who may write to the inventory of the Host's environment gets an
// answer, because it tells how the network looks from the server.
func TestCheckHostStepsAreForWritersOnly(t *testing.T) {
	private, public := clientKey(t)
	server := sshtest.Start(t, sshtest.Options{AuthorizedKeys: []ssh.PublicKey{public}})
	e := newTrustEnv(t, resource.HostKeyPolicyApprove, server)
	profile := e.profile("key", resource.AuthenticationPrivateKey, private,
		func(s *resource.AccessProfileSpec) { s.HostKeyPolicy = resource.HostKeyPolicyPinned })
	id := e.host("web-1", profile, server, server.Fingerprint)
	e.useChecker()
	reader, elsewhere := e.owner, e.owner
	reader.Role = domain.RoleReader
	elsewhere.WorkspaceID = 2
	for name, principal := range map[string]domain.Principal{"reader": reader, "another workspace": elsewhere} {
		if got, err := e.app.CheckHost(e.ctx, principal, id); err == nil || got != nil {
			t.Errorf("%s: answer %+v, error %v", name, got, err)
		}
	}
}
