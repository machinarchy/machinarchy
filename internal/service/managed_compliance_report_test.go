package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func basePack(t *testing.T) resource.CompliancePack {
	t.Helper()
	for _, pack := range resource.CompliancePacks() {
		if pack.Name == "debian-base" {
			return pack
		}
	}
	t.Fatal("no debian-base pack")
	return resource.CompliancePack{}
}

func reportFacts(t *testing.T, f *managedFixture, id resource.ID, osName string) {
	t.Helper()
	err := f.stores.ResourceHosts.(resource.HostFactsRepository).SaveHostFacts(context.Background(), resource.HostFacts{
		WorkspaceID: f.owner.WorkspaceID, HostID: id, CollectedAt: time.Now().UTC(), OSPlatform: "linux", OSName: osName, Architecture: "amd64", LogicalCPUs: 1})
	if err != nil {
		t.Fatal(err)
	}
}

func assignDocument(t *testing.T, f *managedFixture, name, document string) *resource.ConfigAssignment {
	t.Helper()
	ctx := context.Background()
	created, err := f.service.CreateConfiguration(ctx, f.operator, name, []byte(document), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, name, detect(created.ID, 1, 10), "")
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

// finishDriftCheck runs a drift check at the given time and answers every Host.
func finishDriftCheck(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment, at time.Time,
	answer func(resource.ID) (resource.TargetState, resource.TargetResult)) {
	t.Helper()
	ctx := context.Background()
	entry, err := f.service.CheckConfigAssignment(ctx, assignment, at)
	if err != nil || entry == nil || entry.PlanID == "" {
		t.Fatalf("check = %+v, %v", entry, err)
	}
	plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	done := map[resource.ID]bool{}
	for _, host := range plan.Hosts {
		if !done[host.OperationID] {
			done[host.OperationID] = true
			finishObserve(t, f, host.OperationID, answer)
		}
	}
}

func itemResult(id, kind string, status configv1.Status) configv1.ItemResult {
	result := configv1.ItemResult{ID: id, Type: kind, Status: status, Fingerprint: "sha256:" + strings.Repeat("c", 64)}
	if status == configv1.StatusDrifted {
		result.Changes = []configv1.Change{{Property: "state", From: "present", To: "absent"}}
	}
	return result
}

func complianceReport(t *testing.T, f *managedFixture, query ComplianceQuery) *ComplianceReport {
	t.Helper()
	if query.Pack == "" {
		query.Pack = "debian-base"
	}
	report, err := f.service.GetComplianceReport(context.Background(), f.reader, query)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func checkResult(t *testing.T, report *ComplianceReport, host resource.ID, check string) ComplianceCheckResult {
	t.Helper()
	for _, h := range report.Hosts {
		if h.HostID != host {
			continue
		}
		for _, c := range h.Checks {
			if c.CheckID == check {
				return c
			}
		}
	}
	t.Fatalf("no result of %s on %s", check, host)
	return ComplianceCheckResult{}
}

func wantResult(t *testing.T, report *ComplianceReport, host resource.ID, check, result, reason string) ComplianceCheckResult {
	t.Helper()
	got := checkResult(t, report, host, check)
	if got.Result != result || got.Reason != reason {
		t.Fatalf("%s on %s = %s %q, want %s %q: %+v", check, host, got.Result, got.Reason, result, reason, got.Items)
	}
	return got
}

func TestComplianceReport(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		hosts := approvalHosts(t, f, 5)
		passing, failing, unreachable, other, silent := hosts[0], hosts[1], hosts[2], hosts[3], hosts[4]
		for _, id := range []resource.ID{passing, failing, unreachable} {
			reportFacts(t, f, id, "Debian GNU/Linux 12 (bookworm)")
		}
		reportFacts(t, f, other, "Fedora Linux 42")

		// Without an assignment nothing is known.
		report := complianceReport(t, f, ComplianceQuery{})
		wantResult(t, report, passing, "no-telnet-server", ComplianceUnknown, ComplianceNotAssigned)
		wantResult(t, report, other, "no-telnet-server", ComplianceUnknown, ComplianceUnsupportedPlatform)
		wantResult(t, report, silent, "no-telnet-server", ComplianceUnknown, ComplianceUnsupportedPlatform)

		// Other item IDs match; an edited spec (auditd stopped) does not.
		assignment := assignDocument(t, f, "base", "apiVersion: machinarchy.io/config/v1\nitems:\n"+
			"  - id: telnet\n    type: package\n    spec: {state: absent, name: telnetd}\n"+
			"  - id: audit\n    type: package\n    spec: {name: auditd, state: present}\n"+
			"  - id: audit-service\n    type: service\n    spec: {name: auditd.service, state: running, enabled: true}\n    requires: [audit]\n")
		report = complianceReport(t, f, ComplianceQuery{})
		wantResult(t, report, passing, "no-telnet-server", ComplianceUnknown, ComplianceNotObserved)

		answer := func(id resource.ID) (resource.TargetState, resource.TargetResult) {
			telnet := configv1.StatusCompliant
			switch id {
			case failing:
				telnet = configv1.StatusDrifted
			case unreachable:
				return resource.TargetFailed, resource.TargetResult{ErrorClass: "unreachable"}
			}
			return answerWith(itemResult("telnet", configv1.TypePackage, telnet),
				itemResult("audit", configv1.TypePackage, configv1.StatusCompliant),
				itemResult("audit-service", configv1.TypeService, configv1.StatusCompliant))(id)
		}

		// A day-old observation does not count.
		finishDriftCheck(t, f, assignment, time.Now().Add(-25*time.Hour).UTC(), answer)
		report = complianceReport(t, f, ComplianceQuery{})
		wantResult(t, report, passing, "no-telnet-server", ComplianceUnknown, ComplianceStale)
		wantResult(t, report, failing, "no-telnet-server", ComplianceUnknown, ComplianceStale)

		finishDriftCheck(t, f, assignment, time.Now().UTC(), answer)
		before, err := f.service.ListOperations(ctx, f.reader, resource.OperationListFilter{})
		if err != nil {
			t.Fatal(err)
		}
		report = complianceReport(t, f, ComplianceQuery{})
		got := wantResult(t, report, passing, "no-telnet-server", CompliancePass, "")
		if e := got.Items[0]; e.Status != ComplianceCompliant || e.AssignmentName != "base" || e.AssignmentItemID != "telnet" ||
			e.Revision != 1 || e.PlanID == "" || e.OperationID == "" || e.ObservedAt == nil || got.DoesNotProve == "" {
			t.Fatalf("evidence = %+v", e)
		}
		wantResult(t, report, passing, "audit-logging", CompliancePass, "")
		wantResult(t, report, failing, "no-telnet-server", ComplianceFail, "")
		wantResult(t, report, failing, "audit-logging", CompliancePass, "")
		got = wantResult(t, report, unreachable, "no-telnet-server", ComplianceUnknown, ComplianceError)
		if got.Items[0].ErrorClass != "unreachable" {
			t.Fatalf("error evidence = %+v", got.Items[0])
		}
		// Compliant items do not make a pass on another platform.
		wantResult(t, report, other, "audit-logging", ComplianceUnknown, ComplianceUnsupportedPlatform)
		if report.Incomplete || len(report.Environments) != 1 || report.Environments[0].Hosts != 5 ||
			report.Environments[0].Checks[0] != (ComplianceCount{CheckID: "no-telnet-server", Pass: 1, Fail: 1, Unknown: 3}) {
			t.Fatalf("summary = %+v", report.Environments)
		}
		shown, err := json.Marshal(report)
		if err != nil || strings.Contains(string(shown), "fingerprint") || strings.Contains(string(shown), `"changes"`) {
			t.Fatalf("report shows more than classes: %s, %v", shown, err)
		}
		// Reading made no Operation.
		after, err := f.service.ListOperations(ctx, f.reader, resource.OperationListFilter{})
		if err != nil || len(after.Items) != len(before.Items) {
			t.Fatalf("operations %d -> %v, %v", len(before.Items), after, err)
		}

		// Pages list Hosts once each; the summary covers all of them.
		seen, cursor := 0, resource.ID("")
		for range 4 {
			page := complianceReport(t, f, ComplianceQuery{Limit: 2, After: cursor})
			seen += len(page.Hosts)
			if page.Environments[0].Hosts != 5 {
				t.Fatalf("page summary = %+v", page.Environments)
			}
			if cursor = resource.ID(page.NextCursor); cursor == "" {
				break
			}
		}
		if seen != 5 {
			t.Fatalf("paged hosts = %d", seen)
		}
		if one := complianceReport(t, f, ComplianceQuery{HostID: failing}); len(one.Hosts) != 1 || one.Environments[0].Hosts != 1 {
			t.Fatalf("one host = %+v", one)
		}

		// An edit of the assignment makes its observation stale.
		spec := detect(assignment.ConfigurationID, 1, 6)
		if _, err := f.service.UpdateConfigAssignment(ctx, f.owner, assignment.ID, assignment.ResourceVersion, spec, ""); err != nil {
			t.Fatal(err)
		}
		report = complianceReport(t, f, ComplianceQuery{})
		wantResult(t, report, passing, "no-telnet-server", ComplianceUnknown, ComplianceStale)

		for name, want := range map[string]struct {
			principal domain.Principal
			query     ComplianceQuery
			err       error
		}{
			"nobody":              {domain.Principal{}, ComplianceQuery{Pack: "debian-base"}, domain.ErrPermissionDenied},
			"other workspace":     {domain.Principal{UserID: 99, WorkspaceID: 99, Role: domain.RoleReader}, ComplianceQuery{Pack: "debian-base", HostID: passing}, resource.ErrHostNotFound},
			"unknown pack":        {f.reader, ComplianceQuery{Pack: "nope"}, resource.ErrCompliancePackNotFound},
			"unknown environment": {f.reader, ComplianceQuery{Pack: "debian-base", EnvironmentID: 999}, domain.ErrInvalidInput},
			"both":                {f.reader, ComplianceQuery{Pack: "debian-base", EnvironmentID: 1, HostID: passing}, domain.ErrInvalidInput},
		} {
			if _, err := f.service.GetComplianceReport(ctx, want.principal, want.query); !errors.Is(err, want.err) {
				t.Errorf("%s = %v, want %v", name, err, want.err)
			}
		}
	})
}

