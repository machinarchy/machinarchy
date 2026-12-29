// Package hostaccess is how the controller reaches a managed Host over SSH. It
// resolves the credential for one connection, refuses a host whose key is not
// trusted or whose address the network policy forbids, and masks secrets in
// output. It also holds the Host check that proves a Host can be logged in to,
// or that its agent is alive, without changing anything on it.
package hostaccess

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
	"github.com/machinarchy/machinarchy/pkg/sshclient"
)

// The errors the connector returns, defined in the domain so that dispatchers
// need not import this adapter.
var (
	ErrUnavailable = resource.ErrHostAccessUnavailable
	ErrCapacity    = resource.ErrHostAccessCapacity
	ErrConnection  = resource.ErrSSHConnection
	ErrHostKey     = resource.ErrSSHHostKey
	ErrAuth        = resource.ErrSSHAuth
	ErrTimeout     = resource.ErrSSHTimeout
	ErrRefused     = resource.ErrSSHRefused
	ErrNameUnknown = resource.ErrSSHNameNotResolved
)

// HostConnector contains only the capability reconciliation needs. Tasks run
// through the executor (RunExecutor, ADR-075).
type HostConnector interface {
	Verify(context.Context, *resource.Host, *resource.AccessProfileRevision) error
}

type CredentialResolver interface {
	Resolve(context.Context, secrets.ResolutionRequest) ([]byte, error)
}

type SSHConnector struct {
	resolver CredentialResolver
	policy   func() netpolicy.Policy
	slots    chan struct{}
	timeout  time.Duration
	workload secrets.WorkloadID
	// keepalive checks the session of RunExecutor; 0 is off.
	keepalive time.Duration
}

// SetKeepalive makes RunExecutor check its session every interval, so that a
// quiet command is not dropped by the network and a dead connection ends. Call
// it before the connector is used.
func (c *SSHConnector) SetKeepalive(interval time.Duration) { c.keepalive = interval }

// NewSSHConnector builds a connector with a fixed network policy. Production
// uses NewSSHConnectorWithPolicyProvider so policy follows runtime
// configuration; this form serves tests and fixed deployments.
func NewSSHConnector(resolver CredentialResolver, policy netpolicy.Policy, maxConcurrent int, timeout time.Duration, workload secrets.WorkloadID) (*SSHConnector, error) {
	if resolver == nil || maxConcurrent < 1 || maxConcurrent > 1024 || timeout <= 0 ||
		(workload != secrets.WorkloadControlManager && workload != secrets.WorkloadDispatcher) {
		return nil, errors.New("SSH connector requires a resolver, bounded capacity, timeout, and workload identity")
	}
	return NewSSHConnectorWithPolicyProvider(resolver, func() netpolicy.Policy { return policy }, maxConcurrent, timeout, workload)
}

func NewSSHConnectorWithPolicyProvider(resolver CredentialResolver, policy func() netpolicy.Policy, maxConcurrent int, timeout time.Duration, workload secrets.WorkloadID) (*SSHConnector, error) {
	if resolver == nil || policy == nil || maxConcurrent < 1 || maxConcurrent > 1024 || timeout <= 0 ||
		(workload != secrets.WorkloadControlManager && workload != secrets.WorkloadDispatcher) {
		return nil, errors.New("SSH connector requires a resolver, policy provider, bounded capacity, timeout, and workload identity")
	}
	return &SSHConnector{resolver: resolver, policy: policy, slots: make(chan struct{}, maxConcurrent), timeout: timeout, workload: workload}, nil
}

func (c *SSHConnector) Verify(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision) error {
	params, cleanup, err := c.params(ctx, host, profile, "")
	if err != nil {
		return notDialed{err}
	}
	defer cleanup()
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.acquire(callCtx); err != nil {
		return notDialed{err}
	}
	defer c.release()
	if err := sshclient.TestConnection(callCtx, params); err != nil {
		return classifyStep(err)
	}
	return nil
}

