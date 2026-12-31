package bootstrap

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// The environment check of every managed route (ADR-111, ADR-112). A route that
// changes something, or reads Hosts, runs or saved work, either has rows in
// the service matrix (internal/service/environment_roles_matrix_test.go), where
// four callers are tried on objects in staging, in production and in both, or a
// written reason why the environment does not matter. A reason is not taken on
// trust: the routes are called here, and a route a limited token can reach
// needs rows, and a change that needs the workspace role must refuse a member
// who is operator in one environment. A change with rows is also called, to see
// that such a member is not refused outright before the service is asked.

type environmentVerdict struct {
	rows string // names of rows in the service matrix, separated by spaces
	why  string // one of the reasons below
}

const (
	read      = "a read; the workspace role covers every environment for a member, and a token limited to environments is refused by the route allow-list"
	workspace = "a change that needs the workspace role; an environment role raises nothing here, so a member who is operator in one environment is refused"
	owner     = "an owner decision; no environment role and no token takes part"
)

var environmentVerdicts = map[string]environmentVerdict{
	"DELETE /api/v1/managed/access-profiles/{id}":                      {why: owner},
	"DELETE /api/v1/managed/config-assignments/{id}":                   {rows: "assignment.delete"},
	"DELETE /api/v1/managed/config-assignments/{id}/pauses/{pauseId}":  {rows: "pause.end"},
	"DELETE /api/v1/managed/config-policies/{id}":                      {why: owner},
	"DELETE /api/v1/managed/configurations/{id}":                       {why: workspace},
	"DELETE /api/v1/managed/groups/{id}":                               {why: workspace},
	"DELETE /api/v1/managed/host-relationships/{id}":                   {why: workspace},
	"DELETE /api/v1/managed/hosts/{id}":                                {rows: "host.delete"},
	"DELETE /api/v1/managed/run-templates/{id}":                        {why: workspace},
	"DELETE /api/v1/managed/schedules/{id}":                            {rows: "schedule.delete"},
	"GET /api/v1/managed/access-profiles":                              {why: read},
	"GET /api/v1/managed/access-profiles/{id}":                         {why: read},
	"GET /api/v1/managed/compliance-packs":                             {why: read},
	"GET /api/v1/managed/compliance-report":                            {why: read},
	"GET /api/v1/managed/config-assignments":                           {why: read},
	"GET /api/v1/managed/config-assignments/{id}":                      {why: read},
	"GET /api/v1/managed/config-assignments/{id}/allow-list":           {why: read},
	"GET /api/v1/managed/config-assignments/{id}/decisions":            {why: read},
	"GET /api/v1/managed/config-assignments/{id}/drift":                {why: read},
	"GET /api/v1/managed/config-assignments/{id}/items/{item}/explain": {why: read},
	"GET /api/v1/managed/config-assignments/{id}/pauses":               {why: read},
	"GET /api/v1/managed/config-plans":                                 {why: read},
	"GET /api/v1/managed/config-plans/{id}":                            {rows: "plan.read"},
	"GET /api/v1/managed/config-plans/{id}/apply":                      {rows: "apply.read"},
	"GET /api/v1/managed/config-plans/{id}/provenance":                 {why: read},
	"GET /api/v1/managed/config-policies":                              {why: read},
	"GET /api/v1/managed/config-policies/{id}":                         {why: read},
	"GET /api/v1/managed/config-policies/{id}/revisions":               {why: read},
	"GET /api/v1/managed/config-policies/{id}/revisions/{number}":      {why: read},
	"GET /api/v1/managed/config-rollouts":                              {why: read},
	"GET /api/v1/managed/config-rollouts/{id}":                         {why: read},
	"GET /api/v1/managed/configurations":                               {why: read},
	"GET /api/v1/managed/files":                                        {why: read},
	"GET /api/v1/managed/files/entry":                                  {why: read},
	"GET /api/v1/managed/configurations/{id}":                          {why: read},
	"GET /api/v1/managed/configurations/{id}/revisions":                {why: read},
	"GET /api/v1/managed/configurations/{id}/revisions/{number}":       {why: read},
	"GET /api/v1/managed/groups":                                       {why: read},
	"GET /api/v1/managed/groups/{id}":                                  {why: read},
	"GET /api/v1/managed/host-relationships":                           {why: read},
	"GET /api/v1/managed/hosts":                                        {rows: "host.list"},
	"GET /api/v1/managed/hosts/events":                                 {why: read},
	"GET /api/v1/managed/hosts/{id}":                                   {rows: "host.get"},
	"GET /api/v1/managed/hosts/{id}/drift":                             {why: read},
	"GET /api/v1/managed/hosts/{id}/explain":                           {why: read},
	"GET /api/v1/managed/hosts/{id}/facts/history":                     {why: read},
	"GET /api/v1/managed/hosts/{id}/packages":                          {why: read},
	"GET /api/v1/managed/operations":                                   {rows: "run.list run.titles"},
	"GET /api/v1/managed/operations/{id}":                              {rows: "run.get run.arguments"},
	"GET /api/v1/managed/operations/{id}/events":                       {rows: "run.follow"},
	"GET /api/v1/managed/operations/{id}/export":                       {rows: "run.export"},
	"GET /api/v1/managed/operations/{id}/provenance":                   {why: read},
	"GET /api/v1/managed/operations/{id}/targets/{hostId}/output":      {rows: "run.output"},
	"GET /api/v1/managed/export":                                       {why: read},
	"GET /api/v1/managed/imports":                                      {rows: "import.read"},
	"GET /api/v1/managed/imports/{id}":                                 {rows: "import.read"},
	"GET /api/v1/managed/imports/{id}/numbers":                         {rows: "import.read"},
	"GET /api/v1/managed/imports/{id}/numbers/{number}":                {rows: "import.file"},
	"GET /api/v1/managed/run-templates":                                {why: read},
	"GET /api/v1/managed/run-templates/{id}":                           {why: read},
	"GET /api/v1/managed/run-templates/{id}/revisions/{number}":        {rows: "template.read"},
	"GET /api/v1/managed/schedules":                                    {why: read},
	"GET /api/v1/managed/schedules/{id}":                               {why: read},
	"GET /api/v1/managed/workflow-runs/{id}":                           {why: read},
	"GET /api/v1/managed/workflows":                                    {why: read},
	"GET /api/v1/managed/workflows/{id}":                               {why: read},
	"GET /api/v1/managed/workflows/{id}/runs":                          {why: read},
	"GET /api/v1/managed/workflows/{id}/versions":                      {why: read},
	"GET /api/v1/managed/workflows/{id}/versions/{number}":             {rows: "workflow.read"},
	"PATCH /api/v1/managed/hosts/{id}/labels":                          {rows: "host.labels"},
	"POST /api/v1/managed/access-profiles":                             {why: owner},
	"POST /api/v1/managed/access-profiles/{id}/rotate-credential":      {why: owner},
	"POST /api/v1/managed/config-assignments":                          {rows: "assignment.create"},
	"POST /api/v1/managed/config-assignments/{id}/approval":            {why: owner},
	"POST /api/v1/managed/config-assignments/{id}/pauses":              {rows: "pause.create"},
	"POST /api/v1/managed/config-assignments/{id}/plans":               {rows: "plan.create"},
	"POST /api/v1/managed/config-assignments/{id}/promote":             {rows: "assignment.promote"},
	"POST /api/v1/managed/config-assignments/{id}/rollback":            {rows: "assignment.rollback"},
	"POST /api/v1/managed/config-plans/{id}/apply":                     {rows: "apply.start rollout.start"},
	"POST /api/v1/managed/config-policies":                             {why: owner},
	"POST /api/v1/managed/config-policies/{id}/revisions":              {why: owner},
	"POST /api/v1/managed/config-policy-tests":                         {why: read},
	"POST /api/v1/managed/config-rollouts/{id}/abort":                  {rows: "rollout.abort"},
	"POST /api/v1/managed/config-rollouts/{id}/approve":                {why: owner},
	"POST /api/v1/managed/config-rollouts/{id}/pause":                  {rows: "rollout.pause"},
	"POST /api/v1/managed/config-rollouts/{id}/reject":                 {why: owner},
	"POST /api/v1/managed/config-rollouts/{id}/resume":                 {rows: "rollout.resume"},
	"POST /api/v1/managed/configurations":                              {rows: "configuration.create"},
	"POST /api/v1/managed/configurations/validate":                     {rows: "configuration.validate"},
	"POST /api/v1/managed/imports/{id}/rollback":                       {rows: "import.rollback"},
	"POST /api/v1/managed/imports/{id}/remove":                         {rows: "import.remove"},
	"POST /api/v1/managed/imports":                                     {rows: "import.list"},
	"POST /api/v1/managed/configurations/{id}/revisions":               {rows: "configuration.publish"},
	"POST /api/v1/managed/groups":                                      {why: workspace},
	"POST /api/v1/managed/host-relationships":                          {why: workspace},
	"POST /api/v1/managed/host-preparations":                           {why: owner},
	"POST /api/v1/managed/host-permissions":                            {why: owner},
	"POST /api/v1/managed/hosts":                                       {rows: "host.create"},
	"POST /api/v1/managed/hosts/batch":                                 {rows: "host.batch"},
	"POST /api/v1/managed/hosts/{id}/check":                            {rows: "host.check"},
	"POST /api/v1/managed/hosts/{id}/trust":                            {why: owner},
	"POST /api/v1/managed/hosts/{id}/trust-agent":                      {why: owner},
	"POST /api/v1/managed/operations":                                  {rows: "run.submit run.rule run.replay"},
	"POST /api/v1/managed/operations/preview":                          {rows: "run.preview"},
	"POST /api/v1/managed/operations/{id}/approve":                     {why: owner},
	"POST /api/v1/managed/operations/{id}/cancel":                      {rows: "run.cancel"},
	"POST /api/v1/managed/operations/{id}/reject":                      {why: owner},
	"POST /api/v1/managed/run-templates":                               {why: workspace},
	"POST /api/v1/managed/run-templates/validate":                      {why: workspace},
	"POST /api/v1/managed/run-templates/{id}/revisions":                {why: workspace},
	"POST /api/v1/managed/schedules":                                   {rows: "schedule.create"},
	"POST /api/v1/managed/schedules/{id}/disable":                      {rows: "schedule.disable"},
	"POST /api/v1/managed/schedules/{id}/enable":                       {rows: "schedule.enable"},
	"POST /api/v1/managed/workflow-runs/{id}/abort":                    {rows: "workflow.abort"},
	"POST /api/v1/managed/workflow-runs/{id}/approve":                  {why: owner},
	"POST /api/v1/managed/workflow-runs/{id}/pause":                    {rows: "workflow.pause"},
	"POST /api/v1/managed/workflow-runs/{id}/reject":                   {why: owner},
	"POST /api/v1/managed/workflow-runs/{id}/resume":                   {rows: "workflow.resume"},
	"POST /api/v1/managed/workflows":                                   {why: workspace},
	"POST /api/v1/managed/workflows/{id}/runs":                         {rows: "workflow.start"},
	"POST /api/v1/managed/workflows/{id}/versions":                     {why: workspace},
	"PUT /api/v1/managed/access-profiles/{id}":                         {why: owner},
	"PUT /api/v1/managed/config-assignments/{id}":                      {rows: "assignment.update"},
	"PUT /api/v1/managed/groups/{id}":                                  {why: workspace},
	"PUT /api/v1/managed/hosts/{id}":                                   {rows: "host.update host.move"},
	"PUT /api/v1/managed/schedules/{id}":                               {rows: "schedule.update"},
}

