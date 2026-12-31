package executor

import (
	"bytes"
	"context"
	"crypto"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Runner runs one fixed command on a host over the pinned-host-key channel
// and returns its standard output; the SSH connector implements it.
type Runner interface {
	RunExecutor(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, command string, stdin io.Reader) (string, error)
}

// The errors of an install, as the dispatchers know them.
var (
	ErrChecksumMismatch = resource.ErrExecutorChecksumMismatch
	ErrUnsupported      = resource.ErrExecutorUnsupported
	ErrInstall          = resource.ErrExecutorInstall
)

// installTimeout bounds one check and upload.
const installTimeout = 5 * time.Minute

var (
	rootPattern    = regexp.MustCompile(`^/[A-Za-z0-9._/-]{0,255}$`)
	versionPattern = regexp.MustCompile(`protocol v([0-9]{1,4})\)`)
)

// Installer makes sure a host holds the verified executor and records what it
// found.
type Installer struct {
	release *Release
	runner  Runner
	records resource.HostExecutorRepository
	signer  crypto.Signer
	now     func() time.Time
}

// NewInstaller builds an installer for release. signer is the controller's
// signing key, an Ed25519 key.
func NewInstaller(release *Release, runner Runner, records resource.HostExecutorRepository, signer crypto.Signer) (*Installer, error) {
	if release == nil || runner == nil || records == nil || signer == nil {
		return nil, errors.New("executor installer requires a release, a runner, persistence and a signing key")
	}
	return &Installer{release: release, runner: runner, records: records, signer: signer, now: time.Now}, nil
}

// Ensure checks the executor on the host and uploads it when it is missing or
// wrong. It is called before every start. changed reports that the recorded
// state of the Host differs from before. After resource.ErrNoAnswer it can be
// called again.
func (i *Installer) Ensure(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (changed bool, err error) {
	root, err := stateRoot(profile)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	amd64, arm64 := i.release.builds["amd64"], i.release.builds["arm64"]
	reply, err := i.run(ctx, host, profile, operationID, checkScript, nil, root, i.release.Version, amd64.sum, arm64.sum)
	if err != nil {
		return false, err
	}
	mismatch := reply["state"] == "mismatch"
	if mismatch || reply["state"] == "missing" {
		wanted, ok := i.release.builds[reply["arch"]]
		if !ok {
			return false, fmt.Errorf("%w: unexpected platform reply", ErrInstall)
		}
		reply, err = i.run(ctx, host, profile, operationID, installScript, bytes.NewReader(wanted.archive), root, i.release.Version, wanted.sum,
			wanted.from(), wanted.length())
		if err != nil {
			return false, err
		}
	}
	record := resource.HostExecutor{WorkspaceID: host.Metadata.WorkspaceID, HostID: host.Metadata.ID,
		HostGeneration: host.Metadata.Generation, CheckedAt: i.now().UTC()}
	switch reply["state"] {
	case "ready":
		match := versionPattern.FindStringSubmatch(reply["version_line"])
		protocol, atoiErr := 0, errors.New("no protocol")
		if match != nil {
			protocol, atoiErr = strconv.Atoi(match[1])
		}
		if atoiErr != nil {
			record.State = resource.ExecutorCannotRun
			break
		}
		record.Protocol = protocol
		record.Version = i.release.Version
		record.State = resource.ExecutorInstalled
		// ADR-075 §2: the controller works with protocol N and N-1.
		if record.Protocol != agentv1.ProtocolVersion && record.Protocol != agentv1.ProtocolVersion-1 {
			record.State = resource.ExecutorProtocolUnsupported
		}
	case "platform_unsupported":
		record.State = resource.ExecutorPlatformUnsupported
	case "cannot_run":
		record.State = resource.ExecutorCannotRun
	case "noexec":
		record.State = resource.ExecutorNoExec
	case "directory_unusable":
		record.State = resource.ExecutorDirectoryUnusable
	case "tool_missing":
		record.State = resource.ExecutorToolMissing
	default:
		// upload_failed, upload_corrupt or no usable reply.
		return false, ErrInstall
	}
	changed, err = i.records.SaveHostExecutor(ctx, record)
	switch {
	case err != nil && mismatch:
		// Not marked as one to repeat: the build is replaced by now, and
		// another check would hide that the Host held a changed file.
		return false, fmt.Errorf("%w; record Host executor: %w", ErrChecksumMismatch, err)
	case err != nil:
		return false, fmt.Errorf("record Host executor: %w", resource.NoAnswer(err))
	case record.State != resource.ExecutorInstalled:
		return changed, fmt.Errorf("%w: %s", ErrUnsupported, record.State)
	case mismatch:
		return changed, ErrChecksumMismatch
	}
	return changed, nil
}

// run sends one fixed script with validated arguments and parses its reply.
// Lines before it, such as a shell start-up message, are ignored.
func (i *Installer) run(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, script string,
	stdin io.Reader, args ...string) (map[string]string, error) {
	command := quote(append([]string{"sh", "-c", script, "machinarchy-executor"}, args...)...)
	out, err := i.runner.RunExecutor(ctx, host, profile, operationID, command, stdin)
	if err != nil {
		return nil, err
	}
	reply := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			reply[key] = value
		}
	}
	return reply, nil
}

// quote renders a fixed script and its validated arguments as one command line
// for the login shell. Nothing a caller typed goes through it.
func quote(words ...string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}
