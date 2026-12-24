package service

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A check is clean only when every item of every Host was seen to match.
// Anything else is kept as long as a change.
func TestSettleConfigChecks(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		now := time.Now().UTC()
		finding := func(id resource.ID) (got string) {
			t.Helper()
			if err := f.stores.DB.QueryRowContext(ctx, `SELECT finding FROM config_reconciliations WHERE id='`+string(id)+`'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			return got
		}
		for i, tc := range []struct {
			name   string
			second func(resource.ID) (resource.TargetState, resource.TargetResult)
			clear  bool
			want   string
		}{
			{"all match", answerWith(compliant("motd")), false, resource.FindingClean},
			{"one differs", answerWith(drifted("motd")), false, resource.FindingFound},
			{"one is unreachable", func(resource.ID) (resource.TargetState, resource.TargetResult) {
				return resource.TargetFailed, resource.TargetResult{ErrorClass: "unreachable"}
			}, false, resource.FindingFound},
			{"the output is gone", answerWith(compliant("motd")), true, resource.FindingFound},
		} {
			at := now.Add(time.Duration(i) * time.Minute)
			entry, err := s.CheckConfigAssignment(ctx, assignment, at)
			if err != nil || entry == nil {
				t.Fatalf("%s: check = %+v, %v", tc.name, entry, err)
			}
			// A running check has found nothing yet.
			if err := s.SettleConfigChecks(ctx, assignment.WorkspaceID, at); err != nil || finding(entry.ID) != "" {
				t.Fatalf("%s: a running check = %q, %v", tc.name, finding(entry.ID), err)
			}
			plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
			if err != nil {
				t.Fatal(err)
			}
			done := map[resource.ID]bool{}
			for _, host := range plan.Hosts {
				if done[host.OperationID] {
					continue
				}
				done[host.OperationID] = true
				finishObserve(t, f, host.OperationID, func(id resource.ID) (resource.TargetState, resource.TargetResult) {
					if id == hosts[1] {
						return tc.second(id)
					}
					return answerWith(compliant("motd"))(id)
				})
			}
			if tc.clear {
				if _, err := f.stores.Operations.ExpireOperationOutput(ctx, time.Now().Add(time.Hour), 100); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.SettleConfigChecks(ctx, assignment.WorkspaceID, at); err != nil || finding(entry.ID) != tc.want {
				t.Fatalf("%s = %q, %v; want %q", tc.name, finding(entry.ID), err, tc.want)
			}
		}
	})
}
