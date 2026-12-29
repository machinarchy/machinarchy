package hostaccess

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

type ProfileReader interface {
	GetAccessProfile(context.Context, domain.WorkspaceID, resource.ID) (*resource.AccessProfile, error)
	GetAccessProfileRevision(context.Context, domain.WorkspaceID, resource.ID, uint64) (*resource.AccessProfileRevision, error)
}

// AccessChecker resolves the latest profile revision and verifies that the
// managed Host can authenticate to its endpoint. It performs no remote mutation.
type AccessChecker struct {
	agentGraceUntil time.Time
	profiles        ProfileReader
	connector       HostConnector
	defaultPolicy   resource.HostKeyPolicy
	rescanInterval  time.Duration
	now             func() time.Time
	// agents reports the agent bound to an agent-connector Host; nil when
	// the agent gateway is off.
	agents AgentBindings
	// executors reads what is known about the executor of SSH Hosts.
	executors ExecutorRecords
	// rootExecutors reads what is known about the root executor service.
	rootExecutors RootExecutorRecords
}

// ExecutorRecords reads the recorded executor of a Host (ADR-075 §2).
type ExecutorRecords interface {
	GetHostExecutor(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostExecutor, error)
}

// WithExecutorRecords adds the Executor condition to verified SSH Hosts.
func WithExecutorRecords(records ExecutorRecords) Option {
	return func(r *AccessChecker) { r.executors = records }
}

// RootExecutorRecords reads the recorded root executor of a Host (ADR-075 §4).
type RootExecutorRecords interface {
	GetHostRootExecutor(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostRootExecutor, error)
}

// WithRootExecutorRecords adds the RootExecutor condition to Ready Hosts that
// a privileged task has run on.
func WithRootExecutorRecords(records RootExecutorRecords) Option {
	return func(r *AccessChecker) { r.rootExecutors = records }
}

// AgentBindings finds the agent bound to a managed host (ADR-057).
type AgentBindings interface {
	HostAgent(ctx context.Context, workspaceID domain.WorkspaceID, hostID string) (*resource.Agent, error)
}

// WithAgentBindings lets agent-connector Hosts report whether their agent
// is enrolled and connected.
func WithAgentBindings(bindings AgentBindings) Option {
	return func(r *AccessChecker) { r.agents = bindings }
}

// WithAgentGrace keeps a Host ready whose agent has no live lease until the
// given time: right after a start the agents had no time to come back.
func WithAgentGrace(until time.Time) Option {
	return func(r *AccessChecker) { r.agentGraceUntil = until }
}

// DefaultHostKeyRescanInterval is how long a host-key scan is reused. Every
// scan connection ends before authentication, and OpenSSH 9.8+
// (PerSourcePenalties "noauth") blocks addresses that make many of those, so
// a Host waiting for approval must not be rescanned on every retry.
const DefaultHostKeyRescanInterval = 10 * time.Minute

// Option configures a AccessChecker.
type Option func(*AccessChecker)

// WithDefaultHostKeyPolicy sets the policy for profiles that do not choose
// one (MACHINARCHY_SSH_HOST_KEY_POLICY). Without it, keys need approval.
func WithDefaultHostKeyPolicy(policy resource.HostKeyPolicy) Option {
	return func(r *AccessChecker) { r.defaultPolicy = policy }
}

// WithHostKeyRescanInterval overrides DefaultHostKeyRescanInterval.
func WithHostKeyRescanInterval(interval time.Duration) Option {
	return func(r *AccessChecker) { r.rescanInterval = interval }
}

func NewAccessChecker(profiles ProfileReader, connector HostConnector, options ...Option) (*AccessChecker, error) {
	if profiles == nil || connector == nil {
		return nil, errors.New("managed Host reconciler requires profile storage and a connector")
	}
	r := &AccessChecker{profiles: profiles, connector: connector, defaultPolicy: resource.HostKeyPolicyApprove,
		rescanInterval: DefaultHostKeyRescanInterval, now: time.Now}
	for _, option := range options {
		option(r)
	}
	return r, nil
}

