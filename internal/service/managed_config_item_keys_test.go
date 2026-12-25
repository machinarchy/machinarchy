package service

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// revisionReads counts the documents read from the store.
type revisionReads struct {
	resource.ConfigurationRepository
	n int
}

func (r *revisionReads) GetConfigurationRevision(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, number uint64) (*resource.ConfigurationRevision, error) {
	r.n++
	return r.ConfigurationRepository.GetConfigurationRevision(ctx, workspaceID, id, number)
}

// conflictsByReading finds the conflicts as before 145.2: it reads and parses
// the document of every other assignment.
func conflictsByReading(t *testing.T, f *managedFixture, planned *resource.ConfigAssignment, hostIDs []resource.ID) map[resource.ID][]resource.ConfigPlanConflict {
	t.Helper()
	ctx := context.Background()
	s := f.service.ConfigPlanService
	keysOf := func(a *resource.ConfigAssignment) map[[2]string]string {
		parsed, err := s.reader.parsedRevision(ctx, a.WorkspaceID, a)
		if err != nil {
			t.Fatal(err)
		}
		keys, err := targetKeys(parsed)
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	all, err := s.configurations.ListConfigAssignments(ctx, planned.WorkspaceID, "", resource.MaxPageSize)
	if err != nil {
		t.Fatal(err)
	}
	own, conflicts := keysOf(planned), map[resource.ID][]resource.ConfigPlanConflict{}
	for i := range all {
		if all[i].ID == planned.ID {
			continue
		}
		var shared []resource.ConfigPlanConflict
		for key, other := range keysOf(&all[i]) {
			if item, ok := own[key]; ok {
				shared = append(shared, resource.ConfigPlanConflict{ItemID: item, AssignmentID: all[i].ID, AssignmentName: all[i].Name, OtherItemID: other})
			}
		}
		slices.SortFunc(shared, func(a, b resource.ConfigPlanConflict) int { return strings.Compare(a.ItemID, b.ItemID) })
		set, err := s.targets.resolveTargets(ctx, planned.WorkspaceID, all[i].Targets)
		if err != nil {
			t.Fatal(err)
		}
		for j := range set.Matched {
			if id := set.Matched[j].Metadata.ID; len(shared) > 0 && slices.Contains(hostIDs, id) {
				conflicts[id] = append(conflicts[id], shared...)
			}
		}
	}
	return conflicts
}

func TestPlanConflictsReadADocumentOnce(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 4)
		names := []string{"motd", "issue", "hosts", "shells", "fstab"}
		var assignments []*resource.ConfigAssignment
		for i := range 8 {
			rule := domain.TargetRule{All: true}
			if i%3 != 0 {
				rule = domain.TargetRule{Include: []string{string(hosts[i%4]), string(hosts[(i+1)%4])}}
			}
			items := []string{names[i%5], names[(i+2)%5]}
			if i == 7 {
				items = []string{"alone"}
			}
			assignments = append(assignments, assign(t, f, fmt.Sprintf("conflict-%d", i), rule, items...))
		}
		check := func(when string) (found int) {
			t.Helper()
			for _, a := range assignments {
				parsed, err := s.parsedRevision(ctx, a.WorkspaceID, a)
				if err != nil {
					t.Fatal(err)
				}
				got, err := s.planConflicts(ctx, a, parsed, hosts[:3])
				if err != nil {
					t.Fatal(err)
				}
				if want := conflictsByReading(t, f, a, hosts[:3]); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: conflicts of %s = %+v\nwant %+v", when, a.Name, got, want)
				}
				found += len(got)
			}
			return found
		}
		if check("first") == 0 {
			t.Fatal("the assignments have no conflicts")
		}

		// Another revision of a pinned Configuration has keys of its own.
		moved := assignments[7]
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, moved.ConfigurationID, 1, fileDocument("motd", "alone"), nil, nil, false); err != nil {
			t.Fatal(err)
		}
		moved.Revision = 2
		if err := s.configReader.configurations.UpdateConfigAssignment(ctx, moved, moved.ResourceVersion); err != nil {
			t.Fatal(err)
		}
		check("after a new revision")

		reads := &revisionReads{ConfigurationRepository: s.configReader.configurations}
		setDependency(t, s, "configurations", reads)
		parsed, err := s.parsedRevision(ctx, moved.WorkspaceID, moved)
		if err != nil {
			t.Fatal(err)
		}
		reads.n = 0
		if _, err := s.planConflicts(ctx, moved, parsed, hosts); err != nil {
			t.Fatal(err)
		}
		if reads.n != 0 {
			t.Fatalf("a plan read %d documents it had read before", reads.n)
		}
	})
}

func TestRevisionKeyCacheIsBounded(t *testing.T) {
	t.Parallel()
	c := newRevisionKeyCache(10)
	keys := func(n int) map[[2]string]string {
		m := map[[2]string]string{}
		for i := range n {
			m[[2]string{"path", fmt.Sprint(i)}] = "item"
		}
		return m
	}
	for number := range uint64(50) {
		key := revisionKey{workspaceID: 1, configurationID: "a", number: number}
		c.put(key, keys(3))
		c.put(key, keys(3)) // two plans at once
		if got, ok := c.get(key); !ok || len(got) != 3 {
			t.Fatalf("revision %d = %v, %v", number, got, ok)
		}
		if c.items > 10 || c.items != 3*len(c.keys) {
			t.Fatalf("%d items counted for %d revisions", c.items, len(c.keys))
		}
	}
	if _, ok := c.get(revisionKey{workspaceID: 2, configurationID: "a", number: 49}); ok {
		t.Fatal("another workspace got the keys")
	}
}
