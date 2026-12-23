package service

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// rowCounts counts the rows a test of a Config Policy could have written.
func rowCounts(t *testing.T, f *managedFixture) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for table, query := range map[string]string{
		"config_policies":         `SELECT COUNT(*) FROM config_policies`,
		"config_policy_revisions": `SELECT COUNT(*) FROM config_policy_revisions`,
		"config_plans":            `SELECT COUNT(*) FROM config_plans`,
		"operations":              `SELECT COUNT(*) FROM operations`,
		"outbox_events":           `SELECT COUNT(*) FROM outbox_events`,
		"audit_events":            `SELECT COUNT(*) FROM audit_events`,
	} {
		var n int
		if err := f.stores.DB.QueryRowContext(context.Background(), query).Scan(&n); err != nil {
			t.Fatal(table, err)
		}
		counts[table] = n
	}
	return counts
}

func TestConfigPolicyTestRun(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 2) // web-a, web-b
		forbidden := assign(t, f, "zz-forbidden", domain.TargetRule{All: true}, "motd")
		allowed := assign(t, f, "allowed", domain.TargetRule{All: true}, "issue")
		document := []byte("rules:\n  - {id: motd, check: forbidden_path, paths: [/etc/motd]}\n")
		prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod"}
		if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
			t.Fatal(err)
		}
		before := rowCounts(t, f)

		// Reading the inventory is enough, also with an API token.
		got, err := s.TestConfigPolicy(ctx, tokenOf(f.reader), document)
		if err != nil {
			t.Fatal(err)
		}
		both := []ConfigPolicyTestHost{{HostID: hosts[0], Name: "web-a"}, {HostID: hosts[1], Name: "web-b"}}
		if got.TotalAssignments != 2 || got.BlockedAssignments != 1 || got.MoreAssignments != 0 || len(got.Assignments) != 2 {
			t.Fatalf("result = %+v", got)
		}
		// The violating assignment comes first, whatever its name.
		first, second := got.Assignments[0], got.Assignments[1]
		wantViolations := []ConfigPolicyTestViolation{{RuleID: "motd", Check: resource.CheckForbiddenPath, ItemID: "motd"}}
		if first.AssignmentID != forbidden.ID || first.TotalViolations != 1 || !reflect.DeepEqual(first.Violations, wantViolations) ||
			first.TotalBlockedHosts != 2 || !reflect.DeepEqual(first.BlockedHosts, both) {
			t.Fatalf("violating = %+v", first)
		}
		if second.AssignmentID != allowed.ID || second.TotalViolations != 0 || second.TotalBlockedHosts != 0 {
			t.Fatalf("passing = %+v", second)
		}

		// Only the Hosts in scope would be blocked.
		scoped, err := s.TestConfigPolicy(ctx, f.reader, append([]byte("scope: {hosts: [web-b]}\n"), document...))
		if err != nil || !reflect.DeepEqual(scoped.Assignments[0].BlockedHosts, both[1:]) {
			t.Fatalf("scoped to a host = %+v, %v", scoped, err)
		}

		// A scope holding no matched Host finds nothing.
		elsewhere, err := s.TestConfigPolicy(ctx, f.reader, append([]byte("scope: {environments: ['"+strconv.Itoa(prod.ID)+"']}\n"), document...))
		if err != nil || elsewhere.BlockedAssignments != 0 || elsewhere.Assignments[0].TotalViolations != 0 {
			t.Fatalf("out of scope = %+v, %v", elsewhere, err)
		}

		// What publishing would refuse, a test refuses.
		for name, bad := range map[string]string{"not a policy": "rules: []\n", "unknown host": "scope: {hosts: [nope]}\n" + string(document)} {
			if _, err := s.TestConfigPolicy(ctx, f.reader, []byte(bad)); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("%s = %v", name, err)
			}
		}
		stranger := f.reader
		stranger.Role = ""
		if _, err := s.TestConfigPolicy(ctx, stranger, document); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("without a role = %v", err)
		}

		// Nothing was stored, planned, queued or audited.
		if after := rowCounts(t, f); !reflect.DeepEqual(after, before) {
			t.Fatalf("a test run changed something: %v, before %v", after, before)
		}
	})
}