var serviceMatrixRow = regexp.MustCompile(`name:\s+"([a-z]+\.[a-z]+)"`)

func TestEveryManagedRouteHasAnEnvironmentVerdict(t *testing.T) {
	source, err := os.ReadFile("../service/environment_roles_matrix_test.go")
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, found := range serviceMatrixRow.FindAllStringSubmatch(string(source), -1) {
		known[found[1]] = true
	}
	if len(known) == 0 {
		t.Fatal("no rows found in the service matrix")
	}
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "envmatrix", "envmatrix-owner-secret-phrase")
		runEnvironmentVerdicts(t, c, known)
	})
}

func runEnvironmentVerdicts(t *testing.T, c apiClient, known map[string]bool) {
	var session struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "envmatrix-owner-secret-phrase"}, http.StatusOK, &session)
	owner := session.Token
	var staging struct {
		ID int `json:"id"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/environments", owner, map[string]string{"name": "staging"}, http.StatusCreated, &staging)
	var created struct {
		User struct {
			ID int `json:"id"`
		} `json:"user"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "stagingop", "email": "stagingop@example.test",
		"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &created)
	c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/environments/%d/role", created.User.ID, staging.ID), owner,
		map[string]string{"role": "operator"}, http.StatusOK, nil)
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "stagingop", "password": "quiet-orchard-lantern-47"}, http.StatusOK, &session)
	member := session.Token
	var issued struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]any{"name": "ci-staging", "role": "operator",
		"environments": []map[string]string{{"environment": "staging"}}}, http.StatusCreated, &issued)
	token := issued.Token

	// A well-formed ID of nothing: a refusal must come before the lookup.
	wellFormed, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	var managed []string
	for route := range matrix {
		if strings.Contains(route, " /api/v1/managed/") {
			managed = append(managed, route)
		}
	}
	sort.Strings(managed)
	for _, route := range managed {
		verdict, ok := environmentVerdicts[route]
		switch {
		case !ok:
			t.Errorf("route %s has no environment verdict: add rows to the service matrix, or a written reason", route)
			continue
		case (verdict.rows == "") == (verdict.why == ""):
			t.Errorf("route %s needs rows or a reason, not both and not neither", route)
			continue
		}
		for _, row := range strings.Fields(verdict.rows) {
			if !known[row] {
				t.Errorf("route %s names row %s, which the service matrix does not have", route, row)
			}
		}
		method, path := strings.Fields(route)[0], strings.Fields(route)[1]
		target := strings.NewReplacer("{number}", "1", "{version}", "1", "{revision}", "1").Replace(path)
		target = regexp.MustCompile(`\{[A-Za-z]+\}`).ReplaceAllString(target, string(wellFormed))
		if method == http.MethodDelete {
			target += "?revision=1&resourceVersion=1" // the handler checks them before it asks for the right
		}
		status, body := c.call(method, target, token, nil)
		closed := status == http.StatusForbidden && strings.Contains(string(body), "limited to some environments")
		switch {
		case verdict.why != "" && !closed:
			t.Errorf("%s is open to a token limited to environments (%d %s) but has only a reason: it needs rows", route, status, body)
		case verdict.why != "" && method != http.MethodGet && verdict.why != read:
			if status, body := c.call(method, target, member, nil); status != http.StatusForbidden {
				t.Errorf("%s: a member who is operator in staging got %d %s, want 403 (%s)", route, status, body, verdict.why)
			}
		case verdict.rows != "" && method != http.MethodGet:
			// The rows try the service. The handler in front of it must not ask
			// for more: a member who is operator in staging gets past it. An
			// empty body then fails for what it lacks, not for who asks.
			if status, body := c.call(method, target, member, map[string]any{}); status == http.StatusForbidden && strings.Contains(string(body), `"permission denied"`) {
				t.Errorf("%s: a member who is operator in staging is refused as a reader, before anything is read: %s", route, body)
			}
		}
	}
	for route := range environmentVerdicts {
		if _, ok := matrix[route]; !ok {
			t.Errorf("environment verdict %s is not a route in the authorization matrix", route)
		}
	}
}