// OutputMasker resolves the credential of the pinned profile revision and
// returns the masker for output read from this host. Wipe it after use.
func (c *SSHConnector) OutputMasker(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (*resource.OutputMasker, error) {
	params, cleanup, err := c.params(ctx, host, profile, operationID)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return resource.NewValuesMasker([][]byte{[]byte(params.SecretData)}), nil
}

// RunExecutor runs a fixed command of the executor package, with stdin as its
// standard input, and returns its standard output. A non-zero exit is not an
// error here: the executor reports refusals in its reply. Only
// connection-level failures are returned. The reply is not masked: output in
// it is encoded, and the caller masks it with OutputMasker.
func (c *SSHConnector) RunExecutor(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, command string, stdin io.Reader) (string, error) {
	params, cleanup, err := c.params(ctx, host, profile, operationID)
	if err != nil {
		return "", err
	}
	defer cleanup()
	params.Stdin = stdin
	params.Keepalive = c.keepalive
	return c.runCommand(ctx, params, command)
}

func (c *SSHConnector) runCommand(ctx context.Context, params sshclient.DialParams, command string) (string, error) {
	if !c.holdsSlot(ctx) {
		if err := c.acquire(ctx); err != nil {
			return "", err
		}
		defer c.release()
	}
	raw, runErr := sshclient.ExecuteRemoteCommandDetailed(ctx, params, command)
	if runErr != nil {
		if _, ok := sshclient.ExitStatus(runErr); ok {
			return raw.Stdout, nil
		}
		return "", classify(runErr)
	}
	if raw.Truncated {
		return "", fmt.Errorf("%w: executor reply exceeded the output cap", ErrConnection)
	}
	return raw.Stdout, nil
}

func (c *SSHConnector) params(ctx context.Context, host *resource.Host, revision *resource.AccessProfileRevision, operationID string) (sshclient.DialParams, func(), error) {
	if c == nil || host == nil || revision == nil || ctx == nil || !revision.Spec.Enabled ||
		host.Spec.Presence != resource.PresenceManaged || revision.WorkspaceID != host.Metadata.WorkspaceID ||
		host.Spec.AccessProfileID != revision.ProfileID || revision.Spec.Connector != resource.ConnectorSSH {
		return sshclient.DialParams{}, func() {}, ErrUnavailable
	}
	address, port, err := endpointOf(host)
	if err != nil {
		return sshclient.DialParams{}, func() {}, err
	}
	authorities, err := sshclient.ParseHostCertificateAuthorities(revision.Spec.HostCertificateAuthorities)
	if err != nil {
		return sshclient.DialParams{}, func() {}, ErrUnavailable
	}
	if len(host.Spec.AccessTarget.Trust) == 0 && len(authorities) == 0 {
		// Nothing to verify the host against: never authenticate blindly.
		return sshclient.DialParams{}, func() {}, ErrHostKey
	}
	policy := c.policy()
	if err := policy.CheckHost(address); err != nil {
		return sshclient.DialParams{}, func() {}, notAllowed(err)
	}
	request := secrets.ResolutionRequest{WorkloadID: c.workload, Ref: secrets.Ref{ID: revision.Spec.Credential.ID, Version: revision.Spec.Credential.Version},
		Purpose: secrets.PurposeSSHCredential, WorkspaceID: host.Metadata.WorkspaceID, AccessProfileID: string(revision.ProfileID),
		AccessProfileRevision: revision.Revision, HostID: string(host.Metadata.ID), OperationID: operationID}
	credential, err := c.resolver.Resolve(ctx, request)
	if errors.Is(err, resource.ErrNoAnswer) {
		// Nothing was dialled: the caller may ask again.
		return sshclient.DialParams{}, func() {}, fmt.Errorf("%w: %w", ErrUnavailable, resource.ErrNoAnswer)
	}
	if err != nil {
		return sshclient.DialParams{}, func() {}, ErrUnavailable
	}
	method := sshclient.AuthPassword
	if revision.Spec.Authentication == resource.AuthenticationPrivateKey {
		method = sshclient.AuthPrivateKey
	} else if revision.Spec.Authentication != resource.AuthenticationPassword {
		wipe(credential)
		return sshclient.DialParams{}, func() {}, ErrUnavailable
	}
	params := sshclient.DialParams{IP: address, Port: port, Username: revision.Spec.Username,
		AuthMethod: method, SecretData: string(credential), TrustedFingerprints: host.Spec.AccessTarget.Trust, TrustedKeyTypes: trustedKeyTypes(host),
		HostCertAuthorities: authorities, Dialer: policy.DialContext, HandshakeTimeout: policy.DialTimeout}
	return params, func() { wipe(credential); params.SecretData = "" }, nil
}

func (c *SSHConnector) acquire(ctx context.Context) error {
	select {
	case c.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ErrCapacity
		}
		return ctx.Err()
	}
}
func (c *SSHConnector) release() { <-c.slots }