func TestComplianceResultsNeverPassWhenIncomplete(t *testing.T) {
	t.Parallel()
	pack := basePack(t)
	now := time.Now()
	source := &complianceSource{assignment: resource.ConfigAssignment{Name: "base"}, items: map[string]string{"no-telnetd": "t"},
		matched: map[resource.ID]bool{"h": true}, checkedAt: &now,
		hosts: map[resource.ID]ConfigPlanHostView{"h": {State: ConfigHostObserved, Items: []ConfigPlanItemView{{ID: "t", Status: configv1.StatusCompliant}}}}}
	sources := []*complianceSource{source}
	if got := complianceResults(pack, sources, "h", true, false)[0]; got.Result != CompliancePass {
		t.Fatalf("complete = %+v", got)
	}
	if got := complianceResults(pack, sources, "h", true, true)[0]; got.Result != ComplianceUnknown || got.Reason != ComplianceNotObserved {
		t.Fatalf("incomplete = %+v", got)
	}
	// A difference is still a failure.
	source.hosts["h"].Items[0].Status = configv1.StatusDrifted
	if got := complianceResults(pack, sources, "h", true, true)[0]; got.Result != ComplianceFail {
		t.Fatalf("incomplete drift = %+v", got)
	}
}

func TestComplianceReportBoundsAssignments(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	ctx := context.Background()
	host := approvalHosts(t, f, 1)[0]
	reportFacts(t, f, host, "Ubuntu 24.04.1 LTS")
	assignment := assignDocument(t, f, "base", basePack(t).Document)
	finishDriftCheck(t, f, assignment, time.Now().UTC(), answerWith(itemResult("no-telnetd", configv1.TypePackage, configv1.StatusCompliant),
		itemResult("auditd-package", configv1.TypePackage, configv1.StatusCompliant),
		itemResult("auditd-service", configv1.TypeService, configv1.StatusCompliant)))
	wantResult(t, complianceReport(t, f, ComplianceQuery{}), host, "audit-logging", CompliancePass, "")

	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	for i := range maxHostDriftAssignments {
		extra, err := resource.NewConfigAssignment(assignment.WorkspaceID, "extra-"+strings.Repeat("x", i%7+1)+"-"+time.Duration(i).String(),
			assignment.ConfigAssignmentSpec, f.operator.UserID, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := repository.CreateConfigAssignment(ctx, extra); err != nil {
			t.Fatal(err)
		}
	}
	report := complianceReport(t, f, ComplianceQuery{})
	if !report.Incomplete || len(report.IncompleteReasons) == 0 {
		t.Fatalf("report = %+v", report)
	}
	for _, check := range report.Hosts[0].Checks {
		if check.Result == CompliancePass {
			t.Fatalf("passed while incomplete: %+v", check)
		}
	}
}
