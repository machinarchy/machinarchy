package bootstrap

import (
	"database/sql"
	"net/http"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// No Control Manager runs here: the API alone reports what waits, and the age
// of a queued run grows while nothing picks it up.
func TestAPIServesBacklogAgesWithoutControlManager(t *testing.T) {
	path := newDBPath(t)
	s := startSessionServer(t, path, sessionKeyA)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`INSERT INTO operations (id, workspace_id, task_name, state, revision, spec_encrypted, created_at)
		VALUES ('op-queued', 1, 'command', 'Queued', 1, 'x', ?)`,
		time.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000000000Z")); err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^machinarchy_oldest_queued_run_age_seconds (\S+)$`)
	age := func() float64 {
		t.Helper()
		status, body := s.client.call(http.MethodGet, "/metrics", "", nil)
		match := line.FindSubmatch(body)
		if status != http.StatusOK || match == nil {
			t.Fatalf("status %d, no age in:\n%s", status, body)
		}
		value, err := strconv.ParseFloat(string(match[1]), 64)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	first := age()
	time.Sleep(50 * time.Millisecond)
	if second := age(); first < 3600 || second <= first {
		t.Fatalf("ages %v then %v, want over an hour and growing", first, second)
	}
}
