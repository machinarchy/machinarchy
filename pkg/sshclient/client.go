// Package sshclient provides SSH client functionality for connecting to and
// communicating with remote hosts.
package sshclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

const (
	defaultHandshakeTimeout = 10 * time.Second
	maxCommandOutputBytes   = 1 << 20
)

// handshakeTimeout bounds the SSH handshake of one connection: a host that
// accepts TCP and never speaks must not hold its slot for the length of the
// call (a command may be allowed 15 minutes). A variable so tests can shorten it.
var handshakeTimeout = defaultHandshakeTimeout

// AuthMethod selects how the client authenticates.
type AuthMethod string

// Supported authentication methods.
const (
	AuthPassword   AuthMethod = "PASSWORD"
	AuthPrivateKey AuthMethod = "PRIVATE_KEY"
)

// DialParams contains the parameters required to establish an SSH connection.
type DialParams struct {
	IP         string
	Port       int
	Username   string
	AuthMethod AuthMethod
	SecretData string
	Passphrase string
	// ExpectedFingerprint and TrustedFingerprints are the accepted SHA-256
	// host key fingerprints (one per key algorithm the host offers).
	ExpectedFingerprint string
	TrustedFingerprints []string
	// TrustedKeyTypes are the types known to belong to trusted keys, such as
	// "ssh-ed25519". They are asked for first, and another key of such a type
	// is a changed key. Without them every type is tried until one matches.
	TrustedKeyTypes []string
	// HostCertAuthorities, when set, also accept a host certificate signed by
	// one of these keys for the dialed host name.
	HostCertAuthorities []ssh.PublicKey
	// Dialer opens the TCP connection. When nil, a netpolicy.Default() dialer is
	// used, so targets are always resolved and checked under a policy and the
	// validated address is the one dialed. Callers with a configured policy pass
	// its DialContext.
	Dialer func(ctx context.Context, network, address string) (net.Conn, error)
	// Keepalive, when positive, sends a keepalive request this often while a
	// command runs. The connection is closed when a request cannot be sent or
	// stays unanswered for keepaliveMissed intervals.
	Keepalive time.Duration
	// HandshakeTimeout bounds the key exchange and the login of one
	// connection; zero means 10 seconds. ctx bounds them too.
	HandshakeTimeout time.Duration
	// Stdin, when set, is the command's standard input.
	Stdin io.Reader
}

func (p DialParams) handshakeLimit() time.Duration {
	if p.HandshakeTimeout > 0 {
		return p.HandshakeTimeout
	}
	return handshakeTimeout
}

// keepaliveMissed is how many intervals a keepalive may stay unanswered.
const keepaliveMissed = 3

// TestConnection verifies SSH authentication and the pinned host key. StageOf
// says how far a failed one came.
func TestConnection(ctx context.Context, params DialParams) error {
	client, cleanup, err := dial(ctx, params)
	if err != nil {
		return err
	}
	defer cleanup()

	session, err := client.NewSession()
	if err != nil {
		return atStage(StageLogin, preferContextError(ctx, fmt.Errorf("create SSH session: %w", err)))
	}
	if err := preferContextError(ctx, session.Close()); err != nil {
		return atStage(StageLogin, err)
	}
	return nil
}

// ExecuteRemoteCommand executes a command after validating the pinned SSH host
// key. Output is capped to prevent an untrusted remote command from consuming
// unbounded memory in the API process.
func ExecuteRemoteCommand(ctx context.Context, params DialParams, command string) (string, error) {
	result, err := ExecuteRemoteCommandDetailed(ctx, params, command)
	return result.Stdout + result.Stderr, err
}

// ExecutionResult preserves stdout and stderr independently. Output is capped
// per stream; Truncated reports whether either stream exceeded the cap.
type ExecutionResult struct {
	Stdout    string
	Stderr    string
	Truncated bool
	// StdoutTruncated and StderrTruncated name the stream that was cut; its
	// text then ends with TruncationMarker.
	StdoutTruncated bool
	StderrTruncated bool
}

// TruncationMarker ends the text of a stream that exceeded the cap.
const TruncationMarker = "\n[output truncated]"