// ReconcileHost verifies a Host, first establishing trust in its SSH host
// keys according to the profile's policy (AUDIT/10b §2):
//   - no trusted keys yet: scan them before any authentication, then pin
//     them (tofu) or wait for an owner (approve); pinned waits for a spec
//     change and never scans;
//   - trusted keys that the host no longer presents: HostKeyChanged, with no
//     authentication attempt and no automatic replacement.
func (r *AccessChecker) ReconcileHost(ctx context.Context, host *resource.Host) (resource.HostObservation, error) {
	phase := resource.HostActive
	conditions := []resource.Condition{
		{Type: "Ready", Status: resource.ConditionFalse, Reason: "AccessNotVerified"},
		{Type: "Reachable", Status: resource.ConditionFalse, Reason: "ConnectionFailed"},
		{Type: "Configured", Status: resource.ConditionTrue, Reason: "ConfigurationPresent"},
	}
	if host.Spec.AccessProfileID == "" {
		conditions[0].Reason, conditions[1].Status, conditions[1].Reason = "AccessProfileRequired", resource.ConditionUnknown, "AccessProfileRequired"
		conditions[2].Status, conditions[2].Reason = resource.ConditionFalse, "AccessProfileRequired"
		return observation(phase, conditions, nil), nil
	}
	profile, err := r.profiles.GetAccessProfile(ctx, host.Metadata.WorkspaceID, host.Spec.AccessProfileID)
	if err != nil || profile.DeletedAt != nil {
		conditions[0].Reason, conditions[1].Reason, conditions[2].Status, conditions[2].Reason = "AccessProfileUnavailable", "AccessProfileUnavailable", resource.ConditionFalse, "AccessProfileUnavailable"
		return observation(phase, conditions, nil), nil //nolint:nilerr // the failure is reported as a condition
	}
	revision, err := r.profiles.GetAccessProfileRevision(ctx, host.Metadata.WorkspaceID, profile.ID, profile.CurrentRevision)
	if err != nil || !revision.Spec.Enabled {
		conditions[0].Reason, conditions[1].Status, conditions[1].Reason = "AccessProfileDisabled", resource.ConditionUnknown, "AccessProfileDisabled"
		conditions[2].Status, conditions[2].Reason = resource.ConditionFalse, "AccessProfileDisabled"
		return observation(phase, conditions, nil), nil //nolint:nilerr // the failure is reported as a condition
	}
	if revision.Spec.Connector == resource.ConnectorAgent {
		return r.reconcileAgentHost(ctx, host, phase, conditions), nil
	}
	policy := revision.Spec.EffectiveHostKeyPolicy(r.defaultPolicy)
	trusted := len(host.Spec.AccessTarget.Trust) > 0
	scanner, canScan := r.connector.(HostKeyScanner)
	if !trusted && policy != resource.HostKeyPolicyCA {
		if policy == resource.HostKeyPolicyPinned || !canScan {
			conditions[0].Reason, conditions[0].Message = "HostKeyNotTrusted", "no trusted host key; set spec.accessTarget.trust"
			conditions[1].Status, conditions[1].Reason = resource.ConditionUnknown, "HostKeyNotTrusted"
			return stoppedAt(resource.CheckSteps(resource.CheckStepHostKey, "HostKeyNotTrusted", false), phase, conditions, nil), nil
		}
		keys, scanned, err := r.scan(ctx, scanner, host)
		if err != nil {
			conditions[0].Reason, conditions[1].Reason = failureReason(err), reachableReason(err)
			conditions[0].Message = failureMessage(err)
			return stoppedAt(failedSteps(err, conditions[0].Reason), phase, conditions, nil), nil
		}
		conditions[1].Status, conditions[1].Reason = resource.ConditionTrue, "Reachable"
		if policy == resource.HostKeyPolicyTOFU {
			conditions[0].Reason, conditions[0].Message = "HostKeyTrusting", "pinning the host keys seen on first contact"
			result := stoppedAt(scannedSteps("HostKeyTrusting", keys, scanned == nil), phase, conditions, scanned)
			result.TrustHostKeys = fingerprints(keys)
			return result, nil
		}
		conditions[0].Reason = "HostKeyPendingApproval"
		conditions[0].Message = "an owner must approve the host keys: machinarchy hosts trust " + host.Metadata.Name +
			" (" + strings.Join(fingerprints(keys), ", ") + ")"
		return stoppedAt(scannedSteps("HostKeyPendingApproval", keys, scanned == nil), phase, conditions, scanned), nil
	}
	if err := r.connector.Verify(ctx, host, revision); err != nil {
		conditions[0].Reason = failureReason(err)
		conditions[1].Reason = reachableReason(err)
		conditions[0].Message = failureMessage(err)
		if errors.Is(err, ErrHostKey) && canScan {
			// Record what the host presents now, so an owner can compare.
			if keys, scanned, scanErr := r.scan(ctx, scanner, host); scanErr == nil {
				conditions[1].Status, conditions[1].Reason = resource.ConditionTrue, "Reachable"
				if trusted {
					conditions[0].Reason = "HostKeyChanged"
					conditions[0].Message = fmt.Sprintf("the host presents %s; trusted: %s. Nothing was sent to it. If the change is expected: machinarchy hosts trust %s --replace",
						strings.Join(fingerprints(keys), ", "), strings.Join(host.Spec.AccessTarget.Trust, ", "), host.Metadata.Name)
				} else {
					conditions[0].Reason, conditions[0].Message = "HostKeyNotTrusted", "the host certificate is not signed by a trusted authority"
				}
				return stoppedAt(scannedSteps(conditions[0].Reason, keys, false), phase, conditions, scanned), nil
			}
		}
		return stoppedAt(failedSteps(err, conditions[0].Reason), phase, conditions, nil), nil
	}
	conditions[0].Status, conditions[0].Reason = resource.ConditionTrue, "SSHVerified"
	conditions[1].Status, conditions[1].Reason = resource.ConditionTrue, "Reachable"
	steps := resource.CheckSteps("", "", true)
	if condition, at, ok := r.executorCondition(ctx, host); ok {
		conditions = append(conditions, condition)
		steps = withExecutor(steps, condition, at)
	}
	if condition, ok := r.rootExecutorCondition(ctx, host); ok {
		conditions = append(conditions, condition)
	}
	return stoppedAt(steps, phase, conditions, nil), nil
}

