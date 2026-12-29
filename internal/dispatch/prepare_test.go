package dispatch_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	written := executor.PrepareResult{Version: "v0.4.0", KeyFingerprint: "SHA256:key", OtherLogins: []string{"olddeploy"}}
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
			// Only a list that was read is kept (ADR-133 §8).
			if lines, service := e.seenList(host); (tc.err == nil) != service || (tc.err == nil) != slices.Equal(lines, []string{"executor.probe"}) {
				t.Fatalf("kept %q, service %v", lines, service)
			}
			if len(fake.profiles) != 1 || fake.profiles[0] != e.profile.ID {
				t.Fatalf("logged in with %v", fake.profiles)
			}
		})
	}
}

// prepareRun is an approved executor.prepare for one Host, stored and not started.
type prepareRun struct {
	env       *capabilityEnv
	host      *resource.Host
	own, sudo *resource.AccessProfile
	list      resource.PrepareList
	after     string
	id        resource.ID
}

func newPrepareRun(t *testing.T, fake *preparingExecutor, look resource.ExecutorLook, lines []resource.AllowLine, remove bool,
	assignments []resource.PrepareAssignment, note string) prepareRun {
	t.Helper()
	return newPrepareRunWith(t, &resource.PrepareAccess{Name: "sudo", User: "admin", Revision: 1}, fake, look, lines, remove, assignments, note)
}

