package bootstrap

import (
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// passes moves what joins have seen of silent hosts by into the past, as if the
// time had gone by.
func passes(t *testing.T, db *sql.DB, by time.Duration) {
	t.Helper()
	rows, err := db.Query(`SELECT host_id, silent_since, silent_seen_at FROM join_hosts WHERE silent_since IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	moved := map[string][2]string{}
	for rows.Next() {
		var id, since, seen string
		if err := rows.Scan(&id, &since, &seen); err != nil {
			t.Fatal(err)
		}
		var times [2]string
		for i, text := range []string{since, seen} {
			at, err := sqldialect.ParseTime(text)
			if err != nil {
				t.Fatal(err)
			}
			times[i] = sqldialect.Time(at.Add(-by))
		}
		moved[id] = times
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	for id, times := range moved {
		if _, err := db.Exec("UPDATE join_hosts SET silent_since = '" + times[0] + "', silent_seen_at = '" + times[1] +
			"' WHERE host_id = '" + id + "'"); err != nil { //nolint:gosec // values of this test
			t.Fatal(err)
		}
	}
}

// joinUntilGone repeats join, 30 seconds of the silence apart, as the start
// script does, and returns its first answer that is not "try again".
func (s joinSetup) joinUntilGone(db *sql.DB, join func() joinAnswer) joinAnswer {
	s.c.t.Helper()
	got := join()
	for attempt := 1; attempt < 30 && got.status == http.StatusConflict; attempt++ {
		passes(s.c.t, db, 30*time.Second)
		got = join()
	}
	return got
}

// One check that finds no answer does not remove a host: it may be restarting.
func TestJoinReplacesOnlyAfterSomeMinutesOfSilence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		checks := useFakeChecks(t)
		s, db := joinServer(t, engine)
		web := s.token("web", nil)
		join := func(name, key string) joinAnswer {
			return s.join("203.0.113.80", "", map[string]any{"token": web.Token, "name": name, "hostKeys": []string{key}})
		}
		old, _ := hostKey(t)
		if got := join("old", old); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}
		next, _ := hostKey(t)
		refused := func(when string) {
			t.Helper()
			if got := join("next", next); got.status != http.StatusConflict {
				t.Fatalf("%s: join = %d %s, want 409", when, got.status, got.body)
			}
		}
		checks.silent("old")
		refused("the first look")
		refused("at once again")

		// An answer in between starts the time again.
		passes(t, db, time.Minute)
		checks.set("old", "SSHVerified", "Reachable", "True")
		refused("answering")
		checks.silent("old")
		passes(t, db, 10*time.Minute)
		refused("silent again, after an answer")

		// So does a gap in which nobody looked: the host may have been up.
		passes(t, db, time.Hour)
		refused("silent an hour ago, and not looked at since")

		// A rebuilt server is in well within the 30 tries of the start
		// script, which waits 30 seconds between them.
		for attempt := 2; ; attempt++ {
			passes(t, db, 30*time.Second)
			got := join("next", next)
			if got.status == http.StatusCreated {
				if attempt < 6 {
					t.Errorf("replaced on attempt %d: silence of some minutes is asked for", attempt)
				}
				break
			}
			if got.status != http.StatusConflict || attempt >= 30 {
				t.Fatalf("attempt %d = %d %s", attempt, got.status, got.body)
			}
		}
		if _, there := s.hosts()["old"]; there {
			t.Error("the old host is still there")
		}
	})
}
