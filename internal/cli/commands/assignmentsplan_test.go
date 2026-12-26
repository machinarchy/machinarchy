package commands_test

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/commands"
)

const (
	planPath = "/api/v1/managed/config-plans/p1"
	// Everything a host or a server names tries to drive the terminal.
	hostile = `\u001b[2J\u202e`
)

func planJSON(state, extra string, hosts ...string) string {
	return `{"id":"p1","assignmentId":"a1","assignmentVersion":3,"configurationId":"` + motdID + `","revision":2,"documentSha256":"bb",` +
		`"createdAt":"2026-12-02T10:00:00Z","createdBy":{"userId":7},"state":"` + state + `"` + extra + `,"hosts":[` + strings.Join(hosts, ",") + `]}`
}

func planHostJSON(name, state, extra string, items ...string) string {
	return `{"hostId":"h-` + name + `","name":"` + name + `","operationId":"0b1c2d3e-0000-4000-8000-000000000001","state":"` + state + `"` +
		extra + `,"items":[` + strings.Join(items, ",") + `]}`
}

var (
	compliantItem = `{"id":"a","type":"file","status":"compliant","fingerprint":"sha256:aa"}`
	driftedItem   = `{"id":"a","type":"file","status":"drifted","truncated":true,"changes":[{"property":"mode","from":"0600` + hostile + `","to":"0644"}]}`
	conflictItem  = `{"id":"a","type":"file","status":"not_run","error":{"class":"conflict"},` +
		`"conflicts":[{"itemId":"a","assignmentId":"a9","assignmentName":"base` + hostile + `","otherItemId":"b"}]}`
	failedItem = `{"id":"a","type":"file","status":"failed","error":{"class":"io_error","message":"no` + hostile + `"}}`

	observedPlan = planJSON("complete", `,"hash":"sha256:cc"`, planHostJSON("web-01", "observed", "", driftedItem),
		planHostJSON("web-02", "observed", "", compliantItem))
	pendingPlan = planJSON("pending", "", planHostJSON("web-01", "pending", ""))
)

// planServer answers a plan request with created and each later read with the
// next of reads, the last one repeating.
func planServer(t *testing.T, created, runState string, reads ...string) *apiServer {
	t.Helper()
	base := configsServer(t)
	var polls atomic.Int32

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/managed/config-assignments/a1/plans":
			jsonReply(http.StatusCreated, created)(w, r)
		case r.Method == http.MethodGet && r.URL.Path == planPath && len(reads) > 0:
			jsonReply(http.StatusOK, reads[min(int(polls.Add(1))-1, len(reads)-1)])(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/v1/managed/operations/"):
			jsonReply(http.StatusOK, `{"id":"0b1c2d3e-0000-4000-8000-000000000001","status":{"state":"`+runState+`"}}`)(w, r)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	})
}

