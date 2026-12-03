package resource

import (
	"testing"
	"time"
)

func TestScheduleDue(t *testing.T) {
	at := func(day, hour, minute, second int) time.Time {
		return time.Date(2027, 3, day, hour, minute, second, 0, time.UTC)
	}
	hourly := ScheduleTimetable{Cron: "0 * * * *", TimeZone: "UTC", StartingDeadlineSeconds: 300}
	for _, tc := range []struct {
		name       string
		first, now time.Time
		fire       time.Time
		missed     int
		next       time.Time
	}{
		{"on time", at(1, 3, 0, 0), at(1, 3, 0, 0), at(1, 3, 0, 0), 0, at(1, 4, 0, 0)},
		{"at the deadline", at(1, 3, 0, 0), at(1, 3, 5, 0), at(1, 3, 0, 0), 0, at(1, 4, 0, 0)},
		{"past the deadline", at(1, 3, 0, 0), at(1, 3, 5, 1), time.Time{}, 1, at(1, 4, 0, 0)},
		{"only the latest runs", at(1, 0, 0, 0), at(1, 3, 1, 0), at(1, 3, 0, 0), 3, at(1, 4, 0, 0)},
		{"all too late", at(1, 0, 0, 0), at(1, 3, 30, 0), time.Time{}, 4, at(1, 4, 0, 0)},
	} {
		due, err := hourly.Due(tc.first, tc.now)
		if err != nil || !due.Fire.Equal(tc.fire) || due.Missed != tc.missed || due.MissedMore || !due.Next.Equal(tc.next) {
			t.Errorf("%s = %+v, %v", tc.name, due, err)
		}
	}
	often := ScheduleTimetable{Cron: "*/5 * * * *", TimeZone: "UTC", StartingDeadlineSeconds: MaxStartingDeadlineSeconds}
	due, err := often.Due(at(1, 0, 0, 0), at(30, 0, 0, 0))
	if err != nil || !due.Fire.Equal(at(30, 0, 0, 0)) || due.Missed != maxMissedCounted || !due.MissedMore {
		t.Errorf("a long outage = %+v, %v", due, err)
	}
}
