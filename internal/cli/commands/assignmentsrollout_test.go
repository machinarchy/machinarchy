package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

const rolloutID = "9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10"

func rolloutJSON(state string) string {
	gate := ""
	if state == "gate" {
		gate = `,"gate":{"state":"failed","failedHosts":[{"hostId":"h-web-01","errorClass":"not_compliant"}]}`
	}
	stages := ""
	if state == "second" {
		state = "pending_approval"
		stages = `"twoStages":true,"approval":{"decision":"approved","decidedByUserId":8},"secondApproval":{"expiresAt":"2026-12-02T11:00:00Z"},`
	}
	return `{"id":"` + rolloutID + `","assignmentId":"a1","planId":"` + applyPlanID + `","state":"` + state + `","reason":"too many` + hostile + `",` +
		stages + `"batchSize":1,"failureThreshold":1,"releasedBatch":1,"failures":1,"totalFailures":1,"actor":{"userId":7},` +
		`"createdAt":"2026-12-02T10:00:00Z","updatedAt":"2026-12-02T10:00:00Z","expiresAt":"2026-12-03T10:00:00Z",` +
		`"batches":[{"number":1,"state":"finished","hosts":1,"succeeded":0,"failed":1` + gate + `},{"number":2,"state":"pending","hosts":1}],` +
		`"hosts":[{"hostId":"h-web-01","name":"web-01","batch":1,"state":"failed","errorClass":"timeout"},` +
		`{"hostId":"h-web-02","name":"web-02","batch":2,"state":"pending"}]}`
}

func TestAssignmentsRollout(t *testing.T) {
	drifted := strings.Replace(observedPlan, `"id":"p1"`, `"id":"`+applyPlanID+`"`, 1)
	started := strings.Replace(applyJSON("pending"), `"state"`, `"rolloutId":"`+rolloutID+`","state"`, 1)
	route := "/api/v1/managed/config-rollouts/" + rolloutID
	cases := []struct {
		name  string
		state string
		args  []string
		code  int
		posts []string
		want  []string
	}{
		{name: "starts in batches", state: "running", args: []string{"assignments", "apply", applyPlanID, "--yes", "--batch-size", "1"},
			posts: []string{applyRoute + ` "rollout":{"batchSize":1}`}, want: []string{"Rollout " + rolloutID + " requested", "rollout show"}},
		{name: "starts with a canary", state: "running",
			args:  []string{"assignments", "apply", applyPlanID, "--yes", "--batch-size", "1", "--canary-size", "1"},
			posts: []string{applyRoute + ` "rollout":{"batchSize":1,"canarySize":1}`}},
		{name: "canary without batches", args: []string{"assignments", "apply", applyPlanID, "--canary-size", "1"}, code: 2},
		{name: "empty canary", args: []string{"assignments", "apply", applyPlanID, "--batch-size", "1", "--canary-size", "0"}, code: 2},
		{name: "starts with a health gate", state: "running",
			args:  []string{"assignments", "apply", applyPlanID, "--yes", "--batch-size", "1", "--health-gate", "--health-gate-delay", "0s"},
			posts: []string{applyRoute + ` "rollout":{"batchSize":1,"healthGate":{"delaySeconds":0}}`}},
		{name: "health gate with the default delay", state: "running",
			args:  []string{"assignments", "apply", applyPlanID, "--yes", "--batch-size", "1", "--health-gate"},
			posts: []string{applyRoute + ` "rollout":{"batchSize":1,"healthGate":{}}`}},
		{name: "health gate without batches", args: []string{"assignments", "apply", applyPlanID, "--health-gate"}, code: 2},
		{name: "delay without a health gate", args: []string{"assignments", "apply", applyPlanID, "--batch-size", "1", "--health-gate-delay", "5s"}, code: 2},
		{name: "shows a failed gate", state: "gate", args: []string{"assignments", "rollout", "show", rolloutID},
			want: []string{"health gate: failed", "gate failed on: web-01 (not_compliant)"}},
		{name: "held for approval", state: "pending_approval", args: []string{"assignments", "apply", applyPlanID, "--yes", "--batch-size", "1"},
			code: 10, posts: []string{applyRoute}, want: []string{"rollout approve " + rolloutID}},
		{name: "threshold without batches", args: []string{"assignments", "apply", applyPlanID, "--failure-threshold", "2"}, code: 2},
		{name: "no hosts a batch", args: []string{"assignments", "apply", applyPlanID, "--batch-size", "0"}, code: 2},
		{name: "shows batches and failures", state: "paused", args: []string{"assignments", "rollout", "show", rolloutID},
			want: []string{"paused", "Reason: too many", "Batches released: 1 of 2", "Batch 2  pending", "failed: web-01 (timeout)"}},
		{name: "resume asks first", state: "paused", args: []string{"assignments", "rollout", "resume", rolloutID}, code: 2,
			want: []string{"--yes"}},
		{name: "resume", state: "paused", args: []string{"assignments", "rollout", "resume", rolloutID, "--yes"},
			posts: []string{route + "/resume"}},
		{name: "abort", state: "running", args: []string{"assignments", "rollout", "abort", rolloutID},
			posts: []string{route + "/abort"}},
		{name: "approve names the first stage", state: "running", args: []string{"assignments", "rollout", "approve", rolloutID},
			posts: []string{route + `/approve {"stage":1}`}},
		{name: "approve the second stage", state: "running", args: []string{"assignments", "rollout", "approve", rolloutID, "--stage", "2"},
			posts: []string{route + `/approve {"stage":2}`}},
		{name: "reject the second stage", state: "running", args: []string{"assignments", "rollout", "reject", rolloutID, "--stage", "2"},
			posts: []string{route + `/reject {"stage":2}`}},
		{name: "shows the stage that waits", state: "second", args: []string{"assignments", "rollout", "show", rolloutID},
			want: []string{"Approval stage 1 (canary): approved by user 8", "Approval stage 2 (other hosts): waiting until", "--stage 2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := configsServer(t)
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/managed/operations/preview":
					jsonReply(http.StatusOK, `{"hosts":[{"metadata":{"id":"h-web-01","name":"web-01"}}],"targetsHash":"x"}`)(w, r)
				case r.Method == http.MethodPost && (r.URL.Path == applyRoute || strings.HasPrefix(r.URL.Path, route+"/")):
					if r.URL.Path == applyRoute {
						jsonReply(http.StatusCreated, started)(w, r)
					} else {
						jsonReply(http.StatusOK, rolloutJSON(tc.state))(w, r)
					}
				case r.URL.Path == route:
					jsonReply(http.StatusOK, rolloutJSON(tc.state))(w, r)
				case r.URL.Path == "/api/v1/managed/config-plans/"+applyPlanID:
					jsonReply(http.StatusOK, drifted)(w, r)
				default:
					base.Config.Handler.ServeHTTP(w, r)
				}
			})
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", result.code, tc.code, all)
			}
			var posts []string
			server.mu.Lock()
			defer server.mu.Unlock()
			for _, request := range server.requests {
				if request.Method == http.MethodPost && (request.Path == applyRoute || strings.HasPrefix(request.Path, route+"/")) {
					posts = append(posts, request.Path+" "+string(request.Body))
				}
			}
			if len(posts) != len(tc.posts) {
				t.Fatalf("posts = %q, want %q", posts, tc.posts)
			}
			for i, want := range tc.posts {
				path, part, _ := strings.Cut(want, " ")
				if !strings.HasPrefix(posts[i], path+" ") || !strings.Contains(posts[i], part) {
					t.Errorf("post = %q, want %q", posts[i], want)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in:\n%s", want, all)
				}
			}
			if strings.Contains(all, "\x1b[2J") || strings.Contains(all, "\u202e") {
				t.Errorf("unsanitized output:\n%s", all)
			}
		})
	}
}

