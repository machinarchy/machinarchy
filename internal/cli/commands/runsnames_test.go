package commands_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// The list names each run from its one answer: no run is read on its own.
func TestRunListNamesRuns(t *testing.T) {
	now := time.Now()
	at := func(ago time.Duration) *time.Time { v := now.Add(-ago); return &v }
	summary := func(n int, change func(*api.OperationSummary)) api.OperationSummary {
		s := api.OperationSummary{ID: runID("4b2d9e1"+string(rune('0'+n)), n), Task: "exec.run", State: "Succeeded", CreatedAt: now.Add(-5 * time.Minute),
			StartedAt: at(5 * time.Minute), FinishedAt: at(5*time.Minute - 12*time.Second), Targets: map[string]int{"Succeeded": 3},
			CreatedBy: &api.OperationActor{UserID: 7}}
		change(&s)

		return s
	}
	fake := newRunFake()
	fake.summaries = []api.OperationSummary{
		summary(1, func(s *api.OperationSummary) { s.Title, s.CreatedByName = "systemctl restart nginx", "olena" }),
		summary(2, func(s *api.OperationSummary) { s.TitleHidden = true; s.CreatedBy.APITokenID = 4 }),
		summary(3, func(s *api.OperationSummary) {
			s.TitleHidden, s.ScheduleID, s.Template = true, "s1", &api.RunTemplateRef{ID: "t1", Name: "restart-web", Revision: 2}
		}),
		summary(4, func(s *api.OperationSummary) {
			s.Task, s.State, s.FinishedAt, s.Targets = "system.facts", "Running", nil, map[string]int{"Running": 1}
		}),
		summary(5, func(s *api.OperationSummary) {
			s.Title, s.State, s.StartedAt, s.FinishedAt, s.CreatedBy = "echo \x1b[2J"+strings.Repeat("x", 100), "Queued", nil, nil, nil
		}),
	}
	got := runCLI(t, fake, runCfg{}, "run")
	lines := dataLines(got.stdout)
	if got.code != 0 || len(lines) != 6 {
		t.Fatalf("list = %+v", got)
	}
	for i, want := range [][]string{
		{"WHAT", "WHO", "WHEN", "TOOK", "RESULT"},
		{"systemctl restart nginx", "olena", "12 s", "3 ok"},
		{"(hidden)", "user 7 (token)"},
		{"restart-web", "schedule"},
		{"--do system.facts", "5 min 0 s so far"},
		{"xxx...", "  -  "},
	} {
		for _, text := range want {
			if !strings.Contains(lines[i], text) {
				t.Errorf("line %d = %q, want %q", i, lines[i], text)
			}
		}
	}
	if strings.Contains(got.stdout, "\x1b") {
		t.Errorf("a title reaches the terminal unclean: %q", got.stdout)
	}
	for id, n := range fake.polls {
		t.Errorf("run %s was read %d times for the list", id, n)
	}

	var items []map[string]any
	if got := runCLI(t, fake, runCfg{}, "run", "-o", "json"); json.Unmarshal([]byte(got.stdout), &items) != nil || len(items) != 5 {
		t.Fatalf("json = %q", got.stdout)
	}
	for _, field := range []string{"id", "task", "state", "createdAt", "finishedAt", "targets", "createdBy", "title", "createdByName"} {
		if _, ok := items[0][field]; !ok {
			t.Errorf("json has no %q: %v", field, items[0])
		}
	}
}
