package shared

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// Plain readiness values (spec 3.8.1).
const (
	StatusReady     = "ready"
	StatusKey       = "waiting for key approval"
	StatusKeyChange = "key changed"
	StatusChecking  = "checking"
	StatusNoConnect = "cannot connect"
	StatusAttention = "needs attention"
)

var (
	LabelKeyPattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._/-]*[A-Za-z0-9])?$`)
	LabelValuePattern = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?)?$`)
	ReservedLabelKeys = map[string]bool{"id": true, "name": true, "hostname": true, "address": true,
		"status": true, "environment": true, "connection": true}
)

// unreachable lists the reasons of internal/hostaccess for a host that was not
// reached. web/src/status.ts holds the same list; both are tested against
// testdata/host-reasons.json.
var unreachable = map[string]bool{
	"ConnectionFailed": true, "ConnectionRefused": true, "ConnectionTimedOut": true,
	"HostNameNotResolved": true, "TargetNotAllowed": true,
	"AgentDisconnected": true,
	"AgentClockWrong":   true,
}

// hostReadiness maps a host's conditions and phase to a plain status and the
// raw reason of its Ready condition.
func HostReadiness(host api.Host) (status, reason string) {
	var ready *api.Condition
	for i := range host.Status.Conditions {
		if host.Status.Conditions[i].Type == "Ready" {
			ready = &host.Status.Conditions[i]
		}
	}
	if ready == nil {
		return StatusChecking, ""
	}
	reason = ready.Reason
	switch {
	case ready.Status == "True":
		return StatusReady, reason
	case reason == "HostKeyPendingApproval":
		return StatusKey, reason
	case reason == "HostKeyChanged":
		return StatusKeyChange, reason
	case host.Status.Phase == "Pending" || reason == "NotObserved" || reason == "ProbePending":
		return StatusChecking, reason
	case unreachable[reason]:
		return StatusNoConnect, reason
	default:
		return StatusAttention, reason
	}
}

func ValueOrDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

// confirmProtectedEnv applies the guard: the env's name is typed on a
// terminal or given with --confirm-env. Nothing is asked for an unprotected
// env. A confirmed env is remembered, so the API client sends it for the
// server to check (a server-held env is refused without it).
func ConfirmProtectedEnv(f *cli.Factory, env string, protected bool) error {
	if err := CheckProtectedConfirmation(f, env, protected); err != nil {
		return err
	}
	if !protected {
		return nil
	}
	if slices.Contains(f.ConfirmEnvs(), env) {
		f.NoteConfirmedEnv(env)
		return nil
	}
	answer, err := f.Prompter().Line(fmt.Sprintf("%q is a protected env. Type its name to continue", sanitize.Line(env)), "")
	if err != nil || strings.TrimSpace(answer) != env {
		return clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
	}
	f.NoteConfirmedEnv(env)

	return nil
}
