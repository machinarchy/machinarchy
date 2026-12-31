package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// agentHosts makes n Hosts that the agent will reach. None has joined yet.
func agentHosts(t *testing.T, f *managedFixture, n int) []resource.ID {
	t.Helper()
	ctx := context.Background()
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]resource.ID, n)
	for i := range ids {
		host, err := f.service.CreateHost(ctx, f.owner, fmt.Sprintf("agent-%d", i), nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = host.Metadata.ID
	}
	return ids
}

// ADR-135 §5: the lines are those of hosts prepare, and the audit trail holds
// them before anybody can print them.
func TestIssueHostPermissions(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := domain.WithAuditActor(context.Background(), domain.AuditActor{UserID: f.owner.UserID, Username: "owner", Source: "api"})
		hosts := agentHosts(t, f, 2)
		assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0]), string(hosts[1])}}, "motd")
		assign(t, f, "issue", domain.TargetRule{Include: []string{string(hosts[1])}}, "issue", "motd")
		request := HostPermissionRequest{HostIDs: hosts, Assignments: []string{"motd", "issue", "motd"}, Allow: []string{"config.apply group sudo", "config.apply file /etc/motd"}}

		shown, err := f.service.IssueHostPermissions(ctx, f.owner, request, true)
		if err != nil {
			t.Fatal(err)
		}
		if events := auditActions(t, f, domain.AuditExecutorLinesIssued); len(events) != 0 {
			t.Fatalf("validateOnly was recorded: %+v", events)
		}
		got, err := f.service.IssueHostPermissions(ctx, f.owner, request, false)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(got) != fmt.Sprint(shown) || len(got.Hosts) != 2 || len(got.Assignments) != 2 {
			t.Fatalf("shown %+v, issued %+v", shown, got)
		}
		texts := func(host HostPermission) []string {
			var lines []string
			for _, line := range host.Lines {
				lines = append(lines, line.Line)
			}
			return lines
		}
		first := []string{"config.observe file /etc/motd", "config.apply file /etc/motd", "config.apply group sudo"}
		if lines := texts(got.Hosts[0]); !slices.Equal(lines, first) || !got.Hosts[0].Lines[2].Root || got.Hosts[0].Name != "agent-0" {
			t.Fatalf("first host: %+v", got.Hosts[0])
		}
		if lines := texts(got.Hosts[1]); len(lines) != 5 || !slices.Contains(lines, "config.apply file /etc/issue") {
			t.Fatalf("second host: %v", lines)
		}
		events := auditActions(t, f, domain.AuditExecutorLinesIssued)
		if len(events) != 2 {
			t.Fatalf("%d events", len(events))
		}
		for _, event := range events {
			i := slices.Index(hosts, resource.ID(event.TargetID))
			if i < 0 || event.ActorUserID != f.owner.UserID || event.TargetType != domain.AuditTargetResourceHost {
				t.Fatalf("event %+v", event)
			}
			text := strings.Join(texts(got.Hosts[i]), "\n")
			// What the owner added stands apart from what the assignments need.
			needed := strings.ReplaceAll(strings.Replace(text, "\nconfig.apply group sudo", "", 1), "\n", "; ")
			if event.Details["added"] != needed || event.Details["by_owner"] != "config.apply group sudo" || event.Details["by_owner_lines"] != "1" || event.Details["added_lines"] != fmt.Sprint(len(got.Hosts[i].Lines)) ||
				event.Details["added_sha256"] != fmt.Sprintf("%x", sha256.Sum256([]byte(text))) {
				t.Fatalf("details of host %d: %+v", i, event.Details)
			}
		}
		// Each host is recorded with the assignments that match it, no others.
		for _, event := range events {
			want := map[resource.ID]string{hosts[0]: "motd@1", hosts[1]: "motd@1,issue@1"}[resource.ID(event.TargetID)]
			if event.Details["assignments"] != want {
				t.Fatalf("assignments of %s: %q, want %q", event.TargetID, event.Details["assignments"], want)
			}
		}
	})
}

func TestIssueHostPermissionsRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	ssh := approvalHosts(t, f, 1)
	hosts := agentHosts(t, f, 2)
	assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0]), string(ssh[0])}}, "motd")
	unknown, _ := resource.NewResourceID()
	for name, tc := range map[string]struct {
		change func(*HostPermissionRequest)
		says   string
	}{
		"no host":               {func(r *HostPermissionRequest) { r.HostIDs = nil }, "1 to 50"},
		"too many hosts":        {func(r *HostPermissionRequest) { r.HostIDs = make([]resource.ID, 51) }, "1 to 50"},
		"the same host twice":   {func(r *HostPermissionRequest) { r.HostIDs = append(r.HostIDs, r.HostIDs[0]) }, "twice"},
		"no assignment":         {func(r *HostPermissionRequest) { r.Assignments = nil }, "assignment"},
		"unknown assignment":    {func(r *HostPermissionRequest) { r.Assignments = []string{"x"} }, "not found"},
		"unknown host":          {func(r *HostPermissionRequest) { r.HostIDs = []resource.ID{unknown} }, "not found"},
		"an SSH host":           {func(r *HostPermissionRequest) { r.HostIDs = ssh }, "over SSH"},
		"a host it lacks":       {func(r *HostPermissionRequest) { r.HostIDs = hosts }, "agent-1"},
		"no host of assignment": {func(r *HostPermissionRequest) { r.HostIDs = hosts[1:] }, "matches none"},
		"a folder":              {func(r *HostPermissionRequest) { r.Allow = []string{"config.apply file /etc/"} }, "folder"},
		"exec.run":              {func(r *HostPermissionRequest) { r.Allow = []string{"exec.run"} }, "signing key"},
		"executor.upgrade":      {func(r *HostPermissionRequest) { r.Allow = []string{"executor.upgrade"} }, "signing key"},
		"two lines in one":      {func(r *HostPermissionRequest) { r.Allow = []string{"executor.probe\nexec.run"} }, "invisible"},
		"too many lines":        {func(r *HostPermissionRequest) { r.Allow = make([]string, resource.MaxPrepareLines+1) }, "at most"},
	} {
		request := HostPermissionRequest{HostIDs: slices.Clone(hosts[:1]), Assignments: []string{"motd"}}
		tc.change(&request)
		if _, err := f.service.IssueHostPermissions(ctx, f.owner, request, false); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	token := f.owner
	token.APITokenID = 7
	for name, principal := range map[string]domain.Principal{"operator": f.operator, "reader": f.reader, "nobody": {}, "token": token} {
		if _, err := f.service.IssueHostPermissions(ctx, principal, HostPermissionRequest{HostIDs: hosts[:1], Assignments: []string{"motd"}}, true); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if events := auditActions(t, f, domain.AuditExecutorLinesIssued); len(events) != 0 {
		t.Errorf("a refusal was recorded: %+v", events)
	}
}

type failingLines struct {
	resource.ApplicationOperationStore
}

func (failingLines) RecordExecutorLines(context.Context, domain.WorkspaceID, []resource.IssuedLines) error {
	return errors.New("audit is down")
}

// Lines that cannot be recorded are not handed out.
func TestIssueHostPermissionsNeedsTheAuditTrail(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	hosts := agentHosts(t, f, 1)
	assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0])}}, "motd")
	f.service.HostPrepareService.operations = failingLines{f.service.HostPrepareService.operations}
	got, err := f.service.IssueHostPermissions(context.Background(), f.owner, HostPermissionRequest{HostIDs: hosts, Assignments: []string{"motd"}}, false)
	if got != nil || err == nil || !strings.Contains(err.Error(), "audit is down") {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestIssueHostPermissionsInAProtectedEnvironment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod", Protected: true}
	if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
		t.Fatal(err)
	}
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	confirmed := domain.WithConfirmedEnvironments(ctx, []string{"prod"})
	host, err := f.service.CreateHostInEnvironment(confirmed, f.owner, prod.ID, "agent-0", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID})
	if err != nil {
		t.Fatal(err)
	}
	hosts := []resource.ID{host.Metadata.ID}
	configuration, err := f.service.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 10)
	spec.Targets, spec.ConfirmEnvironment = domain.TargetRule{Include: []string{string(hosts[0])}}, []string{"prod"}
	if _, err := f.service.CreateConfigAssignment(confirmed, f.operator, "motd", spec, ""); err != nil {
		t.Fatal(err)
	}
	request := HostPermissionRequest{HostIDs: hosts, Assignments: []string{"motd"}}
	var needs *domain.ProtectedEnvironmentError
	if _, err := f.service.IssueHostPermissions(ctx, f.owner, request, false); !errors.As(err, &needs) {
		t.Fatalf("not confirmed: %v", err)
	}
	if _, err := f.service.IssueHostPermissions(confirmed, f.owner, request, false); err != nil {
		t.Fatal(err)
	}
}

// Many lines are spread over several details, none of them cut.
func TestIssuedLinesDetails(t *testing.T) {
	t.Parallel()
	var lines []resource.AllowLine
	var texts []string
	for i := range resource.MaxPrepareLines {
		line := fmt.Sprintf("config.apply file /etc/app/%03d.conf", i)
		lines, texts = append(lines, resource.AllowLine{Line: line}), append(texts, line)
	}
	byOwner := []resource.AllowLine{{Line: "config.apply group sudo", From: resource.AllowFromPerson}}
	if got := issuedLinesDetails(slices.Concat(lines, byOwner), nil); got["by_owner"] != "config.apply group sudo" || len(got) > 20 {
		t.Fatalf("the line of the owner has no place beside many others: %+v", got)
	}
	if got := issuedLinesDetails(lines[:1], nil); got["by_owner_lines"] != "" {
		t.Fatalf("no line of the owner: %+v", got)
	}
	long := "config.apply file /" + strings.Repeat("x", 300)
	for name, tc := range map[string]struct {
		lines []resource.AllowLine
		all   bool
	}{"some": {lines[:30], true}, "too many": {lines, false}, "one too long": {append([]resource.AllowLine{{Line: long}}, lines[:2]...), false}} {
		details := issuedLinesDetails(tc.lines, []resource.PrepareAssignment{{Name: "app", Revision: 3}})
		if len(details) > 20 || details["added_lines"] != fmt.Sprint(len(tc.lines)) || details["assignments"] != "app@3" || len(details["added_sha256"]) != 64 {
			t.Fatalf("%s: %+v", name, details)
		}
		var kept []string
		for i := range 20 {
			key := "added"
			if i > 0 {
				key = fmt.Sprintf("added_%d", i+1)
			}
			if part, ok := details[key]; ok {
				if len(part) > domain.MaxAuditDetailValue {
					t.Fatalf("%s: %s is cut", name, key)
				}
				kept = append(kept, strings.Split(part, "; ")...)
			}
		}
		if slices.Contains(kept, long) || !slices.Equal(kept, texts[:len(kept)]) || (len(kept) == len(tc.lines)) != tc.all || len(kept) == 0 {
			t.Fatalf("%s: kept %d of %d", name, len(kept), len(tc.lines))
		}
	}
}
