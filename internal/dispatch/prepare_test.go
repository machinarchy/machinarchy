package dispatch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
)

type preparingExecutor struct {
	answeringExecutor
	prepareErr error
	// away is how many calls the database keeps from reaching the Host.
	away     int
	got      []executor.PrepareRequest
	profiles []resource.ID
}

func (p *preparingExecutor) Prepare(_ context.Context, host *resource.Host, profile *resource.AccessProfileRevision, _ string,
	request executor.PrepareRequest) (executor.PrepareResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.away > 0 {
		p.away--
		return executor.PrepareResult{}, errDatabaseAway
	}
	p.got = append(p.got, request)
	p.profiles = append(p.profiles, host.Spec.AccessProfileID, profile.ProfileID)
	written := executor.PrepareResult{Version: "v0.4.0", KeyFingerprint: "SHA256:key"}
	if err := request.Before(written); err != nil {
		return written, err
	}
	return written, p.prepareErr
}

// An approved executor.prepare logs in with the sudo profile, is audited before
// it changes anything and ends in a typed outcome (ADR-075 §4.4).
func TestExecutorPrepareDispatch(t *testing.T) {
	t.Parallel()
	failed := resource.TargetFailed
	for name, tc := range map[string]struct {
		remove bool
		err    error
		away   int
		note   string // confirmed by the only owner instead of approved
		state  resource.TargetState
		class  resource.ErrorClass
		record resource.RootExecutorState
	}{
		"install": {state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		"remove":  {remove: true, state: resource.TargetSucceeded, record: resource.RootExecutorMissing},
		// Nobody may let this through alone, so one that got this far still changes nothing (ADR-133).
		"confirmed":     {note: "the only owner", state: failed, class: resource.ErrorClassApprovalMissing},
		"no sudo":       {err: executor.ErrSudoUnavailable, state: failed, class: "sudo_unavailable"},
		"systemd":       {err: executor.ErrNoSystemd, state: failed, class: "systemd_unavailable"},
		"checksum":      {err: executor.ErrChecksumMismatch, state: failed, class: "executor_checksum_mismatch"},
		"login":         {err: executor.ErrLoginUnknown, state: failed, class: "login_user_unknown"},
		"bad name":      {err: domain.ErrInvalidInput, state: failed, class: "login_user_unsupported"},
		"agent":         {err: executor.ErrAgentInstalled, state: failed, class: "agent_installed"},
		"step":          {err: executor.ErrPrepareFailed, state: failed, class: "prepare_failed"},
		"auth":          {err: hostaccess.ErrAuth, state: failed, class: "authentication_failed"},
		"database away": {away: 2, state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		// The change was on its way when the database went: it is not sent again.
		"database away later": {err: fmt.Errorf("%w: %w", executor.ErrPrepareUnknown, errDatabaseAway), state: resource.TargetInterrupted, class: "outcome_unknown"},
		"unknown":             {err: fmt.Errorf("%w: %w", executor.ErrPrepareUnknown, hostaccess.ErrConnection), state: resource.TargetInterrupted, class: "outcome_unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCapabilityEnv(t)
			fake := &preparingExecutor{prepareErr: tc.err, away: tc.away}
			e.executor = fake
			newProfile := func(name, user string) (*resource.AccessProfile, resource.AccessProfileRevision) {
				profile, revision, err := resource.NewAccessProfile(1, name, "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
					Username: user, Authentication: resource.AuthenticationPassword, Enabled: true,
					Credential: resource.SecretReference{ID: "secret-" + name, Version: 1}}, 1, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if err := e.stores.ResourceProfiles.CreateAccessProfile(e.ctx, profile, revision); err != nil {
					t.Fatal(err)
				}
				return profile, revision
			}
			own, _ := newProfile("own", "deploy")
			sudo, sudoRevision := newProfile("sudo", "admin")
			e.profile = own // the Host is created on its own profile
			host := e.host("ssh-host", "")
			input := resource.PrepareInput{Profile: sudo.ID, Allow: []string{"executor.probe"}}
			if tc.remove {
				input = resource.PrepareInput{Profile: sudo.ID, Remove: true}
			}
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
				Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
					DisplayName: host.Metadata.Name, AccessProfileID: sudo.ID, AccessProfileRevision: sudoRevision.Revision}},
				Task: resource.TaskSpec{Name: resource.TaskExecutorPrepare, Input: raw, TimeoutSeconds: 30}}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := op.RequireApproval(time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
				t.Fatal(err)
			}
			expected := op.Revision
			if err := op.Release(2, time.Now(), tc.note); err != nil {
				t.Fatal(err)
			}
			if err := e.stores.Operations.(resource.OperationApprovalRepository).DecideOperationApproval(e.ctx, op, expected, nil); err != nil {
				t.Fatal(err)
			}
			e.start()
			got := target(e.waitTerminal(op.ID), host)
			if got.State != tc.state || errorClass(got) != tc.class {
				t.Fatalf("target %s/%s, want %s/%s", got.State, errorClass(got), tc.state, tc.class)
			}
			e.stop()
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if tc.note != "" {
				if len(fake.got) != 0 || len(fake.profiles) != 0 {
					t.Fatalf("a confirmed prepare logged in: %+v with %v", fake.got, fake.profiles)
				}
				return
			}
			if len(fake.got) != 1 || fake.got[0].LoginUser != "deploy" || fake.got[0].Remove != tc.remove {
				t.Fatalf("requests %+v", fake.got)
			}
			if fake.profiles[0] != sudo.ID || fake.profiles[1] != sudo.ID {
				t.Fatalf("logged in with %v, want the sudo profile", fake.profiles)
			}
			if state, _ := e.rootExecutor(host); state != tc.record {
				t.Fatalf("record %q, want %q", state, tc.record)
			}
			events, err := e.stores.Audit.ListAuditEvents(e.ctx, 1, domain.AuditFilter{Action: domain.AuditExecutorPrepare})
			if err != nil || len(events) != 1 {
				t.Fatalf("audit %v %v", events, err)
			}
			details := events[0].Details
			if events[0].TargetID != string(host.Metadata.ID) || details["key_fingerprint"] != "SHA256:key" ||
				details["executor_version"] != "v0.4.0" || details["login_user"] != "deploy" || details["approved_by"] != "2" ||
				details["allow"] != strings.Join(input.Allow, ",") {
				t.Fatalf("audit details %+v", details)
			}
			if strings.Contains(fmt.Sprint(details), "secret-") {
				t.Fatalf("a credential reference is in the audit event: %+v", details)
			}
		})
	}
}