// rootExecutorCondition says what the last privileged task found on the Host.
// A Host none has run on, or whose spec changed since, has none. It reads the
// store only: probes send nothing privileged.
func (r *AccessChecker) rootExecutorCondition(ctx context.Context, host *resource.Host) (resource.Condition, bool) {
	condition := resource.Condition{Type: "RootExecutor", Status: resource.ConditionFalse}
	if r.rootExecutors == nil {
		return condition, false
	}
	record, err := r.rootExecutors.GetHostRootExecutor(ctx, host.Metadata.WorkspaceID, host.Metadata.ID)
	if err != nil || record.HostGeneration != host.Metadata.Generation {
		return condition, false
	}
	switch record.State {
	case resource.RootExecutorPresent:
		condition.Status, condition.Reason = resource.ConditionTrue, "RootExecutorPresent"
		if record.Version != "" {
			condition.Message = "root executor " + record.Version
		}
	case resource.RootExecutorMissing:
		condition.Reason, condition.Message = "RootExecutorMissing", "privileged tasks are refused: the host has no root executor service"
	case resource.RootExecutorDenied:
		condition.Reason, condition.Message = "RootExecutorDenied", "privileged tasks are refused: the user is not in the machinarchy-exec group"
	default:
		return condition, false
	}
	return condition, true
}

// executorCondition says whether the Host holds the executor, or why it
// cannot (ADR-075 §6). A Host no task has run on, or whose spec changed
// since, has none. It reads the store only; the time is that of the run.
func (r *AccessChecker) executorCondition(ctx context.Context, host *resource.Host) (resource.Condition, time.Time, bool) {
	condition := resource.Condition{Type: "Executor", Status: resource.ConditionFalse}
	if r.executors == nil {
		return condition, time.Time{}, false
	}
	record, err := r.executors.GetHostExecutor(ctx, host.Metadata.WorkspaceID, host.Metadata.ID)
	if err != nil || record.HostGeneration != host.Metadata.Generation {
		return condition, time.Time{}, false
	}
	switch record.State {
	case resource.ExecutorInstalled:
		condition.Status, condition.Reason = resource.ConditionTrue, "ExecutorInstalled"
		condition.Message = fmt.Sprintf("executor %s, protocol %d", record.Version, record.Protocol)
	case resource.ExecutorPlatformUnsupported:
		condition.Reason, condition.Message = "ExecutorPlatformUnsupported", "inventory only: the executor needs Linux amd64 or arm64"
	case resource.ExecutorCannotRun:
		condition.Reason, condition.Message = "ExecutorCannotRun", "inventory only: the host cannot run the executor binary"
	case resource.ExecutorNoExec:
		condition.Reason, condition.Message = "ExecutorStateDirectoryNoExec", "inventory only: the state directory is mounted noexec"
	case resource.ExecutorDirectoryUnusable:
		condition.Reason, condition.Message = "ExecutorStateDirectoryUnusable", "inventory only: the login user needs an owner-only state directory"
	case resource.ExecutorToolMissing:
		condition.Reason, condition.Message = "ExecutorToolMissing", "inventory only: the host needs sha256sum, gzip and mktemp"
	case resource.ExecutorProtocolUnsupported:
		condition.Reason = "ExecutorProtocolUnsupported"
		condition.Message = fmt.Sprintf("executor %s speaks protocol %d, which this controller does not support", record.Version, record.Protocol)
	default:
		return condition, time.Time{}, false
	}
	return condition, record.CheckedAt, true
}

