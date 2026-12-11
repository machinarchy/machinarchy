package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestComplianceReport(t *testing.T) {
	page := func(host, result, reason, next string) string {
		return `{"pack":"debian-base","incomplete":false,"environments":[{"environmentId":0,"hosts":2,"checks":[{"checkId":"no-telnet-server","pass":1,"fail":0,"unknown":1}]}],` +
			`"hosts":[{"hostId":"` + host + `","name":"` + host + `","checks":[{"checkId":"no-telnet-server","doesNotProve":"that no other telnet server runs","result":"` + result +
			`","reason":"` + reason + `","items":[{"itemId":"no-telnetd","status":"unknown","reason":"` + reason + `","errorClass":"unreachable","assignmentName":"base"}]}]}],"nextCursor":"` + next + `"}`
	}
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api/v1/managed/compliance-report" || r.URL.Query().Get("pack") != "debian-base":
			jsonReply(http.StatusNotFound, `{"message":"there is no such baseline pack"}`)(w, r)
		case r.URL.Query().Get("cursor") == "":
			jsonReply(http.StatusOK, page("web-a", "pass", "", "web-a"))(w, r)
		default:
			// A result this CLI does not know is never shown as a pass.
			jsonReply(http.StatusOK, page("web-b", "excellent", "error", ""))(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "compliance", "report", "debian-base")
	if got.code != 0 {
		t.Fatalf("exit = %d\n%s%s", got.code, got.stdout, got.stderr)
	}
	for _, want := range []string{"PASS", "UNKNOWN", "web-a", "web-b", "unknown", "error", "does not prove that no other telnet server runs", "optional"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "excellent") {
		t.Errorf("stdout shows an unknown result:\n%s", got.stdout)
	}
	got = execute(t, nil, "", "--config", config, "compliance", "report", "debian-base", "-o", "json")
	if got.code != 0 || !strings.Contains(got.stdout, `"web-b"`) || !strings.Contains(got.stdout, `"errorClass"`) {
		t.Errorf("json = %d\n%s%s", got.code, got.stdout, got.stderr)
	}
	if got = execute(t, nil, "", "--config", config, "compliance", "report", "nope"); got.code != 6 {
		t.Errorf("unknown pack exit = %d\n%s", got.code, got.stderr)
	}
	if got = execute(t, nil, "", "--config", config, "compliance", "report", "debian-base", "--host", "a", "--environment", "b"); got.code != 2 {
		t.Errorf("both filters exit = %d\n%s", got.code, got.stderr)
	}
}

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