func TestAssignmentsRolloutList(t *testing.T) {
	summary := `{"id":"` + rolloutID + `","assignmentId":"a1` + hostile + `","planId":"p1","state":"pending_approval","hosts":3,` +
		`"releasedBatch":0,"totalFailures":0,"actor":{"userId":7},"createdAt":"2026-12-02T10:00:00Z",` +
		`"updatedAt":"2026-12-02T10:00:00Z","expiresAt":"2026-12-03T10:00:00Z"}`
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api/v1/managed/config-rollouts" || r.URL.Query().Get("state") != "pending_approval":
			jsonReply(http.StatusNotFound, `{"error":{"code":"not_found"}}`)(w, r)
		case r.URL.Query().Get("cursor") == "":
			jsonReply(http.StatusOK, `{"items":[`+summary+`],"nextCursor":"more"}`)(w, r)
		default:
			jsonReply(http.StatusOK, `{"items":[`+strings.Replace(summary, rolloutID, "second-page", 1)+`]}`)(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")

	result := execute(t, nil, "", "--config", config, "assignments", "rollout", "list", "--state", "pending_approval")
	if result.code != 0 || !strings.Contains(result.stdout, rolloutID) || !strings.Contains(result.stdout, "second-page") ||
		!strings.Contains(result.stdout, "pending_approval") || strings.Contains(result.stdout, hostile) {
		t.Fatalf("exit %d:\n%s%s", result.code, result.stdout, result.stderr)
	}
	// Without the route, as on an older server.
	result = execute(t, nil, "", "--config", config, "assignments", "rollout", "list")
	if result.code == 0 || !strings.Contains(result.stderr, "cannot list rollouts") {
		t.Fatalf("exit %d:\n%s%s", result.code, result.stdout, result.stderr)
	}
}
