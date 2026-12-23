// Package sshreliability measures how often the application's own SSH client
// reaches a stock OpenSSH server when many connections start at once. It needs
// Docker: run make test-ssh-reliability.
package sshreliability

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
	"github.com/machinarchy/machinarchy/pkg/sshclient"
)

const (
	connections = 1000
	// atOnce is the default of ssh.maxConcurrent.
	atOnce  = 32
	image   = "machinarchy-ssh-reliability-test:local"
	timeout = 30 * time.Second
	answer  = "ready"
	// minPercent is the share of connections that must work.
	minPercent = 99
)

// belowTarget reports whether fewer than minPercent of total connections worked.
func belowTarget(worked, total int) bool {
	return 100*worked < minPercent*total
}

// TestSSHReliability reports the share of connections that worked and why the
// others failed. It fails when fewer than minPercent worked.
func TestSSHReliability(t *testing.T) {
	if os.Getenv("MACHINARCHY_SSH_RELIABILITY") != "1" {
		t.Skip("set MACHINARCHY_SSH_RELIABILITY=1 to measure against an OpenSSH container")
	}
	container, params := startServer(t)

	started := time.Now()
	jobs := make(chan struct{})
	results := make(chan error)
	var workers sync.WaitGroup
	for range atOnce {
		workers.Go(func() {
			for range jobs {
				results <- connect(t.Context(), params)
			}
		})
	}
	go func() {
		for range connections {
			jobs <- struct{}{}
		}
		close(jobs)
		workers.Wait()
		close(results)
	}()

	total, worked := 0, 0
	reasons := map[string]int{}
	for err := range results {
		total++
		if err == nil {
			worked++
			continue
		}
		reasons[failureReason(err)]++
	}
	if total != connections {
		t.Fatalf("made %d connections, want %d", total, connections)
	}

	t.Logf("SSH reliability: %d of %d connections worked (%.1f%%), %d at once, in %s, against %s",
		worked, total, 100*float64(worked)/float64(total), atOnce, time.Since(started).Round(100*time.Millisecond),
		docker(t, "", "exec", container, "sh", "-c", "/usr/sbin/sshd -V 2>&1"))
	t.Logf("server limits: %s", strings.ReplaceAll(docker(t, "", "exec", container, "sh", "-c",
		"/usr/sbin/sshd -T | grep -Ei '^(maxstartups|persourcemaxstartups|persourcepenalties) '"), "\n", ", "))
	for _, line := range byCount(reasons) {
		t.Logf("failed: %s", line)
	}
	// The client sees only a closed connection. The server's log says why, but
	// not how often: it limits how many refusals it writes.
	refusals := map[string]int{}
	for line := range strings.Lines(docker(t, "", "logs", container)) {
		if strings.HasPrefix(line, "drop connection") {
			refusals[refusalPattern.ReplaceAllString(strings.TrimSpace(line), "")]++
		}
	}
	for _, line := range byCount(refusals) {
		t.Logf("server log: connections dropped, lines × reason: %s", line)
	}
	if belowTarget(worked, total) {
		t.Errorf("%d of %d connections worked, want at least %d%%", worked, total, minPercent)
	}
}

func TestShareBelowTargetFails(t *testing.T) {
	if !belowTarget(989, 1000) || belowTarget(990, 1000) {
		t.Fatalf("want 989 of 1000 to fail and 990 to pass at %d%%", minPercent)
	}
}

// connect opens one connection and runs one command, as a run on a Host does.
func connect(ctx context.Context, params sshclient.DialParams) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := sshclient.ExecuteRemoteCommandDetailed(ctx, params, "echo "+answer)
	if err != nil {
		return err
	}
	if strings.TrimSpace(result.Stdout) != answer {
		return errors.New("the command's output was lost")
	}
	return nil
}

var (
	addressPattern = regexp.MustCompile(`(\d{1,3}(\.\d{1,3}){3}|\[[0-9a-fA-F:]+\]):\d+`)
	refusalPattern = regexp.MustCompile(`^drop connection #\d+ from \S+ on \S+ `)
)

// failureReason names a failure without what differs between two connections,
// so equal failures are counted together.
func failureReason(err error) string {
	var unknownKey *domain.ErrHostKeyUnknown
	switch {
	case errors.As(err, &unknownKey):
		return "host key not trusted"
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer within " + timeout.String()
	}
	return addressPattern.ReplaceAllString(err.Error(), "ADDRESS")
}

// byCount lists reasons as "count × reason", the most frequent first.
func byCount(reasons map[string]int) []string {
	names := make([]string, 0, len(reasons))
	for name := range reasons {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if reasons[names[i]] != reasons[names[j]] {
			return reasons[names[i]] > reasons[names[j]]
		}
		return names[i] < names[j]
	})
	lines := make([]string, len(names))
	for i, name := range names {
		lines[i] = fmt.Sprintf("%d × %s", reasons[name], name)
	}
	return lines
}

func TestFailureReasonsAreCountedTogether(t *testing.T) {
	reset := func(port int) error {
		return fmt.Errorf("negotiate SSH connection to 127.0.0.1:2222: %w",
			fmt.Errorf("ssh: handshake failed: read tcp 127.0.0.1:%d->127.0.0.1:2222: connection reset by peer", port))
	}
	reasons := map[string]int{}
	for _, err := range []error{
		domain.ErrConnectionTimeout, reset(50001), reset(50002),
		&domain.ErrHostKeyUnknown{}, context.DeadlineExceeded, reset(50003),
	} {
		reasons[failureReason(err)]++
	}
	got := byCount(reasons)
	if len(got) != 4 || !strings.HasPrefix(got[0], "3 × ") || !strings.HasSuffix(got[0], "connection reset by peer") {
		t.Fatalf("reasons = %q, want the three resets first, as one reason of four", got)
	}
}

func docker(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	command := exec.Command("docker", args...)
	command.Stdin = strings.NewReader(stdin)
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// startServer starts the container and returns it with parameters that one
// connection has proven to work.
func startServer(t *testing.T) (container string, params sshclient.DialParams) {
	t.Helper()
	docker(t, "", "build", "-q", "-t", image, ".")
	container = docker(t, "", "run", "-d", "-p", "127.0.0.1::22", image)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", container).Run() })

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	docker(t, string(ssh.MarshalAuthorizedKey(key)), "exec", "-i", "-u", "deploy", container, "sh", "-c",
		"umask 077 && mkdir -p ~deploy/.ssh && cat > ~deploy/.ssh/authorized_keys")

	host, portText, err := net.SplitHostPort(docker(t, "", "port", container, "22/tcp"))
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	// Every host key is trusted, so that the choice of one is not measured here.
	var fingerprints []string
	for line := range strings.Lines(docker(t, "", "exec", container, "sh", "-c",
		"for key in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $key; done")) {
		fingerprints = append(fingerprints, strings.Fields(line)[1])
	}
	policy := netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(port)}}
	params = sshclient.DialParams{
		IP: host, Port: int(port), Username: "deploy",
		AuthMethod: sshclient.AuthPrivateKey, SecretData: string(pem.EncodeToMemory(block)),
		TrustedFingerprints: fingerprints, Dialer: policy.DialContext,
	}

	deadline := time.Now().Add(timeout)
	for {
		err := connect(t.Context(), params)
		if err == nil {
			return container, params
		}
		if time.Now().After(deadline) {
			t.Fatalf("one connection alone does not work: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
