package resource

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"

	// The fallback time zone database for systems that have none (ADR-073 §2).
	_ "time/tzdata"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Timetable bounds (ADR-073 §2, §3).
const (
	MinScheduleGapMinutes          = 5
	MinStartingDeadlineSeconds     = 60
	MaxStartingDeadlineSeconds     = 86400
	DefaultStartingDeadlineSeconds = 300
	maxCronBytes                   = 256
	// timetableHorizonDays covers the longest gap between two leap days.
	timetableHorizonDays = 366 * 9
)

// Timetable is a parsed five-field cron expression in a time zone.
type Timetable struct {
	// Each field is a bit set of the values that match.
	minutes, hours, days, months, weekdays uint64
	// A day matches either day field when both are restricted, else both.
	eitherDay bool
	location  *time.Location
}

// ParseTimetable parses minute, hour, day of month, month and day of week
// (0 is Sunday), each "*", numbers, lists, ranges and "/step". timeZone is an
// IANA name; empty means UTC. Selected minutes must be at least
// MinScheduleGapMinutes apart, counted around the hour.
func ParseTimetable(cron, timeZone string) (*Timetable, error) {
	if len(cron) > maxCronBytes {
		return nil, fmt.Errorf("%w: cron is at most %d bytes", domain.ErrInvalidInput, maxCronBytes)
	}
	fields := strings.Fields(cron)
	if len(fields) != 5 {
		return nil, fmt.Errorf("%w: cron needs five fields: minute hour day-of-month month day-of-week", domain.ErrInvalidInput)
	}
	t := &Timetable{}
	for i, f := range []struct {
		name     string
		min, max int
		set      *uint64
	}{{"minute", 0, 59, &t.minutes}, {"hour", 0, 23, &t.hours}, {"day of month", 1, 31, &t.days}, {"month", 1, 12, &t.months}, {"day of week", 0, 6, &t.weekdays}} {
		set, err := parseCronField(fields[i], f.min, f.max)
		if err != nil {
			return nil, fmt.Errorf("%w: cron %s field: %w", domain.ErrInvalidInput, f.name, err)
		}
		*f.set = set
	}
	// As in Unix cron, a field starting with "*" does not restrict the day.
	t.eitherDay = !strings.HasPrefix(fields[2], "*") && !strings.HasPrefix(fields[4], "*")
	if !minutesApart(t.minutes, MinScheduleGapMinutes) {
		return nil, fmt.Errorf("%w: a schedule fires at most every %d minutes", domain.ErrInvalidInput, MinScheduleGapMinutes)
	}
	if timeZone == "" {
		timeZone = "UTC"
	}
	// "Local" would depend on the process that happens to evaluate it.
	location, err := time.LoadLocation(timeZone)
	if err != nil || timeZone == "Local" {
		return nil, fmt.Errorf("%w: timeZone must be an IANA time zone name", domain.ErrInvalidInput)
	}
	t.location = location
	return t, nil
}

func parseCronField(field string, low, high int) (uint64, error) {
	var set uint64
	for part := range strings.SplitSeq(field, ",") {
		span, stepText, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			var err error
			if step, err = cronNumber(stepText, 1, high); err != nil {
				return 0, err
			}
		}
		first, last := low, high
		if span != "*" {
			from, to, ranged := strings.Cut(span, "-")
			var err error
			if first, err = cronNumber(from, low, high); err != nil {
				return 0, err
			}
			switch {
			case ranged:
				if last, err = cronNumber(to, first, high); err != nil {
					return 0, err
				}
			case stepped:
				return 0, fmt.Errorf("a step needs \"*\" or a range")
			default:
				last = first
			}
		}
		for v := first; v <= last; v += step {
			set |= 1 << v
		}
	}
	return set, nil
}

func cronNumber(text string, low, high int) (int, error) {
	// Digits only: Atoi would also accept a sign.
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("values are numbers from %d to %d", low, high)
		}
	}
	value, err := strconv.Atoi(text)
	if err != nil || value < low || value > high {
		return 0, fmt.Errorf("values are numbers from %d to %d", low, high)
	}
	return value, nil
}

// minutesApart reports whether the selected minutes are at least gap apart,
// including from the last one to the first of the next hour.
func minutesApart(set uint64, gap int) bool {
	first := bits.TrailingZeros64(set)
	previous := first
	for m := first + 1; m < 60; m++ {
		if set&(1<<m) == 0 {
			continue
		}
		if m-previous < gap {
			return false
		}
		previous = m
	}
	return first+60-previous >= gap
}

// Next returns the first firing after the given time, in UTC. It is false for
// a timetable that never occurs, such as 30 February. A wall time skipped by a
// clock change does not fire; a repeated one fires at its first occurrence.
func (t *Timetable) Next(after time.Time) (time.Time, bool) {
	year, month, day := after.In(t.location).Date()
	// Calendar days are walked in UTC, which has no clock changes; one day
	// early covers a zone change that moved the local date.
	date := time.Date(year, month, day-1, 0, 0, 0, 0, time.UTC)
	for range timetableHorizonDays {
		if t.dayMatches(date) {
			for hour := range 24 {
				if t.hours&(1<<hour) == 0 {
					continue
				}
				for minute := range 60 {
					if t.minutes&(1<<minute) == 0 {
						continue
					}
					at, exists := t.instant(date.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute))
					if exists && at.After(after) {
						return at, true
					}
				}
			}
		}
		date = date.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

func (t *Timetable) dayMatches(date time.Time) bool {
	if t.months&(1<<int(date.Month())) == 0 {
		return false
	}
	ofMonth := t.days&(1<<date.Day()) != 0
	ofWeek := t.weekdays&(1<<int(date.Weekday())) != 0
	if t.eitherDay {
		return ofMonth || ofWeek
	}
	return ofMonth && ofWeek
}

// instant returns the first time the zone's clock shows wall (given as UTC).
func (t *Timetable) instant(wall time.Time) (time.Time, bool) {
	var first time.Time
	// The offsets in force around the wall time are the only candidates.
	for _, probe := range []time.Time{wall.Add(-48 * time.Hour), wall, wall.Add(48 * time.Hour)} {
		_, offset := probe.In(t.location).Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		if _, shown := candidate.In(t.location).Zone(); shown != offset {
			continue
		}
		if first.IsZero() || candidate.Before(first) {
			first = candidate
		}
	}
	return first, !first.IsZero()
}
