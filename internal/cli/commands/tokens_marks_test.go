package commands_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The list marks the tokens to look at. It changes nothing by itself, and what
// a script reads stays as it was.
func TestTokensMarksUnusedAndEnding(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	far := now.Add(100 * day)
	server := newAuthServer(t, false)
	path := ownerConfig(t, server)

	cases := []struct {
		name, mark string
		token      issued
	}{
		{"in-use", "", issued{Expires: far, LastUsed: now.Add(-time.Hour)}},
		{"used-89-days-ago", "", issued{Expires: far, LastUsed: now.Add(-90*day + time.Minute)}},
		{"used-90-days-ago", "not used for 90 days", issued{Expires: far, LastUsed: now.Add(-90 * day)}},
		{"never", "never used", issued{Expires: far}},
		{"ends-later", "", issued{Expires: now.Add(14*day + time.Minute), LastUsed: now}},
		{"ends-in-14", "ends in 14 days", issued{Expires: now.Add(14 * day), LastUsed: now}},
		{"ends-in-1", "ends in 1 day", issued{Expires: now.Add(30 * time.Hour), LastUsed: now}},
		{"ends-soon", "ends in less than a day", issued{Expires: now.Add(time.Hour), LastUsed: now}},
		{"both", "never used, ends in 3 days", issued{Expires: now.Add(3*day + time.Hour)}},
		{"expired", "", issued{Expires: now.Add(-time.Hour)}},
		{"revoked", "", issued{Expires: now.Add(day), Revoked: true}},
	}
	server.mu.Lock()
	for i, tc := range cases {
		token := tc.token
		token.ID, token.Name, token.Role = 100+i, tc.name, "reader"
		server.tokens["secret-"+tc.name] = &token
	}
	server.mu.Unlock()

	got := runAuth(t, authRun{config: path, now: now}, "tokens")
	if got.code != 0 {
		t.Fatalf("result = %+v", got)
	}
	rows := map[string]string{}
	for line := range strings.Lines(got.stdout) {
		if fields := strings.Fields(line); len(fields) > 1 {
			rows[fields[1]] = strings.TrimSpace(line)
		}
	}
	for _, tc := range cases {
		row, found := rows[tc.name]
		if !found {
			t.Errorf("no row for %s in %q", tc.name, got.stdout)
			continue
		}
		state := "active"
		if tc.name == "expired" || tc.name == "revoked" {
			state = tc.name
		}
		if _, mark, _ := strings.Cut(row, " all "); strings.Join(strings.Fields(mark), " ") != strings.TrimSpace(state+" "+tc.mark) {
			t.Errorf("%s: %q, want %q after the state", tc.name, row, tc.mark)
		}
	}

	for _, format := range []string{"json", "yaml"} {
		got := runAuth(t, authRun{config: path, now: now}, "tokens", "-o", format)
		if got.code != 0 || strings.Contains(got.stdout, "never used") || strings.Contains(got.stdout, "ends in") || strings.Contains(got.stdout, "not used for") {
			t.Errorf("-o %s = %+v, want no marks", format, got)
		}
		var items []map[string]any
		if format == "json" {
			if err := json.Unmarshal([]byte(got.stdout), &items); err != nil || len(items) != len(cases) {
				t.Errorf("-o json = %v, %d items", err, len(items))
			}
		}
	}
	if n := len(server.saw("DELETE", "/api/v1/tokens")); n != 0 {
		t.Errorf("listing revoked %d tokens", n)
	}
	for _, request := range server.requests {
		if request.Method != "GET" {
			t.Errorf("listing sent %s %s", request.Method, request.Path)
		}
	}
}
