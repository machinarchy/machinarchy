package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// TestImportOfTheLargestFile keeps the time bounded in which a list holds the
// database: on SQLite nobody else reads or writes meanwhile.
func TestImportOfTheLargestFile(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		for i := range 100 {
			spec := scheduleSpec([]string{"uptime"})
			spec.Targets, spec.MaxTargets = &domain.TargetRule{Selector: "tier=web"}, 100
			schedule, err := resource.NewSchedule(f.owner.WorkspaceID, fmt.Sprintf("s%03d", i), spec, resource.ActorRef{UserID: f.owner.UserID}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			next := time.Now().Add(time.Hour)
			schedule.Status.NextFireAt = &next
			if err := f.stores.Operations.CreateSchedule(ctx, schedule); err != nil {
				t.Fatal(err)
			}
		}
		var text strings.Builder
		text.WriteString("name: big\nhosts:\n")
		for i := range importfile.MaxHosts {
			fmt.Fprintf(&text, "  - {name: h%03d, address: 192.0.2.9, env: default, access: none, tags: {tier: web}}\n", i)
		}
		var files []importfile.File
		text.WriteString("configs:\n")
		for i := range importfile.MaxOthers / 2 {
			fmt.Fprintf(&text, "  - {name: c%02d, file: c%02d.yaml}\n", i, i)
			files = append(files, importfile.File{Name: fmt.Sprintf("c%02d.yaml", i), Text: string(configDocument("x"))})
		}
		text.WriteString("assignments:\n")
		for i := range importfile.MaxOthers / 2 {
			fmt.Fprintf(&text, "  - {name: a%02d, config: c%02d, env: default, targets: tier=web, maxTargets: 100}\n", i, i)
		}
		request := ImportRequest{File: importfile.File{Name: "big.yaml", Text: text.String()}, Files: files, ValidateOnly: true}
		start := time.Now()
		result := mustImport(t, f, f.owner, request)
		took := time.Since(start)
		t.Logf("a list of %d lines took %s", len(result.Lines), took)
		if len(result.Lines) != importfile.MaxHosts+importfile.MaxOthers || len(result.Afterwards) != 100 || took > 20*time.Second && !raceEnabled {
			t.Errorf("%d lines, %d effects, %s", len(result.Lines), len(result.Afterwards), took)
		}
	})
}
