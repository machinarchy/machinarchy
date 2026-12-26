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

func (p *preparingExecutor) Look(_ context.Context, _ *resource.Host, profile *resource.AccessProfileRevision, _ string) (resource.ExecutorLook, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.profiles = append(p.profiles, profile.ProfileID)
	if p.prepareErr != nil {
		return resource.ExecutorLook{}, p.prepareErr
	}
	return resource.NewExecutorLook(true, true, "# <mine>\nexecutor.probe\n"), nil
}

// A look logs in with the Host's own profile and ends with the list.
func TestExecutorLookDispatch(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err   error
		state resource.TargetState
		class resource.ErrorClass
	}{
		"read":       {state: resource.TargetSucceeded},
		"unreadable": {err: executor.ErrAllowListUnreadable, state: resource.TargetFailed, class: "allow_list_unreadable"},
		"agent":      {err: executor.ErrAgentInstalled, state: resource.TargetFailed, class: "agent_installed"},
		"platform":   {err: executor.ErrUnsupported, state: resource.TargetFailed, class: "executor_unsupported"},
		"auth":       {err: hostaccess.ErrAuth, state: resource.TargetFailed, class: "authentication_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCapabilityEnv(t)
			fake := &preparingExecutor{prepareErr: tc.err}
			e.executor = fake
			profile, revision, err := resource.NewAccessProfile(1, "own", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
				Username: "deploy", Authentication: resource.AuthenticationPassword, Enabled: true,
				Credential: resource.SecretReference{ID: "secret-own", Version: 1}}, 1, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.stores.ResourceProfiles.CreateAccessProfile(e.ctx, profile, revision); err != nil {
				t.Fatal(err)
			}
			e.profile = profile
			host := e.host("ssh-host", "")
			op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
				Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
					DisplayName: host.Metadata.Name, AccessProfileID: e.profile.ID, AccessProfileRevision: 1}},
				Task: resource.TaskSpec{Name: resource.TaskExecutorLook}}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
				t.Fatal(err)
			}
			e.start()
			got := target(e.waitTerminal(op.ID), host)
			e.stop()
			if got.State != tc.state || errorClass(got) != tc.class {
				t.Fatalf("target %s/%s, want %s/%s", got.State, errorClass(got), tc.state, tc.class)
			}
			if tc.err == nil {
				if look, err := resource.ParseExecutorLook(got.Result.Output); err != nil || look.List != "# <mine>\nexecutor.probe\n" {
					t.Fatalf("%q, %v", got.Result.Output, err)
				}
			}
			if len(fake.profiles) != 1 || fake.profiles[0] != e.profile.ID {
				t.Fatalf("logged in with %v", fake.profiles)
			}
		})
	}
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
		state  resource.TargetState
		class  resource.ErrorClass
		record resource.RootExecutorState
	}{
		"install":       {state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		"remove":        {remove: true, state: resource.TargetSucceeded, record: resource.RootExecutorMissing},
		"no sudo":       {err: executor.ErrSudoUnavailable, state: failed, class: "sudo_unavailable"},
		"systemd":       {err: executor.ErrNoSystemd, state: failed, class: "systemd_unavailable"},
		"checksum":      {err: executor.ErrChecksumMismatch, state: failed, class: "executor_checksum_mismatch"},
		"login":         {err: executor.ErrLoginUnknown, state: failed, class: "login_user_unknown"},
		"bad name":      {err: domain.ErrInvalidInput, state: failed, class: "login_user_unsupported"},
		"agent":         {err: executor.ErrAgentInstalled, state: failed, class: "agent_installed"},
		"step":          {err: executor.ErrPrepareFailed, state: failed, class: "prepare_failed"},
		"changed":       {err: executor.ErrAllowListChanged, state: failed, class: "allow_list_changed"},
		"unsafe list":   {err: executor.ErrAllowListUnreadable, state: failed, class: "allow_list_unreadable"},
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
			lines := []resource.AllowLine{{Line: "executor.probe", From: resource.AllowFromPerson}}
			if tc.remove {
				lines = nil
			}
			list, err := resource.NewPrepareList(resource.NewExecutorLook(true, true, "system.facts\n"), lines, nil, tc.remove)
			if err != nil {
				t.Fatal(err)
			}
			list.Hosts = []resource.ID{host.Metadata.ID}
			input := resource.PrepareInput{Profile: sudo.ID, Look: sudo.ID, Lists: []resource.PrepareList{list}, Remove: tc.remove,
				Assignments: []resource.PrepareAssignment{{ID: sudo.ID, Name: "motd", Revision: 4}}}
			_, after, _, _ := input.ForHost(host.Metadata.ID)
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
			if err := op.Approve(2, time.Now()); err != nil {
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
			if len(fake.got) != 1 || fake.got[0].LoginUser != "deploy" || fake.got[0].Remove != tc.remove ||
				fake.got[0].BeforeSum != list.BeforeSum || fake.got[0].AfterSum != list.AfterSum || fake.got[0].List != after || !strings.HasPrefix(after, "system.facts\n") {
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
				details["list_before"] != list.BeforeSum || details["list_after"] != list.AfterSum || details["assignments"] != "motd@4" ||
				(!tc.remove && (details["added"] != "executor.probe" || details["added_lines"] != "1")) {
				t.Fatalf("audit details %+v", details)
			}
			ended, err := e.stores.Audit.ListAuditEvents(e.ctx, 1, domain.AuditFilter{Action: domain.AuditExecutorPrepared})
			outcome := string(tc.class)
			switch {
			case tc.state == resource.TargetSucceeded:
				outcome = "done"
			case name == "auth":
				outcome = "failed"
			}
			if err != nil || len(ended) != 1 || ended[0].Details["outcome"] != outcome || ended[0].TargetID != string(host.Metadata.ID) {
				t.Fatalf("audit of the outcome %+v, %v, want %s", ended, err, outcome)
			}
			if strings.Contains(fmt.Sprint(details), "secret-") {
				t.Fatalf("a credential reference is in the audit event: %+v", details)
			}
		})
	}
}
