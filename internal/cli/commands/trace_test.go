package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

// Any applied change must trace to a revision and a person (vision H2).
func TestTraceCommands(t *testing.T) {
	isolate(t)
	const run = "11111111-2222-4333-8444-555555555555"
	const provenance = `{"assignmentId":"a1","revision":{"configurationId":"c1","number":2,"sha256":"abc","createdAt":"2026-12-09T08:00:00Z","createdBy":1},` +
		`"plan":{"id":"p1","createdAt":"2026-12-09T09:30:00Z","createdBy":{"userId":2}},` +
		`"applies":[{"createdAt":"2026-12-09T10:00:00Z","createdBy":{"userId":3,"apiTokenId":7},"rolloutId":"ro1",` +
		`"operations":[{"id":"` + run + `","createdAt":"2026-12-09T10:00:00Z","createdBy":{"userId":3},"state":"Succeeded",` +
		`"approval":{"expiresAt":"2026-12-10T10:00:00Z","decision":"approved","decidedByUserId":4,"decidedAt":"2026-12-09T10:05:00Z"},` +
		`"hosts":[{"hostId":"h1","name":"web-01` + hostile + `","state":"succeeded"}]}]}],` +
		`"auditIncluded":true,"events":[{"id":1,"occurredAt":"2026-12-09T10:00:00Z","actorUsername":"olena","action":"config_assignment.applied","outcome":"success"}]}`
	base := configsServer(t)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/config-plans/p1/provenance", "GET /api/v1/managed/operations/" + run + "/provenance":
			jsonReply(http.StatusOK, provenance)(w, r)
		case "GET /api/v1/managed/config-plans/p2/provenance":
			jsonReply(http.StatusOK, `{"assignmentId":"a1","revision":{"configurationId":"c1","number":1,"sha256":"abc","createdBy":0},`+
				`"plan":{"id":"p2","createdAt":"2026-12-09T09:30:00Z","createdBy":{}},"applies":[],"auditIncluded":false}`)(w, r)
		case "GET /api/v1/managed/config-plans/none/provenance":
			jsonReply(http.StatusNotFound, `{"code":"not_found","message":"no such plan"}`)(w, r)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")
	cli := func(args ...string) result {
		t.Helper()
		return execute(t, nil, "", append([]string{"--config", config}, args...)...)
	}

	for _, args := range [][]string{{"trace", "plan", "p1"}, {"trace", "run", run}} {
		got := cli(args...)
		for _, want := range []string{"Revision 2 of configuration c1", "published " + local("2026-12-09T08:00:00Z") + " by user 1",
			"requested " + local("2026-12-09T09:30:00Z") + " by user 2", "by user 3 with API token 7, rollout ro1", "run " + run + "  Succeeded",
			"approved " + local("2026-12-09T10:05:00Z") + " by user 4", "web-01", "config_assignment.applied", "by olena"} {
			if got.code != 0 || !strings.Contains(got.stdout, want) {
				t.Errorf("%v lacks %q: %+v", args, want, got)
			}
		}
		if strings.ContainsAny(got.stdout+got.stderr, "\x1b\u202e") {
			t.Errorf("unsanitized output: %q", got.stdout)
		}
	}
	got := cli("trace", "plan", "p2")
	for _, want := range []string{"publisher not recorded", "by the server", "never applied", "owner's login session"} {
		if got.code != 0 || !strings.Contains(got.stdout, want) {
			t.Errorf("unapplied plan lacks %q: %+v", want, got)
		}
	}
	if got := cli("trace", "plan", "p1", "-o", "json"); got.code != 0 || !strings.Contains(got.stdout, `"applies"`) {
		t.Errorf("json = %+v", got)
	}
	if got := cli("trace", "plan", "none"); got.code != 6 || !strings.Contains(got.stderr, "no applied or current plan") {
		t.Errorf("unknown plan = %+v", got)
	}
	for _, args := range [][]string{{"trace", "plan", ".."}, {"trace", "run", ".."}} {
		if got := cli(args...); got.code != 2 {
			t.Errorf("%v = %+v", args, got)
		}
	}
}