// ExecuteRemoteCommandDetailed executes a command with strict pinned host-key
// validation, bounded output, and cancellation that closes an active session. A
// command whose exit status arrived has ended, also when ctx ended meanwhile.
func ExecuteRemoteCommandDetailed(ctx context.Context, params DialParams, command string) (ExecutionResult, error) {
	if strings.TrimSpace(command) == "" {
		return ExecutionResult{}, fmt.Errorf("%w: command is required", domain.ErrInvalidInput)
	}

	client, cleanup, err := dial(ctx, params)
	if err != nil {
		return ExecutionResult{}, err
	}
	defer cleanup()
	stopCancellation := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stopCancellation()

	session, err := client.NewSession()
	if err != nil {
		return ExecutionResult{}, preferContextError(ctx, fmt.Errorf("create SSH session: %w", err))
	}
	defer func() {
		// After Run the server has normally closed the channel already, and
		// Close reports io.EOF: that is not a failure worth a warning (it
		// would be logged on every detached poll).
		if err := session.Close(); err != nil && !errors.Is(err, io.EOF) {
			slog.Warn("failed to close SSH session", "error", err)
		}
	}()

	if params.Keepalive > 0 {
		stopKeepalive := keepAlive(client, params.Keepalive)
		defer stopKeepalive()
	}

	stdout := &limitedBuffer{limit: maxCommandOutputBytes / 2}
	stderr := &limitedBuffer{limit: maxCommandOutputBytes / 2}
	session.Stdout = stdout
	session.Stderr = stderr
	session.Stdin = params.Stdin
	err = session.Run(command)
	result := ExecutionResult{Stdout: stdout.String(), Stderr: stderr.String(), Truncated: stdout.Truncated() || stderr.Truncated(),
		StdoutTruncated: stdout.Truncated(), StderrTruncated: stderr.Truncated()}
	if _, exited := ExitStatus(err); err == nil || exited {
		// The command ended: a cancel that came after its exit status does not
		// undo that. Output still on its way is lost then, so a caller must be
		// able to tell a cut reply.
		return result, err
	}
	return result, preferContextError(ctx, err)
}

// keepAlive checks the connection until the returned stop is called. It closes
// a connection it finds dead, which ends the running command's session without
// an exit status.
func keepAlive(client *ssh.Client, interval time.Duration) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		// One request is outstanding at a time. SendRequest returns once the
		// connection is closed, so its goroutine never outlives the session.
		var reply chan error
		missed := 0
		for {
			select {
			case <-done:
				return
			case err := <-reply:
				// Any reply, a refusal included, shows the peer is there.
				if err != nil {
					_ = client.Close()
					return
				}
				reply, missed = nil, 0
			case <-ticker.C:
				if reply != nil {
					if missed++; missed >= keepaliveMissed {
						_ = client.Close()
						return
					}
					continue
				}
				reply = make(chan error, 1)
				go func(reply chan<- error) {
					_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
					reply <- err
				}(reply)
			}
		}
	}()
	return func() {
		close(done)
		wg.Wait()
	}
}

// ExitStatus reports the exit status of a remote command that ran and exited
// unsuccessfully. It returns false for every other kind of error, including
// failures to connect, so callers can tell "the command failed" from "the
// command may not have run".
func ExitStatus(err error) (int, bool) {
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return exit.ExitStatus(), true
	}
	return 0, false
}