func TestAssignmentsPlan(t *testing.T) {
	t.Cleanup(commands.SetRunPoll(time.Millisecond))
	request := []string{"assignments", "plan", "web-motd"}
	read := []string{"assignments", "plan", "--id", "p1"}
	failedHost := planHostJSON("web-03", "failed", `,"errorClass":"task_not_allowed_on_host"`)
	okHost := planHostJSON("web-01", "observed", "", compliantItem)
	conflictHost := planHostJSON("web-02", "observed", "", conflictItem)

	cases := []struct {
		name              string
		created, runState string
		reads             []string
		args              []string
		code              int
		want              []string
		absent            []string
	}{
		{name: "waits and shows drift", created: pendingPlan, runState: "Running", reads: []string{pendingPlan, observedPlan}, args: request,
			want: []string{"Plan p1 requested", "web-01  observed", "a (file)  drifted", "mode: 0600 -> 0644", "details were cut", "1 to change · 1 already right, on 2 hosts.\nPlan p1: complete", "Hash sha256:cc"}},
		{name: "shows what requires a drifted item", reads: []string{planJSON("complete", "", planHostJSON("web-01", "observed", "",
			`{"id":"a","type":"file","status":"drifted","dependents":["b","c`+hostile+`"]}`))}, args: read,
			want: []string{"required by: b, c"}},
		{name: "reads by ID without requesting", reads: []string{observedPlan}, args: read, want: []string{"Assignment a1, revision 2"},
			absent: []string{"requested. No host", "required by"}},
		{name: "a reader sees statuses only", reads: []string{planJSON("complete", "", planHostJSON("web-01", "observed", "",
			`{"id":"a","type":"file","status":"drifted"}`))}, args: read, want: []string{"drifted", "Statuses only"}, absent: []string{"->", "Hash"}},
		{name: "conflict", reads: []string{planJSON("complete", "", okHost, conflictHost)}, args: read, code: 7,
			want: []string{"a (file)  conflict", "also in assignment base, item b"}},
		{name: "some hosts failed outranks conflict", reads: []string{planJSON("complete", "", conflictHost, failedHost)}, args: read, code: 8,
			want: []string{"0 to change · 0 already right · 1 not checked, on 2 hosts. No result from 1 host.", "web-03  failed: task_not_allowed_on_host", "machinarchy assignments allow-list a1"}},
		{name: "says what a code means", reads: []string{planJSON("complete", "", planHostJSON("web-03", "failed", `,"errorClass":"privileged_executor_missing","explanation":{`+
			`"summary":"The host has no root service.","ran":"no","why":"It is not installed`+hostile+`.","next":"Ask an owner.","command":"machinarchy hosts show web-03"}`))}, args: read, code: 9,
			want: []string{"web-03  failed: The host has no root service. It is not installed", "Next: Ask an owner.", "    machinarchy hosts show web-03", "(privileged_executor_missing)"}, absent: []string{"Ran:"}},
		{name: "an item outside the host's list names the command", reads: []string{planJSON("complete", "", okHost, planHostJSON("web-02", "observed", "",
			`{"id":"a","type":"file","status":"failed","error":{"class":"not_allowed"}}`))}, args: read, code: 8,
			want: []string{"machinarchy assignments allow-list a1"}},
		{name: "a failed item fails its host", reads: []string{planJSON("complete", "", planHostJSON("web-01", "observed", "", failedItem))},
			args: read, code: 9, want: []string{"failed: io_error, no"}, absent: []string{"allow-list"}},
		{name: "an unknown status is not success", reads: []string{planJSON("complete", "", okHost,
			planHostJSON("web-02", "observed", "", `{"id":"a","type":"file","status":"new"}`))}, args: read, code: 8},
		{name: "expired", reads: []string{planJSON("expired", "", planHostJSON("web-01", "observed", ""))}, args: read, code: 1,
			want: []string{"Request a new plan"}},
		{name: "wait timeout", reads: []string{pendingPlan}, runState: "Running", args: append(read, "--wait-timeout", "30ms"), code: 5,
			want: []string{"Still pending after 30ms", "assignments plan --id p1"}},
		{name: "waits for approval", created: pendingPlan, runState: "PendingApproval", args: request, code: 10,
			want: []string{"machinarchy run r-0b1c2d3e --approve"}},
		{name: "quiet prints the ID", created: observedPlan, args: append(request, "-q"), want: []string{"p1"}, absent: []string{"web-01"}},
		{name: "JSON keeps the exit code", reads: []string{planJSON("complete", "", conflictHost)}, args: append(read, "-o", "json"), code: 7,
			want: []string{`"assignmentName"`}},
		{name: "shows config policy violations", reads: []string{planJSON("complete", `,"configPolicies":{"evaluated":true,"totalViolations":3,`+
			`"policies":[{"policyId":"p","name":"limits`+hostile+`","revision":2},{"policyId":"q","name":"newer","revision":1,"notEvaluated":true}],`+
			`"violations":[{"policyId":"p","name":"limits`+hostile+`","revision":2,"ruleId":"etc","check":"forbidden_path","itemId":"a"},`+
			`{"policyId":"p","name":"limits","revision":2,"ruleId":"targets","check":"max_targets"}]}`, okHost)}, args: read,
			want: []string{"Config policies: 1 checked, 3 violations", "newer revision 1: not evaluated",
				"limits revision 2, rule etc (forbidden_path): item a", "rule targets (max_targets)", "and 1 more"}},
		{name: "a plan that was not evaluated", reads: []string{planJSON("complete", `,"configPolicies":{"evaluated":false}`, okHost)}, args: read,
			want: []string{"this plan was not evaluated"}, absent: []string{"violations"}},
		{name: "no config policies", reads: []string{planJSON("complete", `,"configPolicies":{"evaluated":true,"policies":[]}`, okHost)}, args: read,
			absent: []string{"Config policies"}},
		{name: "shows declared impact", reads: []string{planJSON("complete", `,"impact":{"truncated":true,"relationships":[{"id":"r","distance":1,`+
			`"from":{"hostId":"h2","name":"web`+hostile+`","service":"shop.service`+hostile+`"},"to":{"hostId":"h1","name":"db"}}]}`, okHost)}, args: read,
			want: []string{"from declared relationships only", "web (shop.service) depends on db, distance 1", "list is incomplete"}},
		{name: "nothing declared is not nothing depending", reads: []string{planJSON("complete", `,"impact":{"relationships":[],"truncated":false}`, okHost)},
			args: read, want: []string{"no declared relationship", "Others may still depend"}},
		{name: "a server without impact", reads: []string{observedPlan}, args: read, absent: []string{"Impact"}},
		{name: "unknown plan", args: []string{"assignments", "plan", "--id", "p2"}, code: 6, want: []string{"no plan"}},
		{name: "neither name nor ID", args: []string{"assignments", "plan"}, code: 2},
		{name: "both name and ID", args: append(request, "--id", "p1"), code: 2},
		{name: "an ID that is a path", args: []string{"assignments", "plan", "--id", "../secrets"}, code: 2},
		{name: "dry run is refused", args: append(request, "--dry-run"), code: 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := planServer(t, c.created, c.runState, c.reads...)
			got := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, c.args...)...)
			all := got.stdout + got.stderr
			if got.code != c.code {
				t.Fatalf("result = %+v, want code %d", got, c.code)
			}
			for _, want := range c.want {
				if !strings.Contains(all, want) {
					t.Errorf("output lacks %q: %+v", want, got)
				}
			}
			for _, absent := range c.absent {
				if strings.Contains(all, absent) {
					t.Errorf("output has %q: %+v", absent, got)
				}
			}
			// Server strings never reach the terminal as they came; JSON escapes them itself.
			if !strings.Contains(strings.Join(c.args, " "), "json") && strings.ContainsAny(all, "\x1b\u202e") {
				t.Errorf("unsanitized output: %q", all)
			}
			if c.code == 2 && server.count() != 0 {
				t.Errorf("a usage error sent %d requests", server.count())
			}
		})
	}
}

