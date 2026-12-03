package resource

import (
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestTimetableRefused(t *testing.T) {
	for name, cron := range map[string]string{
		"empty": "", "four fields": "0 0 * *", "six fields": "0 0 0 * * *", "macro": "@daily", "name": "0 0 * jan *",
		"minute range": "60 * * * *", "hour range": "0 24 * * *", "day zero": "0 0 0 * *", "month": "0 0 * 13 *",
		"weekday 7": "0 0 * * 7", "sign": "+5 * * * *", "negative": "-5 * * * *", "zero step": "*/0 * * * *",
		"step without range": "5/10 * * * *", "reversed range": "10-5 * * * *", "empty list item": "0, * * * *",
		"every minute": "* * * * *", "every 4 minutes": "*/4 * * * *", "around the hour": "0,58 * * * *",
		"adjacent": "10,14 * * * *",
	} {
		if _, err := ParseTimetable(cron, ""); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: ParseTimetable(%q) = %v", name, cron, err)
		}
	}
	for _, zone := range []string{"Local", "Mars/Olympus", "../etc/passwd"} {
		if _, err := ParseTimetable("0 0 * * *", zone); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("zone %q = %v", zone, err)
		}
	}
	for _, cron := range []string{"0 0 30 2 *", "0 0 31 4,6 *"} {
		if _, err := (ScheduleTimetable{Cron: cron}).Next(time.Unix(0, 0)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%q occurs: %v", cron, err)
		}
	}
}

func TestTimetableNext(t *testing.T) {
	for _, tc := range []struct {
		name, cron, zone, after string
		want                    []string
	}{
		{"every five", "*/5 * * * *", "", "2026-01-01T00:00:00Z", []string{"2026-01-01T00:05:00Z", "2026-01-01T00:10:00Z"}},
		{"strictly after", "0 3 * * *", "", "2026-01-01T02:59:59Z", []string{"2026-01-01T03:00:00Z", "2026-01-02T03:00:00Z"}},
		{"sunday", "30 4 * * 0", "", "2026-12-03T00:00:00Z", []string{"2026-12-06T04:30:00Z", "2026-12-13T04:30:00Z"}},
		{"leap day", "0 0 29 2 *", "", "2026-01-01T00:00:00Z", []string{"2028-02-29T00:00:00Z", "2032-02-29T00:00:00Z"}},
		{"either day", "0 0 13 * 5", "", "2026-12-03T00:00:00Z", []string{"2026-12-04T00:00:00Z", "2026-12-11T00:00:00Z", "2026-12-13T00:00:00Z"}},
		{"star day and weekday", "0 0 */2 * 1", "", "2026-12-01T00:00:00Z", []string{"2026-12-07T00:00:00Z", "2026-12-21T00:00:00Z"}},
		{"ranges and steps", "0 8-18/5 * * 1-5", "", "2026-12-04T13:00:00Z", []string{"2026-12-04T18:00:00Z", "2026-12-07T08:00:00Z"}},
		{"zone", "0 3 * * *", "Asia/Kolkata", "2026-01-01T00:00:00Z", []string{"2026-01-01T21:30:00Z"}},
		// Europe/Berlin jumps from 02:00 to 03:00 on 29 March 2026.
		{"skipped wall time", "30 2 * * *", "Europe/Berlin", "2026-03-28T12:00:00Z", []string{"2026-03-30T00:30:00Z"}},
		// 02:00-03:00 happens twice on 25 October 2026: only the first fires.
		{"repeated wall time", "30 2 * * *", "Europe/Berlin", "2026-10-24T12:00:00Z", []string{"2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"}},
		{"inside the repeat", "30 2 * * *", "Europe/Berlin", "2026-10-25T00:30:00Z", []string{"2026-10-26T01:30:00Z"}},
		// Lord Howe moves by half an hour.
		{"half hour change", "15 2 * * *", "Australia/Lord_Howe", "2026-10-03T00:00:00Z", []string{"2026-10-04T15:15:00Z"}},
	} {
		table, err := ParseTimetable(tc.cron, tc.zone)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		at, err := time.Parse(time.RFC3339, tc.after)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.want {
			next, ok := table.Next(at)
			if !ok || next.Format(time.RFC3339) != want {
				t.Errorf("%s: Next(%s) = %s, %v; want %s", tc.name, at.Format(time.RFC3339), next.Format(time.RFC3339), ok, want)
				break
			}
			at = next
		}
	}
}

func TestScheduleSpec(t *testing.T) {
	valid := func() ScheduleSpec {
		return ScheduleSpec{Timetable: ScheduleTimetable{Cron: "0 3 * * *"}, Run: &RunSpec{Argv: []string{"uptime"}},
			Targets: &domain.TargetRule{Selector: "tier=web"}, MaxTargets: 5}
	}
	spec := valid()
	if err := spec.Normalize(); err != nil || spec.Timetable.TimeZone != "UTC" || spec.Timetable.StartingDeadlineSeconds != DefaultStartingDeadlineSeconds {
		t.Fatalf("Normalize() = %+v, %v", spec.Timetable, err)
	}
	id, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*ScheduleSpec){
		"nothing to run":     func(s *ScheduleSpec) { s.Run = nil },
		"run and capability": func(s *ScheduleSpec) { s.Capability = &CapabilitySpec{Name: "system.facts"} },
		"no targets":         func(s *ScheduleSpec) { s.Targets, s.MaxTargets = nil, 0 },
		"hosts and rule":     func(s *ScheduleSpec) { s.HostIDs = []ID{id} },
		"rule without bound": func(s *ScheduleSpec) { s.MaxTargets = 0 },
		"bound too high":     func(s *ScheduleSpec) { s.MaxTargets = MaxOperationTargets + 1 },
		"bound with hosts":   func(s *ScheduleSpec) { s.Targets, s.HostIDs = nil, []ID{id} },
		"repeated host":      func(s *ScheduleSpec) { s.Targets, s.MaxTargets, s.HostIDs = nil, 0, []ID{id, id} },
		"empty rule":         func(s *ScheduleSpec) { s.Targets = &domain.TargetRule{} },
		"deadline too short": func(s *ScheduleSpec) { s.Timetable.StartingDeadlineSeconds = 59 },
		"deadline too long":  func(s *ScheduleSpec) { s.Timetable.StartingDeadlineSeconds = 86401 },
		"too frequent":       func(s *ScheduleSpec) { s.Timetable.Cron = "* * * * *" },
	} {
		spec := valid()
		change(&spec)
		if err := spec.Normalize(); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: Normalize() = %v", name, err)
		}
	}
	for _, name := range []string{"", "Nightly", "-a", string(id)} {
		if _, err := NewSchedule(1, name, valid(), ActorRef{UserID: 1}, time.Now()); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("name %q = %v", name, err)
		}
	}
}

func FuzzParseTimetable(f *testing.F) {
	for _, seed := range []string{"*/5 * * * *", "0 3 29 2 *", "0,30 1-5/2 */3 1,12 0-6", "1-0 * * * *", "0 0 31 2 *"} {
		f.Add(seed, "Europe/Berlin")
	}
	start := time.Date(2026, 3, 28, 23, 59, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, cron, zone string) {
		table, err := ParseTimetable(cron, zone)
		if err != nil {
			return
		}
		first, ok := table.Next(start)
		if !ok {
			return
		}
		second, ok := table.Next(first)
		if !first.After(start) || ok && !second.After(first) {
			t.Fatalf("%q %q: %v then %v", cron, zone, first, second)
		}
	})
}