// dial opens an authenticated connection. A connection that was lost before the
// host key was accepted is tried again (retry.go).
func dial(ctx context.Context, params DialParams) (*ssh.Client, func(), error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("%w: context is required", domain.ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(params.IP) == "" || params.Port < 1 || params.Port > 65535 || strings.TrimSpace(params.Username) == "" {
		return nil, nil, fmt.Errorf("%w: SSH host, port, and username are required", domain.ErrInvalidInput)
	}

	auth, err := authMethods(params)
	if err != nil {
		return nil, nil, err
	}
	addr := net.JoinHostPort(strings.TrimSpace(params.IP), strconv.Itoa(params.Port))
	return dialTrusted(ctx, params, addr, auth)
}

// dialOnce makes one connection, asking for a host key of one of algorithms
// (nil means the library's own list). The failure says whether another one may be
// made; it is final from the moment the host key was accepted, because a
// credential may have been sent since.
func dialOnce(ctx context.Context, params DialParams, addr string, auth []ssh.AuthMethod, algorithms []string) (*ssh.Client, func(), failure, error) {
	dialContext := params.Dialer
	if dialContext == nil {
		dialContext = netpolicy.Default().DialContext
	}
	netConn, err := dialContext(ctx, "tcp", addr)
	if err != nil {
		classified := classifyNetworkError(ctx, err)
		return nil, nil, connectFailure(ctx, classified), atStage(dialStage(err), classified)
	}

	stopCancellation := context.AfterFunc(ctx, func() { _ = netConn.Close() })
	cleanupConn := func() {
		stopCancellation()
		_ = netConn.Close()
	}
	limit := params.handshakeLimit()
	deadline := time.Now().Add(limit)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	if err := netConn.SetDeadline(deadline); err != nil {
		cleanupConn()
		err = preferContextError(ctx, fmt.Errorf("set SSH handshake deadline: %w", err))
		if isCutShort(ctx, err) {
			return nil, nil, failureCutShort, atStage(StageHostKey, err)
		}
		return nil, nil, failureFinal, atStage(StageHostKey, err)
	}

	var hostKeyAccepted atomic.Bool
	checkHostKey := hostKeyCallback(params)
	clientConfig := &ssh.ClientConfig{
		User:              params.Username,
		Auth:              auth,
		HostKeyAlgorithms: algorithms,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			err := checkHostKey(hostname, remote, key)
			if err == nil {
				hostKeyAccepted.Store(true)
			}
			return err
		},
		Timeout: limit,
	}
	sshConn, channels, requests, err := ssh.NewClientConn(netConn, addr, clientConfig)
	if err != nil {
		cleanupConn()
		reason := handshakeError(ctx, addr, err)
		failed, stage := failureFinal, StageHostKey
		switch {
		case hostKeyAccepted.Load():
			stage = StageLogin
		case isCutShort(ctx, reason):
			failed = failureCutShort
		case isDrop(err):
			failed = failureDropped
		}
		return nil, nil, failed, atStage(stage, reason)
	}
	// The handshake deadline must not constrain the lifetime of the session.
	if err := netConn.SetDeadline(time.Time{}); err != nil {
		_ = sshConn.Close()
		cleanupConn()
		return nil, nil, failureFinal, atStage(StageLogin, preferContextError(ctx, fmt.Errorf("clear SSH handshake deadline: %w", err)))
	}

	client := ssh.NewClient(sshConn, channels, requests)
	cleanup := func() {
		_ = client.Close()
		cleanupConn()
	}
	return client, cleanup, failureFinal, nil
}

// handshakeError gives a failed handshake the reason callers tell apart.
func handshakeError(ctx context.Context, addr string, err error) error {
	var unknownKey *domain.ErrHostKeyUnknown
	if errors.As(err, &unknownKey) {
		return unknownKey
	}
	if errors.Is(err, domain.ErrSSHExtraQuestion) {
		return domain.ErrSSHExtraQuestion
	}
	if errors.Is(err, errPasswordUsed) || strings.Contains(err.Error(), "unable to authenticate") {
		return domain.ErrAuthenticationFailed
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	// The connection deadline is the context deadline, so a read timeout can
	// surface a moment before the context reports it; report it as the
	// deadline it is rather than as an opaque negotiation failure.
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			return context.DeadlineExceeded
		}
		return domain.ErrConnectionTimeout
	}
	return fmt.Errorf("negotiate SSH connection to %s: %w", addr, err)
}

// preferContextError reports the context's error in place of err when the
// context has ended. Cancellation closes the connection from another goroutine,
// so whichever step is using it fails with a "closed connection" or EOF error
// that hides why. A nil err stays nil.
func preferContextError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); err != nil && ctxErr != nil {
		return ctxErr
	}
	return err
}

func authMethods(params DialParams) ([]ssh.AuthMethod, error) {
	switch params.AuthMethod {
	case AuthPassword:
		if params.SecretData == "" {
			return nil, fmt.Errorf("%w: SSH password is required", domain.ErrInvalidInput)
		}
		return passwordMethods(params.SecretData), nil
	case AuthPrivateKey:
		if params.SecretData == "" {
			return nil, fmt.Errorf("%w: SSH private key is required", domain.ErrInvalidInput)
		}
		var signer ssh.Signer
		var err error
		if params.Passphrase == "" {
			signer, err = ssh.ParsePrivateKey([]byte(params.SecretData))
		} else {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(params.SecretData), []byte(params.Passphrase))
		}
		if err != nil {
			return nil, fmt.Errorf("%w: parse SSH private key: %w", domain.ErrInvalidInput, err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported SSH authentication method %q", domain.ErrInvalidInput, params.AuthMethod)
	}
}

func classifyNetworkError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, domain.ErrTargetNotAllowed) {
		return err
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return domain.ErrConnectionRefused
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return domain.ErrNameNotResolved
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return domain.ErrConnectionTimeout
	}
	return fmt.Errorf("dial SSH target: %w", err)
}

type limitedBuffer struct {
	mu        sync.Mutex
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buffer.Write(p[:remaining])
			b.truncated = true
		} else {
			_, _ = b.buffer.Write(p)
		}
	} else if len(p) != 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := b.buffer.String()
	if b.truncated {
		result += TruncationMarker
	}
	return result
}

func (b *limitedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}