// reconcileAgentHost: a Host reached through its agent is Ready while the
// agent bound to it holds a live lease. Nothing is sent to the host.
func (r *AccessChecker) reconcileAgentHost(ctx context.Context, host *resource.Host, phase resource.HostPhase, conditions []resource.Condition) resource.HostObservation {
	if r.agents == nil {
		conditions[0].Reason, conditions[0].Message = "AgentGatewayDisabled", "this controller does not run the agent gateway"
		conditions[1].Status, conditions[1].Reason = resource.ConditionUnknown, "AgentGatewayDisabled"
		return observation(phase, conditions, nil)
	}
	agent, err := r.agents.HostAgent(ctx, host.Metadata.WorkspaceID, string(host.Metadata.ID))
	if err == nil && !agent.Connected(r.now()) && agent.RevokedAt == nil && r.now().Before(r.agentGraceUntil) && heldByAgent(host) {
		return observation(host.Status.Phase, host.Status.Conditions, nil)
	}
	switch {
	case errors.Is(err, resource.ErrHostNotBound):
		conditions[0].Reason = "AgentNotEnrolled"
		conditions[0].Message = "no agent is bound to this host; issue an enrolment token with hostId " + string(host.Metadata.ID)
		conditions[1].Status, conditions[1].Reason = resource.ConditionUnknown, "AgentNotEnrolled"
	case err != nil:
		conditions[0].Reason, conditions[1].Reason = "AgentBindingUnavailable", "AgentBindingUnavailable"
	case agent.RevokedAt == nil && !agent.Connected(r.now()) && agent.ClockOffAt != nil && r.now().Sub(*agent.ClockOffAt) < clockSaidFor:
		conditions[0].Reason, conditions[0].Message = "AgentClockWrong", clockMessage(agent.ClockOff)
		conditions[1].Reason = "AgentClockWrong"
	case !agent.Connected(r.now()):
		conditions[0].Reason, conditions[0].Message = "AgentDisconnected", "agent "+agent.ID+" has no live lease"
		conditions[1].Reason = "AgentDisconnected"
	case agent.SharedSince != nil:
		conditions[0].Reason = "AgentOnTwoMachines"
		conditions[0].Message = sharedMessage(agent)
		conditions[1].Status, conditions[1].Reason = resource.ConditionTrue, "AgentOnTwoMachines"
	default:
		conditions[0].Status, conditions[0].Reason, conditions[0].Message = resource.ConditionTrue, "AgentConnected", "agent "+agent.ID
		conditions[1].Status, conditions[1].Reason = resource.ConditionTrue, "AgentConnected"
		if condition, ok := r.rootExecutorCondition(ctx, host); ok {
			conditions = append(conditions, condition)
		}
	}
	return observation(phase, conditions, nil)
}

// heldByAgent reports that the Host's stored state rests on a live agent.
func heldByAgent(host *resource.Host) bool {
	reason := resource.ReadyReason(host.Status.Conditions)
	return reason == "AgentConnected" || reason == "AgentOnTwoMachines"
}

// clockSaidFor is how long after the last refused renewal a Host still says
// that its clock is wrong: an agent that runs is refused far more often.
const clockSaidFor = 3 * time.Minute

// clockMessage says how far the clock of a Host is off and how to set it.
func clockMessage(off time.Duration) string {
	direction := "ahead of"
	if off < 0 {
		off, direction = -off, "behind"
	}
	return "the clock of this host is " + off.Round(time.Second).String() + " " + direction +
		" the server's, so its agent is refused; set it, for example with `sudo timedatectl set-ntp true`"
}