func TestAssignmentsPlans(t *testing.T) {
	summary := `{"id":"p1","assignmentId":"a1` + hostile + `","assignmentVersion":3,"configurationId":"` + motdID + `","revision":2,` +
		`"documentSha256":"bb","createdAt":"2026-12-02T10:00:00Z","createdBy":{"userId":7},"items":2,"hosts":3,"applied":true}`
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/managed/config-assignments/web-motd":
			jsonReply(http.StatusOK, webAssignment)(w, r)
		case r.URL.Query().Get("assignmentId") != "a1":
			jsonReply(http.StatusNotFound, `{"error":{"code":"not_found"}}`)(w, r)
		case r.URL.Query().Get("cursor") == "":
			jsonReply(http.StatusOK, `{"items":[`+summary+`],"nextCursor":"more"}`)(w, r)
		default:
			jsonReply(http.StatusOK, `{"items":[`+strings.Replace(summary, `"p1"`, `"second-page"`, 1)+`]}`)(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")

	result := execute(t, nil, "", "--config", config, "assignments", "plans", "web-motd")
	if result.code != 0 || !strings.Contains(result.stdout, "p1") || !strings.Contains(result.stdout, "second-page") ||
		!strings.Contains(result.stdout, "yes") || strings.Contains(result.stdout, hostile) {
		t.Fatalf("exit %d:\n%s%s", result.code, result.stdout, result.stderr)
	}
	// Without the route, as on an older server.
	result = execute(t, nil, "", "--config", config, "assignments", "plans")
	if result.code == 0 || !strings.Contains(result.stderr, "cannot list plans") {
		t.Fatalf("exit %d:\n%s%s", result.code, result.stdout, result.stderr)
	}
}