// newPrepareRunWith shows the approver access as the entry with sudo.
func newPrepareRunWith(t *testing.T, access *resource.PrepareAccess, fake *preparingExecutor, look resource.ExecutorLook, lines []resource.AllowLine, remove bool,
	assignments []resource.PrepareAssignment, note string) prepareRun {
	t.Helper()
	e := newCapabilityEnv(t)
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
	list, err := resource.NewPrepareList(look, lines, nil, remove)
	if err != nil {
		t.Fatal(err)
	}
	list.Hosts, list.Login = []resource.ID{host.Metadata.ID}, resource.PrepareLogin{User: "deploy", Profile: own.ID, Revision: 1}
	input := resource.PrepareInput{Profile: sudo.ID, Access: access, Look: sudo.ID, Lists: []resource.PrepareList{list}, Remove: remove, Assignments: assignments}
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
	if note != "" { // the store takes a confirmation from the only owner alone
		for _, statement := range []string{`INSERT INTO users (id, username, email, password_hash, created_at) VALUES (2, 'olga', 'olga@example.test', 'x', '2026-01-01T00:00:00Z')`,
			`INSERT INTO workspace_memberships (workspace_id, user_id, role, created_at) VALUES (1, 2, 'owner', '2026-01-01T00:00:00Z')`} {
			if _, err := e.stores.DB.ExecContext(e.ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := op.Release(2, time.Now(), note); err != nil {
		t.Fatal(err)
	}
	if err := e.stores.Operations.(resource.OperationApprovalRepository).DecideOperationApproval(e.ctx, op, expected, nil); err != nil {
		t.Fatal(err)
	}
	return prepareRun{env: e, host: host, own: own, sudo: sudo, list: list, after: after, id: op.ID}
}

// finish runs it to its end.
func (r prepareRun) finish(t *testing.T) resource.OperationTarget {
	t.Helper()
	r.env.start()
	defer r.env.stop()
	return target(r.env.waitTerminal(r.id), r.host)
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
		"install":       {state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		"remove":        {remove: true, state: resource.TargetSucceeded, record: resource.RootExecutorMissing},
		"confirmed":     {note: "confirmed by the only owner, who also asked for it", state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		"no sudo":       {err: executor.ErrSudoUnavailable, state: failed, class: "sudo_unavailable"},
		"systemd":       {err: executor.ErrNoSystemd, state: failed, class: "systemd_unavailable"},
		"checksum":      {err: executor.ErrChecksumMismatch, state: failed, class: "executor_checksum_mismatch"},
		"login":         {err: executor.ErrLoginUnknown, state: failed, class: "login_user_unknown"},
		"bad name":      {err: domain.ErrInvalidInput, state: failed, class: "login_user_unsupported"},
		"agent":         {err: executor.ErrAgentInstalled, state: failed, class: "agent_installed"},
		"step":          {err: executor.ErrPrepareFailed, state: failed, class: "prepare_failed"},
		"changed":       {err: executor.ErrAllowListChanged, state: failed, class: "allow_list_changed"},
		"changed later": {err: executor.ErrAllowListChangedLate, state: failed, class: "allow_list_changed_late"},
		"unsafe list":   {err: executor.ErrAllowListUnreadable, state: failed, class: "allow_list_unreadable"},
		"auth":          {err: hostaccess.ErrAuth, state: failed, class: "authentication_failed"},
		"database away": {away: 2, state: resource.TargetSucceeded, record: resource.RootExecutorPresent},
		// The change was on its way when the database went: it is not sent again.
		"database away later": {err: fmt.Errorf("%w: %w", executor.ErrPrepareUnknown, errDatabaseAway), state: resource.TargetInterrupted, class: "outcome_unknown"},
		"unknown":             {err: fmt.Errorf("%w: %w", executor.ErrPrepareUnknown, hostaccess.ErrConnection), state: resource.TargetInterrupted, class: "outcome_unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &preparingExecutor{prepareErr: tc.err, away: tc.away}
			lines := []resource.AllowLine{{Line: "executor.probe", From: resource.AllowFromPerson}}
			if tc.remove {
				lines = nil
			}
			run := newPrepareRun(t, fake, resource.NewExecutorLook(true, true, "system.facts\n"), lines, tc.remove,
				[]resource.PrepareAssignment{{ID: "0190b0a0-0000-7000-8000-000000000001", Name: "motd", Revision: 4}}, tc.note)
			e, host, sudo, list, after := run.env, run.host, run.sudo, run.list, run.after
			got := run.finish(t)
			if got.State != tc.state || errorClass(got) != tc.class {
				t.Fatalf("target %s/%s, want %s/%s", got.State, errorClass(got), tc.state, tc.class)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			// A login of before still may use the service, so the result names it.
			if tc.state == resource.TargetSucceeded && !strings.Contains(got.Result.Output, `"otherLogins":["olddeploy"]`) {
				t.Fatalf("output %s", got.Result.Output)
			}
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
			want := resource.NewHostAllowList(1, host.Metadata.ID, 1, !tc.remove, after, time.Now()).Lines
			if tc.state != resource.TargetSucceeded {
				want = nil
			}
			if lines, service := e.seenList(host); !slices.Equal(lines, want) || service != (tc.state == resource.TargetSucceeded && !tc.remove) {
				t.Fatalf("kept %q, service %v; want %q", lines, service, want)
			}
			by, notBy, decision := "approved_by", "confirmed_by", resource.ApprovalApproved
			if tc.note != "" {
				by, notBy, decision = notBy, by, resource.ApprovalConfirmed
			}
			events, err := e.stores.Audit.ListAuditEvents(e.ctx, 1, domain.AuditFilter{Action: domain.AuditExecutorPrepare})
			if err != nil || len(events) != 1 {
				t.Fatalf("audit %v %v", events, err)
			}
			details := events[0].Details
			if events[0].TargetID != string(host.Metadata.ID) || details["key_fingerprint"] != "SHA256:key" ||
				details["executor_version"] != "v0.4.0" || details["login_user"] != "deploy" || details[by] != "2" || details[notBy] != "" ||
				details["decision"] != decision ||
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

// An audit event holds text up to a limit. The SHA-256 of the lines is always
// there, so an event says for good which lines were meant (ADR-133 §6).
func TestPrepareAuditNamesEveryLine(t *testing.T) {
	t.Parallel()
	for name, count := range map[string]int{"short": 1, "long": 12} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var lines []resource.AllowLine
			var assignments []resource.PrepareAssignment
			var texts, names []string
			for i := range count {
				line := fmt.Sprintf("config.apply file /etc/machinarchy-test/%02d.conf", i)
				texts = append(texts, line)
				lines = append(lines, resource.AllowLine{Line: line, From: resource.AllowFromAssignment})
				id, err := resource.NewResourceID()
				if err != nil {
					t.Fatal(err)
				}
				names = append(names, fmt.Sprintf("a-rather-long-assignment-%02d@1", i))
				assignments = append(assignments, resource.PrepareAssignment{ID: id, Name: fmt.Sprintf("a-rather-long-assignment-%02d", i), Revision: 1})
			}
			run := newPrepareRun(t, &preparingExecutor{}, resource.NewExecutorLook(true, true, "system.facts\n"), lines, false, assignments, "")
			run.finish(t)
			events, err := run.env.stores.Audit.ListAuditEvents(run.env.ctx, 1, domain.AuditFilter{Action: domain.AuditExecutorPrepare})
			if err != nil || len(events) != 1 {
				t.Fatalf("audit %v %v", events, err)
			}
			details := events[0].Details
			for key, want := range map[string]string{"added": strings.Join(texts, "\n"), "assignments": strings.Join(names, ",")} {
				if got := details[key+"_sha256"]; got != fmt.Sprintf("%x", sha256.Sum256([]byte(want))) {
					t.Errorf("%s_sha256 = %q", key, got)
				}
				if got, whole := details[key], len(want) <= domain.MaxAuditDetailValue; whole && got != want || !whole && got != "" {
					t.Errorf("%s = %q", key, got)
				}
			}
		})
	}
}

// The login that signs in with sudo is the one the approver saw. A run from before
// it was shown has none.
func TestPrepareRefusesAnotherSudoLogin(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		access *resource.PrepareAccess
		state  resource.TargetState
	}{
		"another user":     {&resource.PrepareAccess{Name: "sudo", User: "root", Revision: 1}, resource.TargetFailed},
		"another revision": {&resource.PrepareAccess{Name: "sudo", User: "admin", Revision: 2}, resource.TargetFailed},
		"renamed since":    {&resource.PrepareAccess{Name: "old name", User: "admin", Revision: 1}, resource.TargetSucceeded},
		"not shown":        {nil, resource.TargetSucceeded},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &preparingExecutor{}
			run := newPrepareRunWith(t, tc.access, fake, resource.NewExecutorLook(true, true, ""), nil, false, nil, "")
			got := run.finish(t)
			if got.State != tc.state || (len(fake.got) == 0) != (tc.state == resource.TargetFailed) || tc.state == resource.TargetFailed && errorClass(got) != "invalid_input" {
				t.Fatalf("target %s/%s, sent %+v", got.State, errorClass(got), fake.got)
			}
		})
	}
}

// Only the login that was approved gets the root service: an access entry that
// changed since refuses the Host before anything is sent (ADR-133 §2).
func TestPrepareRefusesAnotherLogin(t *testing.T) {
	t.Parallel()
	for name, user := range map[string]string{"another user": "mallory", "another revision": "deploy"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &preparingExecutor{}
			run := newPrepareRun(t, fake, resource.NewExecutorLook(true, true, ""), nil, false, nil, "")
			if _, err := run.env.stores.ResourceProfiles.UpdateAccessProfile(run.env.ctx, resource.UpdateAccessProfileCommand{WorkspaceID: 1, ID: run.own.ID,
				ExpectedRevision: 1, ActorID: 1, Now: time.Now(), Spec: resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: user,
					Authentication: resource.AuthenticationPassword, Enabled: true, Credential: resource.SecretReference{ID: "secret-new", Version: 1}}}); err != nil {
				t.Fatal(err)
			}
			if got := run.finish(t); got.State != resource.TargetFailed || errorClass(got) != "login_user_changed" || len(fake.got) != 0 {
				t.Fatalf("target %s/%s, sent %+v", got.State, errorClass(got), fake.got)
			}
		})
	}
}

