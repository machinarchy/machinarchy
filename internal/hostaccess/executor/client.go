package executor

import (
	"bytes"
	"context"
	"crypto"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ErrNoReply: the session ended without a reply from the executor, so what the
// request did is unknown.
var ErrNoReply = errors.New("no reply from the executor")

// requestLifetime bounds how long a signed request can be used (ADR-075 §3).
// The executor reads it right after it is sent.
const requestLifetime = 5 * time.Minute

// Exec signs request for host, sends it to the executor there and returns the
// reply (ADR-075 §1, §3). The command line holds only validated identifiers,
// the state root and checksums; everything else travels on standard input.
//
// The checksum is checked before every start. A host that lacks the pinned
// build gets it first (Ensure); until then the request has not been read, so
// sending it again starts nothing twice. Errors other than ErrNoReply and
// connection errors mean the request was not delivered.
//
// The caller sets OperationID, TargetID, Attempt, Action and the action's
// fields; Exec sets the rest.
func (i *Installer) Exec(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest) (agentv1.ExecReply, error) {
	return i.ExecSecrets(ctx, host, profile, operationID, request, nil)
}

// ExecSecrets is Exec for a privileged configuration task: secrets, the line
// of values its input binds, follows the request on standard input (ADR-079
// §3). nil sends none.
func (i *Installer) ExecSecrets(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest, secrets []byte) (agentv1.ExecReply, error) {
	var reply agentv1.ExecReply
	root, err := stateRoot(profile)
	if err != nil {
		return reply, err
	}
	hostID := string(host.Metadata.ID)
	if !agentv1.ValidIdentifier(hostID) {
		return reply, fmt.Errorf("%w: host ID", domain.ErrInvalidInput)
	}
	commandID, err := resource.NewResourceID()
	if err != nil {
		return reply, err
	}
	now := i.now().UTC()
	request.ProtocolVersion, request.CommandID, request.HostID = agentv1.ProtocolVersion, string(commandID), hostID
	request.IssuedAt, request.ExpiresAt = now, now.Add(requestLifetime)
	signer := i.signer
	// The key and the signature must be of the same key, also across a rotation.
	if rotating, ok := signer.(interface{ Snapshot() crypto.Signer }); ok {
		signer = rotating.Snapshot()
	}
	if signer == nil || signer.Public() == nil {
		return reply, fmt.Errorf("%w: no signing key", ErrInstall)
	}
	input, err := agentv1.SealExec(signer, &request)
	if err != nil {
		return reply, fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
	}
	if secrets != nil {
		if !request.Privileged {
			return reply, fmt.Errorf("%w: secret values go to privileged tasks only", domain.ErrInvalidInput)
		}
		if input, err = agentv1.AppendExecSecrets(input, secrets); err != nil {
			return reply, fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
		}
		defer clear(input)
	}
	amd64, arm64 := i.release.builds["amd64"], i.release.builds["arm64"]
	command := quote("sh", "-c", startScript, "machinarchy-executor", root, i.release.Version, amd64.sum, arm64.sum, hostID)
	var output string
	for attempt := 1; ; attempt++ {
		output, err = i.runner.RunExecutor(ctx, host, profile, operationID, command, bytes.NewReader(input))
		if err != nil {
			return reply, err
		}
		if !hasLine(output, notStarted) {
			break
		}
		if attempt > 1 {
			return reply, fmt.Errorf("%w: the installed build does not start", ErrInstall)
		}
		if _, err := i.Ensure(ctx, host, profile, operationID); err != nil {
			return reply, err
		}
	}
	reply, err = agentv1.ParseExecReply([]byte(output))
	if err == nil {
		err = reply.Validate()
	}
	if err != nil {
		return agentv1.ExecReply{}, fmt.Errorf("%w: %w", ErrNoReply, err)
	}
	if reply.CommandID != request.CommandID && (reply.CommandID != "" || reply.Refusal == nil) {
		return agentv1.ExecReply{}, fmt.Errorf("%w: reply to another request", ErrNoReply)
	}
	return reply, nil
}

func hasLine(output, line string) bool {
	for _, candidate := range strings.Split(output, "\n") {
		if candidate == line {
			return true
		}
	}
	return false
}

func stateRoot(profile *resource.AccessProfileRevision) (string, error) {
	root := ""
	if profile != nil && profile.Spec.Execution != nil {
		root = profile.Spec.Execution.StateRoot
	}
	if root != "" && (!rootPattern.MatchString(root) || strings.Contains(root, "..")) {
		return "", fmt.Errorf("%w: execution state root", domain.ErrInvalidInput)
	}
	return root, nil
}
