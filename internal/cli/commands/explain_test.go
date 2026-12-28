package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

// A failed apply must be understandable from explain alone (vision H1).
func TestExplainCommands(t *testing.T) {
	isolate(t)
	const explanation = `{"hostId":"h1","auditIncluded":true,"entries":[{"hostId":"h1","hostName":"web-01",` +
		`"assignment":{"id":"a1","name":"web-motd","mode":"detect","version":3,"updatedAt":"2026-12-09T09:00:00Z","updatedBy":1,` +
		`"events":[{"id":1,"occurredAt":"2026-12-09T10:00:00Z","actorUsername":"olena","action":"config_assignment.applied","outcome":"success"}]},` +
		`"revision":{"configurationId":"c1","number":2,"sha256":"x","createdAt":"2026-12-09T08:00:00Z","createdBy":1},"matched":true,` +
		`"desired":[{"id":"motd","type":"file","path":"/etc/motd"}],` +
		`"lastPlan":{"id":"p1","revision":2,"createdAt":"2026-12-09T09:30:00Z","createdBy":{"userId":2},` +
		`"host":{"hostId":"h1","name":"web-01","state":"succeeded","items":[{"id":"motd","type":"file","status":"drifted","changes":[{"property":"mode","from":"0600","to":"0644"}]}]}},` +
		`"lastApply":{"planId":"p1","revision":2,"createdAt":"2026-12-09T10:00:00Z","createdBy":{"userId":2},` +
		`"host":{"hostId":"h1","name":"web-01","operationId":"op1","state":"failed","errorClass":"items_failed",` +
		`"items":[{"id":"motd","type":"file","status":"failed","error":{"class":"stale_plan","message":"changed since` + hostile + `"}}]}},` +
		`"reasons":[{"source":"apply","itemId":"motd","class":"stale_plan","message":"changed since` + hostile + `"},` +
		`{"source":"apply","itemId":"nginx","class":"skipped","blockedBy":["motd"]},{"source":"enforcement","class":"paused","message":"upgrade"}]}]}`
	base := configsServer(t)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/hosts/h1/explain", "GET /api/v1/managed/config-assignments/web-motd/items/motd/explain":
			jsonReply(http.StatusOK, explanation)(w, r)
		case "GET /api/v1/managed/hosts/h2/explain":
			jsonReply(http.StatusOK, `{"hostId":"h2","auditIncluded":false,"entries":[]}`)(w, r)
		case "GET /api/v1/managed/config-assignments/web-motd/items/hidden/explain":
			jsonReply(http.StatusOK, strings.Replace(explanation, `"desired":[{"id":"motd","type":"file","path":"/etc/motd"}]`,
				`"desired":[],"textHidden":true,"itemNames":[{"id":"motd","type":"file","target":"/etc/motd"}]`, 1))(w, r)
		case "GET /api/v1/managed/config-assignments/web-motd/items/none/explain":
			jsonReply(http.StatusNotFound, `{"code":"not_found","message":"no such item"}`)(w, r)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")
	run := func(args ...string) result {
		t.Helper()
		return execute(t, nil, "", append([]string{"--config", config}, args...)...)
	}

	for _, args := range [][]string{{"explain", "host", "web-01"}, {"explain", "item", "web-motd", "motd"}} {
		got := run(args...)
		for _, want := range []string{"web-01: assignment web-motd", "Revision 2", "apply, item motd: stale_plan, changed since",
			"blocked by motd", "enforcement is paused, upgrade", "Last apply: failed: items_failed", "run op1", "by user 2",
			"mode: 0600 -> 0644", `"path":"/etc/motd"`, "config_assignment.applied", "by olena"} {
			if got.code != 0 || !strings.Contains(got.stdout, want) {
				t.Errorf("%v lacks %q: %+v", args, want, got)
			}
		}
		if strings.ContainsAny(got.stdout+got.stderr, "\x1b\u202e") {
			t.Errorf("unsanitized output: %q", got.stdout)
		}
	}
	if got := run("explain", "host", "web-01", "-o", "json"); got.code != 0 || !strings.Contains(got.stdout, `"lastApply"`) {
		t.Errorf("json = %+v", got)
	}
	if got := run("explain", "item", "web-motd", "hidden"); got.code != 0 || !strings.Contains(got.stdout, "motd  file  /etc/motd") ||
		!strings.Contains(got.stdout, "owners and operators only") {
		t.Errorf("without the text = %+v", got)
	}
	if got := run("explain", "item", "web-motd", "none"); got.code != 6 || !strings.Contains(got.stderr, "no item") {
		t.Errorf("unknown item = %+v", got)
	}
	if got := run("explain", "item", "web-motd", ".."); got.code != 2 {
		t.Errorf("bad item = %+v", got)
	}
}
