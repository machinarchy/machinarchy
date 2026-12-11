package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestCompliancePacks(t *testing.T) {
	const packs = `{"items":[` +
		`{"name":"debian-base","title":"Base","checks":[{"id":"a"}],"document":"apiVersion: machinarchy.io/config/v1\nitems:\n  - id: a\n"},` +
		`{"name":"debian-ssh","title":"SSH","warnings":["This pack can lock you out."],"checks":[{"id":"b","doesNotProve":"x"}],"document":"items: []\n"}]}`
	cases := []struct {
		name         string
		args         []string
		old          bool
		code         int
		stdout       []string
		stderr       []string
		silentStderr bool
	}{
		{name: "list", args: []string{"compliance", "packs"}, stdout: []string{"NAME", "debian-base", "debian-ssh"}},
		{name: "quiet", args: []string{"compliance", "packs", "-q"}, stdout: []string{"debian-base\ndebian-ssh\n"}},
		{name: "show", args: []string{"compliance", "packs", "show", "debian-base"},
			stdout: []string{"apiVersion: machinarchy.io/config/v1\nitems:\n  - id: a\n"}, silentStderr: true},
		{name: "show warns first", args: []string{"compliance", "packs", "show", "debian-ssh"},
			stdout: []string{"items: []"}, stderr: []string{"Warning: This pack can lock you out."}},
		{name: "json", args: []string{"compliance", "packs", "show", "debian-ssh", "-o", "json"},
			stdout: []string{`"warnings"`, `"doesNotProve"`}, silentStderr: true},
		{name: "unknown", args: []string{"compliance", "packs", "show", "nope"}, code: 6, stderr: []string{"no baseline pack"}},
		{name: "older server", args: []string{"compliance", "packs"}, old: true, code: 6, stderr: []string{"predate"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.old || r.URL.Path != "/api/v1/managed/compliance-packs" {
					jsonReply(http.StatusNotFound, `{"message":"not found"}`)(w, r)
					return
				}
				jsonReply(http.StatusOK, packs)(w, r)
			})
			got := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, tc.args...)...)
			if got.code != tc.code {
				t.Fatalf("exit = %d, want %d\n%s%s", got.code, tc.code, got.stdout, got.stderr)
			}
			for _, want := range tc.stdout {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("stdout lacks %q:\n%s", want, got.stdout)
				}
			}
			for _, want := range tc.stderr {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
				}
			}
			if tc.silentStderr && got.stderr != "" {
				t.Errorf("stderr = %q, want nothing", got.stderr)
			}
		})
	}
}
