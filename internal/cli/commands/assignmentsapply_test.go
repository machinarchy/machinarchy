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
	applyPlanID = "5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10"
	applyRoute  = "/api/v1/managed/config-plans/" + applyPlanID + "/apply"
)

func applyJSON(state string, hosts ...string) string {
	return `{"planId":"` + applyPlanID + `","assignmentId":"a1","revision":2,"createdAt":"2026-12-02T10:00:00Z","createdBy":{"userId":7},` +
		`"state":"` + state + `","hosts":[` + strings.Join(hosts, ",") + `]}`
}

var (
	changedItem = `{"id":"a","type":"file","status":"changed","hostMayHaveChanged":true,"changes":[{"property":"mode","from":"0600` +
		hostile + `","to":"0644"}]}`
	staleItem   = `{"id":"a","type":"file","status":"failed","hostMayHaveChanged":false,"error":{"class":"stale_plan","message":"no` + hostile + `"}}`
	appliedHost = planHostJSON("web-01", "applied", "", changedItem)
)

// applyServer answers the plan with plan, a submit with created and each later
// read with the next of reads. submits counts the submits.
func applyServer(t *testing.T, plan, created, runState string, submits *atomic.Int32, reads ...string) *apiServer {
	t.Helper()
	base := configsServer(t)
	var polls atomic.Int32

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/managed/config-plans/"+applyPlanID && plan != "":
			jsonReply(http.StatusOK, plan)(w, r)
		case r.Method == http.MethodPost && r.URL.Path == applyRoute:
			submits.Add(1)
			jsonReply(http.StatusCreated, created)(w, r)
		case r.Method == http.MethodGet && r.URL.Path == applyRoute && len(reads) > 0:
			jsonReply(http.StatusOK, reads[min(int(polls.Add(1))-1, len(reads)-1)])(w, r)
		case r.URL.Path == "/api/v1/managed/operations/preview":
			jsonReply(http.StatusOK, `{"hosts":[{"metadata":{"id":"h-web-01","name":"web-01"}}],"targetsHash":"x"}`)(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/v1/managed/operations/"):
			jsonReply(http.StatusOK, `{"id":"0b1c2d3e-0000-4000-8000-000000000001","status":{"state":"`+runState+`"}}`)(w, r)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	})
}

func TestAssignmentsApply(t *testing.T) {
	t.Cleanup(commands.SetRunPoll(time.Millisecond))
	drifted := strings.Replace(observedPlan, `"id":"p1"`, `"id":"`+applyPlanID+`"`, 1)
	clean := strings.Replace(planJSON("complete", `,"hash":"sha256:cc"`, planHostJSON("web-01", "observed", "", compliantItem)),
		`"id":"p1"`, `"id":"`+applyPlanID+`"`, 1)
	reader := strings.Replace(drifted, `,"hash":"sha256:cc"`, "", 1)
	pending := applyJSON("pending", planHostJSON("web-01", "pending", ""))
	done := applyJSON("complete", appliedHost)
	failedHost := planHostJSON("web-02", "failed", `,"errorClass":"outcome_unknown"`)
	apply := []string{"assignments", "apply", applyPlanID, "--yes"}
	status := []string{"assignments", "apply", applyPlanID, "--status"}

	cases := []struct {
		name                    string
		plan, created, runState string
		reads                   []string
		args                    []string
		code                    int
		submits                 int32
		want, absent            []string
	}{
		{name: "applies, waits and shows results", plan: drifted, created: pending, runState: "Running", reads: []string{done}, args: apply,
			submits: 1, want: []string{"drifted", "requested", "web-01  applied", "a (file)  changed", "mode: 0600 -> 0644", "1 changed"}},
		{name: "without confirmation", plan: drifted, args: apply[:3], code: 2, want: []string{"--yes"}},
		{name: "dry run changes nothing", plan: drifted, args: append(apply[:3:3], "--dry-run"), want: []string{"Dry run"}},
		{name: "nothing drifted", plan: clean, args: apply, want: []string{"Nothing to apply"}},
		{name: "nothing drifted but a host failed", plan: strings.Replace(planJSON("complete", `,"hash":"sha256:cc"`,
			planHostJSON("web-01", "observed", "", compliantItem), planHostJSON("web-02", "failed", `,"errorClass":"timeout"`)),
			`"id":"p1"`, `"id":"`+applyPlanID+`"`, 1), args: apply, code: 8, want: []string{"Nothing to apply"}},
		{name: "a reader cannot apply", plan: reader, args: apply, code: 3, want: []string{"runs:execute"}},
		{name: "pending plan", plan: strings.Replace(pendingPlan, `"id":"p1"`, `"id":"`+applyPlanID+`"`, 1), args: apply, code: 7},
		{name: "held for approval", plan: drifted, created: pending, runState: "PendingApproval", args: apply, code: 10, submits: 1,
			want: []string{"machinarchy run r-0b1c2d3e --approve"}},
		{name: "a stale item fails its host", reads: []string{applyJSON("complete", planHostJSON("web-01", "applied", "", staleItem))},
			args: status, code: 9, want: []string{"failed: stale_plan, no"}},
		{name: "partial failure", reads: []string{applyJSON("complete", appliedHost, failedHost)}, args: status, code: 8,
			want: []string{"web-02  failed: outcome_unknown", "Request a new plan"}, absent: []string{"allow-list"}},
		{name: "a host that allows checking only", reads: []string{applyJSON("complete", appliedHost,
			planHostJSON("web-02", "failed", `,"errorClass":"task_not_allowed_on_host"`))}, args: status, code: 8,
			want: []string{"machinarchy assignments allow-list a1"}},
		{name: "an unknown status is not success", reads: []string{applyJSON("complete",
			planHostJSON("web-01", "applied", "", `{"id":"a","type":"file","status":"surprise"}`))}, args: status, code: 9},
		{name: "expired", reads: []string{applyJSON("expired", appliedHost)}, args: status, code: 1},
		{name: "wait timeout names how to cancel", runState: "Running", reads: []string{pending}, args: append(status[:4:4], "--wait-timeout", "30ms"),
			code: 5, want: []string{"--cancel", "--status"}},
		{name: "never applied", args: status, code: 6, want: []string{"no apply of plan"}},
		{name: "not a plan ID", args: []string{"assignments", "apply", "web motd"}, code: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var submits atomic.Int32
			server := applyServer(t, tc.plan, tc.created, tc.runState, &submits, tc.reads...)
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", result.code, tc.code, all)
			}
			if submits.Load() != tc.submits {
				t.Errorf("submitted %d times, want %d", submits.Load(), tc.submits)
			}
			for _, want := range tc.want {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in:\n%s", want, all)
				}
			}
			for _, bad := range append(tc.absent, "\x1b[2J", "\u202e") {
				if strings.Contains(all, bad) {
					t.Errorf("unexpected %q in:\n%s", bad, all)
				}
			}
		})
	}
}