func classify(err error) error {
	if err != nil && !errors.Is(err, context.Canceled) {
		// Errors from dialing carry addresses, never credentials. A host that
		// cannot be reached is a normal outcome (the run and the host status
		// say so), so this is Debug, not a warning per attempt.
		slog.Debug("ssh connection attempt failed", "error", err)
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrTimeout
	}
	var unknownHostKey *domain.ErrHostKeyUnknown
	if errors.As(err, &unknownHostKey) {
		return ErrHostKey
	}
	if errors.Is(err, domain.ErrSSHExtraQuestion) {
		return fmt.Errorf("%w: %w", ErrAuth, domain.ErrSSHExtraQuestion)
	}
	if errors.Is(err, domain.ErrAuthenticationFailed) {
		return ErrAuth
	}
	if errors.Is(err, domain.ErrTargetNotAllowed) {
		return notAllowed(err)
	}
	if errors.Is(err, domain.ErrConnectionRefused) {
		return ErrRefused
	}
	if errors.Is(err, domain.ErrConnectionTimeout) {
		return ErrTimeout
	}
	if errors.Is(err, domain.ErrNameNotResolved) {
		return ErrNameUnknown
	}
	return ErrConnection
}

// notAllowed keeps the rule that refused a target and drops the rest, which
// may name an address a hostname resolved to.
func notAllowed(err error) error {
	var refusal *netpolicy.Refusal
	if errors.As(err, &refusal) {
		return &netpolicy.Refusal{Rule: refusal.Rule}
	}
	return domain.ErrTargetNotAllowed
}

func wipe(value []byte) {
	for i := range value {
		value[i] = 0
	}
}

func endpointOf(host *resource.Host) (string, int, error) {
	address, portText, err := net.SplitHostPort(strings.TrimSpace(host.Spec.AccessTarget.Endpoint))
	if err != nil || strings.TrimSpace(address) == "" {
		return "", 0, ErrUnavailable
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, ErrUnavailable
	}
	return address, port, nil
}

// HostKeyScanner reads a host's SSH host keys without authenticating.
type HostKeyScanner interface {
	ScanHostKeys(context.Context, *resource.Host) ([]resource.ObservedHostKey, error)
}

// ScanHostKeys returns the host's keys as seen now. It resolves no
// credential and stops before authentication; the egress policy and the
// connector's concurrency limit apply.
func (c *SSHConnector) ScanHostKeys(ctx context.Context, host *resource.Host) ([]resource.ObservedHostKey, error) {
	if c == nil || ctx == nil || host == nil {
		return nil, ErrUnavailable
	}
	address, port, err := endpointOf(host)
	if err != nil {
		return nil, err
	}
	policy := c.policy()
	if err := policy.CheckHost(address); err != nil {
		return nil, notAllowed(err)
	}
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.acquire(callCtx); err != nil {
		return nil, err
	}
	defer c.release()
	keys, err := sshclient.ScanHostKeys(callCtx, sshclient.DialParams{IP: address, Port: port, Dialer: policy.DialContext,
		HandshakeTimeout: policy.DialTimeout})
	if err != nil {
		return nil, classifyStep(err)
	}
	now := time.Now().UTC()
	observed := make([]resource.ObservedHostKey, 0, len(keys))
	for _, key := range keys {
		observed = append(observed, resource.ObservedHostKey{Algorithm: key.Type(), Fingerprint: ssh.FingerprintSHA256(key), FirstSeenAt: now, LastSeenAt: now})
	}
	return observed, nil
}