// The dispatcher judges the decision itself: a run that was let go by nobody who
// may changes nothing, however it reached the queue.
func TestPrepareWithoutAValidDecision(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"approved by who asked":    `UPDATE operation_approvals SET decided_by_user_id = 1`,
		"confirmed without a note": `UPDATE operation_approvals SET decision = 'confirmed', note = ''`,
		"nothing decided":          `UPDATE operation_approvals SET decision = ''`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &preparingExecutor{}
			run := newPrepareRun(t, fake, resource.NewExecutorLook(true, true, ""), []resource.AllowLine{{Line: "executor.probe", From: resource.AllowFromPerson}}, false, nil, "")
			if _, err := run.env.stores.DB.ExecContext(run.env.ctx, change); err != nil {
				t.Fatal(err)
			}
			if got := run.finish(t); got.State != resource.TargetFailed || errorClass(got) != resource.ErrorClassApprovalMissing || len(fake.got) != 0 {
				t.Fatalf("target %s/%s after %d changes", got.State, errorClass(got), len(fake.got))
			}
		})
	}
}

// seenList is what is kept of the Host's allow list; nothing when none was seen.
func (e *capabilityEnv) seenList(host *resource.Host) ([]string, bool) {
	e.t.Helper()
	list, err := e.stores.ResourceHosts.(resource.HostAllowListRepository).GetHostAllowList(e.ctx, 1, host.Metadata.ID)
	if errors.Is(err, resource.ErrHostAllowListNotFound) {
		return nil, false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return list.Lines, list.Service
}