// sharedMessage says since when two machines use an identity and where they
// are, in an order that does not change with whoever renewed last.
func sharedMessage(agent *resource.Agent) string {
	addresses := slices.DeleteFunc([]string{agent.Address, agent.OtherAddress}, func(a string) bool { return a == "" })
	slices.Sort(addresses)
	message := "two machines use the identity of agent " + agent.ID + " since " + agent.SharedSince.UTC().Format(time.RFC3339)
	if addresses = slices.Compact(addresses); len(addresses) > 0 {
		message += ", at " + strings.Join(addresses, " and ")
	}
	return message + "; it gets no work until an owner has settled it"
}

// scan returns the host's keys, reusing the last scan while it is recent,
// was made for the current generation (an endpoint change bumps it) and
// shows none of the trusted keys (a scan that still shows them predates a
// key change). scanned is non-nil only for a new scan, so a reused result
// does not refresh LastSeenAt and the reuse window cannot extend itself.
func (r *AccessChecker) scan(ctx context.Context, scanner HostKeyScanner, host *resource.Host) (keys, scanned []resource.ObservedHostKey, err error) {
	if cached := host.Status.ObservedHostKeys; len(cached) > 0 && r.rescanInterval > 0 &&
		host.Status.ObservedGeneration == host.Metadata.Generation {
		fresh := true
		for _, key := range cached {
			if key.LastSeenAt.IsZero() || r.now().Sub(key.LastSeenAt) >= r.rescanInterval || slices.Contains(host.Spec.AccessTarget.Trust, key.Fingerprint) {
				fresh = false
				break
			}
		}
		if fresh {
			return cached, nil, nil
		}
	}
	keys, err = scanner.ScanHostKeys(ctx, host)
	return keys, keys, err
}

func observation(phase resource.HostPhase, conditions []resource.Condition, keys []resource.ObservedHostKey) resource.HostObservation {
	return resource.HostObservation{Phase: phase, Conditions: conditions, ObservedHostKeys: keys}
}

// stoppedAt is an observation that says how far the check came.
func stoppedAt(steps []resource.CheckStep, phase resource.HostPhase, conditions []resource.Condition, keys []resource.ObservedHostKey) resource.HostObservation {
	result := observation(phase, conditions, keys)
	result.Steps = steps
	return result
}

func fingerprints(keys []resource.ObservedHostKey) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key.Fingerprint)
	}
	return out
}

// extraQuestionMessage explains a password login that asks for more.
const extraQuestionMessage = "the server asked for more than the password, such as a one-time code, " +
	"which Machinarchy does not answer; use an SSH key, or a login that needs only the password"

// failureMessage says which network rule refused a target and what to change,
// so an owner is not left guessing at a network fault. A login that asks for
// more than the password has its own message.
func failureMessage(err error) string {
	if errors.Is(err, domain.ErrSSHExtraQuestion) {
		return extraQuestionMessage
	}
	if !errors.Is(err, domain.ErrTargetNotAllowed) {
		return ""
	}
	var refusal *netpolicy.Refusal
	if errors.As(err, &refusal) {
		return refusal.Advice()
	}
	return "the server's network rules do not allow this address or port"
}

// reachableReason is failureReason for the Reachable condition, which also
// says whether silence was seen: a server that took the connection is not
// silent, and a check that never dialed saw nothing.
func reachableReason(err error) string {
	reason := failureReason(err)
	if reason != "ConnectionFailed" && reason != "ConnectionTimedOut" {
		return reason
	}
	var undialed notDialed
	var at stepError
	switch {
	case errors.As(err, &undialed):
		return "NotDialed"
	case errors.As(err, &at) && (at.step == resource.CheckStepHostKey || at.step == resource.CheckStepLogin):
		return "HandshakeFailed"
	}
	return reason
}

func failureReason(err error) string {
	switch {
	case errors.Is(err, domain.ErrTargetNotAllowed):
		return "TargetNotAllowed"
	case errors.Is(err, ErrUnavailable):
		return "AccessUnavailable"
	case errors.Is(err, ErrCapacity):
		return "ConnectorAtCapacity"
	case errors.Is(err, ErrConnection):
		return "ConnectionFailed"
	case errors.Is(err, ErrHostKey):
		return "HostKeyRejected"
	case errors.Is(err, ErrAuth):
		return "AuthenticationFailed"
	case errors.Is(err, ErrTimeout):
		return "ConnectionTimedOut"
	case errors.Is(err, ErrRefused):
		return "ConnectionRefused"
	case errors.Is(err, ErrNameUnknown):
		return "HostNameNotResolved"
	default:
		return "ConnectionFailed"
	}
}
