package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	anna = iota + 1
	ben
	cleo
	dan
	eve
)

var peopleNames = map[int]string{anna: "anna", ben: "ben", cleo: "cleo", dan: "dan", eve: "eve"}

func TestCheckOnePerson(t *testing.T) {
	t.Parallel()
	setup := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	grant := func(by, to int, at time.Time) MemberGrant {
		return MemberGrant{UserID: to, Username: peopleNames[to], GrantedBy: by, GrantedByName: peopleNames[by], GrantedAt: at}
	}
	ago := func(by, to int, d time.Duration) MemberGrant { return grant(by, to, now.Add(-d)) }

	for name, tc := range map[string]struct {
		requester, approver int
		grants              []MemberGrant
		now                 time.Time
		from                time.Time // zero: allowed
		text                string
	}{
		// The four rows of ADR-122.
		"the requester raised the approver": {requester: anna, approver: ben, grants: []MemberGrant{ago(anna, ben, day)}, from: now.Add(6 * day), text: "anna set up ben on 2026-06-14."},
		"turned round":                      {requester: ben, approver: anna, grants: []MemberGrant{ago(anna, ben, day)}, from: now.Add(6 * day), text: "anna set up ben on 2026-06-14."},
		"two new accounts": {requester: ben, approver: cleo, grants: []MemberGrant{ago(anna, ben, day), ago(anna, cleo, 2*day)}, from: now.Add(5 * day),
			text: "anna set up ben on 2026-06-14, anna set up cleo on 2026-06-13."},
		"one step further": {requester: anna, approver: cleo, grants: []MemberGrant{ago(anna, ben, 3*day), ago(ben, cleo, day)}, from: now.Add(4 * day),
			text: "anna set up ben on 2026-06-12, ben set up cleo on 2026-06-14."},

		"nobody was set up":              {requester: ben, approver: anna},
		"an owner outside the trail":     {requester: ben, approver: dan, grants: []MemberGrant{ago(anna, ben, day), ago(anna, cleo, day)}},
		"set up by unconnected people":   {requester: ben, approver: cleo, grants: []MemberGrant{ago(anna, ben, day), ago(dan, cleo, day)}},
		"one second before the end":      {requester: anna, approver: ben, grants: []MemberGrant{ago(anna, ben, 7*day-time.Second)}, from: now.Add(time.Second)},
		"after 7 days":                   {requester: anna, approver: ben, grants: []MemberGrant{ago(anna, ben, 7*day)}},
		"an old step cuts the trail":     {requester: anna, approver: cleo, grants: []MemberGrant{ago(anna, ben, 8*day), ago(ben, cleo, day)}},
		"a grant from a clock ahead":     {requester: anna, approver: ben, grants: []MemberGrant{ago(anna, ben, -time.Hour)}, from: now.Add(7*day + time.Hour)},
		"two that raised each other":     {requester: ben, approver: cleo, grants: []MemberGrant{ago(cleo, ben, day), ago(ben, cleo, 2*day)}, from: now.Add(6 * day), text: "cleo set up ben on"},
		"a loop beside the way":          {requester: dan, approver: ben, grants: []MemberGrant{ago(cleo, ben, day), ago(ben, cleo, day)}},
		"raised by the requester again":  {requester: anna, approver: ben, grants: []MemberGrant{ago(anna, ben, day), ago(dan, ben, 2*day)}, from: now.Add(6 * day)},
		"raised by somebody unconnected": {requester: anna, approver: ben, grants: []MemberGrant{ago(dan, ben, day)}},
		// The link that lasts longest decides, and is the one that is named.
		"two ways": {requester: anna, approver: cleo, grants: []MemberGrant{ago(anna, cleo, 6*day), ago(anna, ben, 2*day), ago(ben, cleo, day)}, from: now.Add(5 * day),
			text: "anna set up ben on 2026-06-13, ben set up cleo on 2026-06-14."},

		// The first day of the server, for good.
		"added on the first day":  {requester: anna, approver: ben, now: setup.Add(2 * day), grants: []MemberGrant{grant(anna, ben, setup.Add(day-time.Second))}},
		"added after the first":   {requester: anna, approver: ben, now: setup.Add(2 * day), grants: []MemberGrant{grant(anna, ben, setup.Add(day))}, from: setup.Add(8 * day)},
		"a first-day step is cut": {requester: anna, approver: cleo, now: setup.Add(2 * day), grants: []MemberGrant{grant(anna, ben, setup), grant(ben, cleo, setup.Add(30*time.Hour))}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			at := now
			if !tc.now.IsZero() {
				at = tc.now
			}
			err := CheckOnePerson(tc.requester, tc.approver, tc.grants, setup, at)
			if tc.from.IsZero() {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			var refusal *OnePersonError
			if !errors.As(err, &refusal) || !errors.Is(err, ErrOnePerson) {
				t.Fatalf("error = %v, want a OnePersonError", err)
			}
			if !refusal.From.Equal(tc.from) {
				t.Errorf("from = %s, want %s", refusal.From, tc.from)
			}
			if !strings.Contains(err.Error(), tc.text) {
				t.Errorf("text = %q, want %q in it", err, tc.text)
			}
			// The date is the truth: refused until it, allowed at it.
			if err := CheckOnePerson(tc.requester, tc.approver, tc.grants, setup, refusal.From.Add(-time.Nanosecond)); err == nil {
				t.Error("allowed before the date it names")
			}
			if err := CheckOnePerson(tc.requester, tc.approver, tc.grants, setup, refusal.From); err != nil {
				t.Errorf("still refused at the date it names: %v", err)
			}
		})
	}

	if err := CheckOnePerson(anna, anna, nil, setup, now); !errors.Is(err, ErrOnePerson) {
		t.Errorf("the same account = %v, want ErrOnePerson", err)
	}
}

// The minute in the text is never too early, so the day is right too.
func TestOnePersonErrorNamesAMinuteThatWorks(t *testing.T) {
	t.Parallel()
	for from, want := range map[string]string{
		"2026-06-21T23:59:00Z":           "2026-06-21 23:59 UTC",
		"2026-06-21T23:59:00.000000001Z": "2026-06-22 00:00 UTC",
		"2026-06-22T01:30:30+02:00":      "2026-06-21 23:31 UTC",
	} {
		at, err := time.Parse(time.RFC3339Nano, from)
		if err != nil {
			t.Fatal(err)
		}
		if got := (&OnePersonError{From: at}).Error(); !strings.HasSuffix(got, "you can from "+want) {
			t.Errorf("%s: %q, want it to end with %s", from, got, want)
		}
	}
}
