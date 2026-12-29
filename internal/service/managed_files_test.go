package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const changedContent = "changed-text-only-operators-read"

func lineOf(t *testing.T, lines []FileEntry, path, configuration string) FileEntry {
	t.Helper()
	for _, line := range lines {
		if line.Path == path && line.Configuration == configuration {
			return line
		}
	}
	t.Fatalf("no line for %s in %s: %+v", path, configuration, lines)
	return FileEntry{}
}

// The list of files and one file (ADR-132 §2) are read from configurations,
// assignments and checks.
func TestManagedFiles(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		setDependency(t, s, "members", f.stores.Users)
		hosts := approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		if _, err := s.CreateConfiguration(ctx, f.operator, "other", fileDocument("motd"), nil, nil); err != nil {
			t.Fatal(err)
		}
		// Version 2 changes the file, version 3 only adds another one.
		second := strings.Replace(string(fileDocument("motd")), planContent, changedContent, 1)
		source := &resource.ConfigSource{Repository: "https://git.example.test/shop.git", Commit: strings.Repeat("c", 40), Path: "shop.yaml"}
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, assignment.ConfigurationID, 1, []byte(second), source, nil, false); err != nil {
			t.Fatal(err)
		}
		third := second + "  - id: extra\n    type: file\n    spec:\n      path: /etc/extra\n      content: x\n"
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, assignment.ConfigurationID, 2, []byte(third), nil, nil, false); err != nil {
			t.Fatal(err)
		}

		list := func(principal domain.Principal, query FileQuery) []FileEntry {
			t.Helper()
			lines, _, err := s.ListFiles(ctx, principal, query)
			if err != nil {
				t.Fatal(err)
			}
			return lines
		}
		lines := list(f.reader, FileQuery{})
		if len(lines) != 3 || lines[0].Path != "/etc/extra" || lines[1].Configuration != "motd" || lines[2].Configuration != "other" {
			t.Fatalf("lines = %+v", lines)
		}
		line := lineOf(t, lines, "/etc/motd", "motd")
		if line.LatestVersion != 3 || line.Hosts != 2 || line.State != DriftUnknown || line.CheckedAt != nil ||
			len(line.Environments) != 1 || fmt.Sprint(line.Environments[0].Versions) != "[1]" || line.Environments[0].Hosts != 2 {
			t.Fatalf("assigned line = %+v", line)
		}
		if line := lineOf(t, lines, "/etc/motd", "other"); line.Hosts != 0 || len(line.Environments) != 0 || line.State != DriftUnknown {
			t.Fatalf("unassigned line = %+v", line)
		}
		// Version 1, which the hosts have, has no /etc/extra.
		if line := lineOf(t, lines, "/etc/extra", "motd"); line.Hosts != 0 {
			t.Fatalf("a file that no host has yet = %+v", line)
		}

		entry, err := s.CheckConfigAssignment(ctx, assignment, time.Now().UTC())
		if err != nil || entry == nil {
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
				finishObserve(t, f, host.OperationID, func(id resource.ID) (resource.TargetState, resource.TargetResult) {
					if id == hosts[0] {
						return answerWith(drifted("motd"))(id)
					}
					return answerWith(compliant("motd"))(id)
				})
			}
		}
		line = lineOf(t, list(f.reader, FileQuery{}), "/etc/motd", "motd")
		if line.State != DriftDrifted || line.CheckedAt == nil {
			t.Fatalf("after the check = %+v", line)
		}
		for host, want := range map[resource.ID]string{hosts[0]: DriftDrifted, hosts[1]: DriftCompliant} {
			got := list(f.reader, FileQuery{Host: host})
			if len(got) != 1 || got[0].Path != "/etc/motd" || got[0].State != want || got[0].Hosts != 1 {
				t.Fatalf("on host %s = %+v", host, got)
			}
		}

		for name, principal := range map[string]domain.Principal{"reader": f.reader, "operator": f.operator} {
			file, err := s.ShowFile(ctx, principal, "/etc/motd")
			if err != nil || len(file.Configurations) != 2 {
				t.Fatalf("%s: show = %+v, %v", name, file, err)
			}
			motd := file.Configurations[0]
			if len(motd.Changes) != 2 || motd.Changes[0].Version != 2 || motd.Changes[1].Version != 1 ||
				motd.Changes[0].Change != FileChanged || motd.Changes[1].Change != FileAdded ||
				motd.Changes[0].Commit != source.Commit || motd.Changes[0].By == "" || motd.Version != 3 {
				t.Fatalf("%s: changes = %+v", name, motd)
			}
			said, err := json.Marshal(file)
			if err != nil {
				t.Fatal(err)
			}
			reads := principal.Role != domain.RoleReader
			if strings.Contains(string(said), changedContent) != reads || strings.Contains(string(said), planContent) != reads || motd.TextHidden == reads {
				t.Fatalf("%s: %s", name, said)
			}
		}

		page, next, err := s.ListFiles(ctx, f.reader, FileQuery{Limit: 2})
		rest, last, restErr := s.ListFiles(ctx, f.reader, FileQuery{Limit: 2, Cursor: next})
		if err != nil || restErr != nil || len(page) != 2 || next == "" || len(rest) != 1 || last != "" {
			t.Fatalf("pages = %d %q, %d %q, %v %v", len(page), next, len(rest), last, err, restErr)
		}

		if _, _, err := s.ListFiles(ctx, f.reader, FileQuery{Host: "00000000-0000-4000-8000-000000000000"}); !errors.Is(err, resource.ErrHostNotFound) {
			t.Errorf("unknown host = %v", err)
		}
		if _, _, err := s.ListFiles(ctx, f.reader, FileQuery{Cursor: "x"}); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("made-up cursor = %v", err)
		}
		if _, err := s.ShowFile(ctx, f.reader, "/etc/nothing"); !errors.Is(err, resource.ErrFileNotFound) {
			t.Errorf("unknown path = %v", err)
		}
		if _, _, err := s.ListFiles(ctx, domain.Principal{}, FileQuery{}); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("nobody = %v", err)
		}
		if _, err := s.ShowFile(ctx, domain.Principal{}, "/etc/motd"); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("nobody = %v", err)
		}
	})
}

// 200 assignments answer in well under a second (roadmap 159.4). The bound here
// leaves room for a loaded machine and the race detector; the time is logged.
func TestManagedFilesWithManyAssignments(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		approvalHosts(t, f, 3)
		created, err := f.service.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 200 {
			spec := detect(created.ID, 1, 10)
			spec.Targets = domain.TargetRule{All: true}
			assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, fmt.Sprintf("motd-%03d", i), spec, "")
			if err != nil {
				t.Fatal(err)
			}
			// Each has a check to read, which is what costs the most.
			if _, err := f.service.CheckConfigAssignment(ctx, assignment, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
		started := time.Now()
		lines, _, err := f.service.ListFiles(ctx, f.reader, FileQuery{})
		took := time.Since(started)
		t.Logf("200 assignments: %s", took)
		if err != nil || len(lines) != 1 || lines[0].Hosts != 3 {
			t.Fatalf("lines = %+v, %v", lines, err)
		}
		if took > 5*time.Second {
			t.Errorf("200 assignments took %s", took)
		}
	})
}
