package bootstrap

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// access is who may call a route. Everyone outside it must get 401 (no
// credential) or 403.
type access int

const (
	public        access = iota // no credential needed
	authenticated               // any valid credential
	readers                     // inventory:read / operations:read: every role and every API token
	writers                     // inventory:write or runs:execute: operators and owners, operator tokens
	ownerOnly                   // the workspace owner; API tokens can never be owners
	ownerHuman                  // owner session only (RequireOwner + RequireHuman, or the owner-only services)
	humans                      // any login session, never an API token (self-service: own sessions and password)
)

// matrix is the intended authorization of every documented route. A new
// route without an entry here fails the test.
var matrix = map[string]access{
	// Join tokens decide where a credential is used (ADR-129).
	"POST /api/v1/join":               public, // the token in the body is the permission
	"POST /api/v1/agents/join-tokens": ownerHuman, "GET /api/v1/agents/join-tokens": ownerHuman,
	"DELETE /api/v1/agents/join-tokens/{id}": ownerHuman,
	"GET /healthz":                           public,
	"GET /healthz/live":                      public,
	"GET /api/v1/version":                    public,
	"GET /healthz/ready":                     public,
	"GET /metrics":                           public,
	// A machine that joins has no credential yet; the files hold no secret (ADR-135 §3).
	"GET /install/agent.sh": public, "GET /install/{file}": public,
	"POST /api/auth/login": public, "POST /api/auth/logout": public, "POST /api/auth/signup": public,
	"POST /api/auth/invitations/accept": public,

	"GET /api/v1/me": authenticated,

	// S-08: a user manages their own sessions and password; API tokens cannot.
	"GET /api/v1/sessions": humans, "DELETE /api/v1/sessions": humans, "DELETE /api/v1/sessions/{id}": humans,
	"POST /api/v1/me/password":     humans,
	"GET /api/v1/me/second-factor": humans, "POST /api/v1/me/second-factor": humans,
	"POST /api/v1/me/second-factor/confirm": humans, "POST /api/v1/me/second-factor/remove": humans,

	"GET /api/v1/environments": readers, "POST /api/v1/environments": writers,
	"PUT /api/v1/environments/{id}": writers, "DELETE /api/v1/environments/{id}": writers,

	"GET /api/v1/tokens": ownerHuman, "POST /api/v1/tokens": ownerHuman, "DELETE /api/v1/tokens/{id}": ownerHuman,
	"GET /api/v1/rights":  readers,
	"GET /api/v1/members": ownerHuman, "PUT /api/v1/members/{id}/role": ownerHuman, "DELETE /api/v1/members/{id}": ownerHuman,
	"DELETE /api/v1/members/{id}/second-factor":                  ownerHuman,
	"PUT /api/v1/members/{id}/environments/{environmentId}/role": ownerHuman, "DELETE /api/v1/members/{id}/environments/{environmentId}/role": ownerHuman,
	"GET /api/v1/members/invitations": ownerHuman, "POST /api/v1/members/invitations": ownerHuman,
	"DELETE /api/v1/members/invitations/{id}": ownerHuman,
	"POST /api/v1/members":                    ownerHuman, "POST /api/v1/members/{id}/link": ownerHuman,
	"GET /api/v1/audit/events": ownerHuman, "GET /api/v1/audit/verify": ownerHuman,
	"POST /api/v1/audit/prune": ownerHuman,

	"GET /api/v1/runtime-config": ownerHuman, "PUT /api/v1/runtime-config": ownerHuman,
	"GET /api/v1/runtime-config/revisions": ownerHuman, "GET /api/v1/runtime-config/revisions/{revision}": ownerHuman,
	"GET /api/v1/runtime-config/status": ownerHuman, "POST /api/v1/runtime-config/rollback": ownerHuman,
	"POST /api/v1/runtime-config/validate": ownerHuman,

	"GET /api/v1/secrets": ownerHuman, "POST /api/v1/secrets": ownerHuman, "GET /api/v1/secrets/{id}": ownerHuman,
	"DELETE /api/v1/secrets/{id}": ownerHuman, "GET /api/v1/secrets/{id}/versions": ownerHuman,
	"POST /api/v1/secrets/{id}/rotate": ownerHuman, "DELETE /api/v1/secrets/{id}/versions/{version}": ownerHuman, "POST /api/v1/secrets/rewrap": ownerHuman,

	"GET /api/v1/agents": readers, "GET /api/v1/agents/controller-key": readers,
	"POST /api/v1/agents/{id}/revoke":      ownerHuman,
	"GET /api/v1/agents/enrollment-tokens": ownerHuman, "POST /api/v1/agents/enrollment-tokens": ownerHuman,
	"DELETE /api/v1/agents/enrollment-tokens/{id}": ownerHuman,
	"GET /api/v1/agents/signing-keys":              ownerHuman, "POST /api/v1/agents/signing-keys/next": ownerHuman,
	"POST /api/v1/agents/signing-keys/next/activate": ownerHuman, "DELETE /api/v1/agents/signing-keys/next": ownerHuman,

	"GET /api/v1/managed/hosts": readers, "GET /api/v1/managed/hosts/{id}": readers,
	"GET /api/v1/managed/hosts/events": readers, "GET /api/v1/managed/operations/{id}/events": readers,
	"GET /api/v1/managed/hosts/{id}/facts/history": readers,
	"GET /api/v1/managed/hosts/{id}/packages":      readers,
	"GET /api/v1/managed/hosts/{id}/drift":         readers, "GET /api/v1/managed/config-assignments/{id}/drift": readers,
	"GET /api/v1/managed/hosts/{id}/explain": readers, "GET /api/v1/managed/config-assignments/{id}/items/{item}/explain": readers,
	"POST /api/v1/managed/hosts": writers, "POST /api/v1/managed/hosts/batch": writers, "PUT /api/v1/managed/hosts/{id}": writers,
	"PATCH /api/v1/managed/hosts/{id}/labels": writers, "DELETE /api/v1/managed/hosts/{id}": writers,
	"POST /api/v1/managed/hosts/{id}/check":  writers,    // opens an outbound SSH connection
	"POST /api/v1/managed/host-preparations": ownerHuman, // prepares a change made with sudo (ADR-133)
	"POST /api/v1/managed/host-permissions":  ownerHuman, // hands out lines that root pastes (ADR-135 §5)
	"POST /api/v1/managed/hosts/{id}/trust":  ownerOnly,  // trusting keys decides where credentials go (S-02)
	// decides which machine is the host (ADR-134 §3)
	"POST /api/v1/managed/hosts/{id}/trust-agent": ownerHuman,
	"GET /api/v1/managed/access-profiles":         readers, "GET /api/v1/managed/access-profiles/{id}": readers,
	"POST /api/v1/managed/access-profiles": ownerOnly, "PUT /api/v1/managed/access-profiles/{id}": ownerOnly,
	"DELETE /api/v1/managed/access-profiles/{id}": ownerOnly, "POST /api/v1/managed/access-profiles/{id}/rotate-credential": ownerOnly,
	"GET /api/v1/managed/host-relationships": readers, "POST /api/v1/managed/host-relationships": writers,
	"DELETE /api/v1/managed/host-relationships/{id}": writers,
	"GET /api/v1/managed/schedules":                  readers,
	"GET /api/v1/managed/schedules/{id}":             readers,
	"POST /api/v1/managed/schedules":                 writers,
	"PUT /api/v1/managed/schedules/{id}":             writers,
	"DELETE /api/v1/managed/schedules/{id}":          writers,
	"POST /api/v1/managed/schedules/{id}/enable":     writers,
	"POST /api/v1/managed/schedules/{id}/disable":    writers,
	"GET /api/v1/managed/files":                      readers, "GET /api/v1/managed/files/entry": readers,
	"GET /api/v1/managed/configurations": readers, "GET /api/v1/managed/configurations/{id}": readers,
	"GET /api/v1/managed/configurations/{id}/revisions": readers, "GET /api/v1/managed/configurations/{id}/revisions/{number}": readers,
	"POST /api/v1/managed/configurations": writers, "POST /api/v1/managed/configurations/{id}/revisions": writers,
	"POST /api/v1/managed/configurations/validate": writers, // as create
	"GET /api/v1/managed/export":                   writers, // the file holds programs and texts
	"GET /api/v1/managed/imports":                  readers, "GET /api/v1/managed/imports/{id}": readers,
	"GET /api/v1/managed/imports/{id}/numbers": readers, "GET /api/v1/managed/imports/{id}/numbers/{number}": readers, // the file needs runs:execute
	"POST /api/v1/managed/imports/{id}/rollback": writers,
	"POST /api/v1/managed/imports/{id}/remove":   writers,
	"POST /api/v1/managed/imports":               writers, // each line is checked again as its own command
	"DELETE /api/v1/managed/configurations/{id}": writers,
	"GET /api/v1/managed/compliance-packs":       readers,
	"GET /api/v1/managed/compliance-report":      readers,
	"GET /api/v1/managed/config-policies":        readers, "GET /api/v1/managed/config-policies/{id}": readers,
	"GET /api/v1/managed/config-policies/{id}/revisions": readers, "GET /api/v1/managed/config-policies/{id}/revisions/{number}": readers,
	"POST /api/v1/managed/config-policies": ownerHuman, "POST /api/v1/managed/config-policies/{id}/revisions": ownerHuman,
	"DELETE /api/v1/managed/config-policies/{id}":           ownerHuman,
	"POST /api/v1/managed/config-policy-tests":              readers, // costly, so few run at once instead (ADR-092 §6)
	"GET /api/v1/managed/config-assignments/{id}/decisions": readers, "GET /api/v1/managed/config-assignments/{id}/allow-list": readers,
	"GET /api/v1/managed/config-assignments": readers, "GET /api/v1/managed/config-assignments/{id}": readers,
	"POST /api/v1/managed/config-assignments": writers, "PUT /api/v1/managed/config-assignments/{id}": writers,
	"DELETE /api/v1/managed/config-assignments/{id}":       writers,
	"POST /api/v1/managed/config-assignments/{id}/promote": writers, "POST /api/v1/managed/config-assignments/{id}/rollback": writers,
	// A plan observes hosts as root, so it also needs runs:execute.
	// Standing approval of enforcement is an owner decision (runs:approve), like a run's approval (ADR-078 §3).
	"POST /api/v1/managed/config-assignments/{id}/approval": ownerOnly,
	// Pausing enforcement only lowers what the controller does, so it needs what editing an assignment needs.
	"GET /api/v1/managed/config-assignments/{id}/pauses": readers, "POST /api/v1/managed/config-assignments/{id}/pauses": writers,
	"DELETE /api/v1/managed/config-assignments/{id}/pauses/{pauseId}": writers,
	"POST /api/v1/managed/config-assignments/{id}/plans":              writers, "GET /api/v1/managed/config-plans/{id}": readers, "GET /api/v1/managed/config-plans": readers,
	"POST /api/v1/managed/config-plans/{id}/apply": writers, "GET /api/v1/managed/config-plans/{id}/apply": readers,
	"GET /api/v1/managed/config-plans/{id}/provenance": readers, "GET /api/v1/managed/operations/{id}/provenance": readers,
	"GET /api/v1/managed/config-rollouts":               readers,
	"GET /api/v1/managed/config-rollouts/{id}":          readers,
	"POST /api/v1/managed/config-rollouts/{id}/pause":   writers,
	"POST /api/v1/managed/config-rollouts/{id}/resume":  writers,
	"POST /api/v1/managed/config-rollouts/{id}/abort":   writers,
	"POST /api/v1/managed/config-rollouts/{id}/approve": ownerOnly,
	"POST /api/v1/managed/config-rollouts/{id}/reject":  ownerOnly,
	"GET /api/v1/managed/run-templates":                 readers, "GET /api/v1/managed/run-templates/{id}": readers,
	"GET /api/v1/managed/run-templates/{id}/revisions/{number}": writers,
	"POST /api/v1/managed/run-templates":                        writers, "POST /api/v1/managed/run-templates/{id}/revisions": writers,
	"POST /api/v1/managed/run-templates/validate": writers, // as create
	"DELETE /api/v1/managed/run-templates/{id}":   writers,
	"GET /api/v1/managed/workflows":               readers, "GET /api/v1/managed/workflows/{id}": readers,
	"GET /api/v1/managed/workflows/{id}/versions": readers, "GET /api/v1/managed/workflows/{id}/versions/{number}": readers,
	"GET /api/v1/managed/workflows/{id}/runs": readers, "GET /api/v1/managed/workflow-runs/{id}": readers,
	"POST /api/v1/managed/workflows": writers, "POST /api/v1/managed/workflows/{id}/versions": writers,
	"POST /api/v1/managed/workflows/{id}/runs":        writers,
	"POST /api/v1/managed/workflow-runs/{id}/pause":   writers,
	"POST /api/v1/managed/workflow-runs/{id}/resume":  writers,
	"POST /api/v1/managed/workflow-runs/{id}/abort":   writers,
	"POST /api/v1/managed/workflow-runs/{id}/approve": ownerOnly,
	"POST /api/v1/managed/workflow-runs/{id}/reject":  ownerOnly,
	"GET /api/v1/managed/groups":                      readers, "GET /api/v1/managed/groups/{id}": readers,
	"POST /api/v1/managed/groups": writers, "PUT /api/v1/managed/groups/{id}": writers,
	"DELETE /api/v1/managed/groups/{id}": writers,
	"GET /api/v1/managed/operations":     readers, "GET /api/v1/managed/operations/{id}": readers,
	// Output can carry secrets: only callers allowed to execute runs (AUDIT S-04).
	"GET /api/v1/managed/operations/{id}/targets/{hostId}/output": writers,
	"POST /api/v1/managed/operations":                             writers, "POST /api/v1/managed/operations/preview": readers,
	"POST /api/v1/managed/operations/{id}/cancel": writers,
	// An export carries the stored output, so it needs the execute permission, like the output endpoint.
	"GET /api/v1/managed/operations/{id}/export": writers,
	// Approval is an owner decision (runs:approve); the service also refuses the run's initiator (ADR-066).
	"POST /api/v1/managed/operations/{id}/approve": ownerOnly, "POST /api/v1/managed/operations/{id}/reject": ownerOnly,
}

type principal struct {
	name  string
	token string
	role  domain.Role
	api   bool // an API token rather than a session
	// only are the routes that a limited token may call; nil for one that is not
	// limited. Every other route, a new one too, must refuse it.
	only map[string]bool
}

var (
	importRoutes = map[string]bool{"POST /api/v1/managed/imports": true, "GET /api/v1/managed/imports": true, "GET /api/v1/managed/imports/{id}": true,
		"GET /api/v1/managed/imports/{id}/numbers": true, "GET /api/v1/managed/imports/{id}/numbers/{number}": true}
	environmentRoutes = map[string]bool{"GET /api/v1/me": true, "GET /api/v1/environments": true, "GET /api/v1/managed/hosts": true, "GET /api/v1/managed/hosts/{id}": true,
		"POST /api/v1/managed/operations": true, "POST /api/v1/managed/operations/preview": true, "GET /api/v1/managed/operations": true,
		"GET /api/v1/managed/operations/{id}": true, "GET /api/v1/managed/operations/{id}/targets/{hostId}/output": true,
		"POST /api/v1/managed/imports": true, "GET /api/v1/managed/imports": true, "GET /api/v1/managed/imports/{id}": true,
		"GET /api/v1/managed/imports/{id}/numbers": true, "GET /api/v1/managed/imports/{id}/numbers/{number}": true}
)

func (p principal) allowedOn(route string, a access) bool {
	return p.allowed(a) && (p.only == nil || a == public || p.only[route])
}

func (p principal) allowed(a access) bool {
	switch a {
	case public:
		return true
	case authenticated, readers:
		return p.token != ""
	case writers:
		return p.role == domain.RoleOperator || p.role == domain.RoleOwner
	case ownerOnly:
		return p.role == domain.RoleOwner
	case ownerHuman:
		return p.role == domain.RoleOwner && !p.api
	case humans:
		return p.token != "" && !p.api
	}
	return false
}

type apiClient struct {
	t       *testing.T
	handler http.Handler
	calls   *int
}

func (c apiClient) call(method, path, token string, body any) (int, []byte) {
	c.t.Helper()
	return c.callWithCode(method, path, token, "", body)
}

// callWithCode is call with a fresh code of the authenticator app.
func (c apiClient) callWithCode(method, path, token, code string, body any) (int, []byte) {
	c.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	// An event stream stays open; its status is all this test reads, so give
	// it a deadline it ends ahead of.
	if strings.HasSuffix(path, "/events") && method == http.MethodGet {
		ctx, cancel := context.WithTimeout(request.Context(), 1200*time.Millisecond)
		defer cancel()
		request = request.WithContext(ctx)
	}
	// A distinct client address per call keeps the per-IP rate limiter out
	// of an authorization test.
	*c.calls++
	request.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:40000", *c.calls>>16&255, *c.calls>>8&255, *c.calls&255)
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if code != "" {
		request.Header.Set("Machinarchy-Code", code)
	}
	recorder := httptest.NewRecorder()
	c.handler.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.Bytes()
}

func (c apiClient) mustJSON(method, path, token string, body any, want int, out any) {
	c.t.Helper()
	status, data := c.call(method, path, token, body)
	if status != want {
		c.t.Fatalf("%s %s = %d %s, want %d", method, path, status, data, want)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// TestRouteAuthorizationMatrix drives the fully wired API server (real
// stores, services, JWT and role middleware) on every available engine and
// checks every documented route against every kind of principal.
func TestRouteAuthorizationMatrix(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		c := newEngineServer(t, engine, "matrix", "matrix-owner-secret-phrase")
		runRouteAuthorizationMatrix(t, c)
	})
}

func runRouteAuthorizationMatrix(t *testing.T, c apiClient) {
	var session struct {
		Token string `json:"token"`
		User  struct {
			ID int `json:"id"`
		} `json:"user"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "matrix-owner-secret-phrase"}, http.StatusOK, &session)
	owner := principal{name: "owner", token: session.Token, role: domain.RoleOwner}
	signup := func(name string) (string, int) {
		var created struct {
			Token string `json:"token"`
			User  struct {
				ID int `json:"id"`
			} `json:"user"`
		}
		c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": name, "email": name + "@example.test",
			"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &created)
		return created.Token, created.User.ID
	}
	readerToken, _ := signup("matrixreader")
	_, operatorID := signup("matrixoperator")
	// A throwaway member for the owner's DELETE /members/{id}, so the matrix
	// keeps its operator for the routes that run after it.
	_, removableID := signup("matrixremovable")
	c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/role", operatorID), owner.token, map[string]string{"role": "operator"}, http.StatusOK, nil)
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "matrixoperator", "password": "quiet-orchard-lantern-47"}, http.StatusOK, &session)
	operator := principal{name: "operator", token: session.Token, role: domain.RoleOperator}
	reader := principal{name: "reader", token: readerToken, role: domain.RoleReader}
	createToken := func(name string, request map[string]any) string {
		var created struct {
			Token string `json:"token"`
		}
		request["name"] = "matrix-" + name
		c.mustJSON(http.MethodPost, "/api/v1/tokens", owner.token, request, http.StatusCreated, &created)
		return created.Token
	}
	apiToken := func(role string) string { return createToken(role, map[string]any{"role": role}) }
	inDefault := []map[string]string{{"environment": "default"}}
	principals := []principal{
		{name: "anonymous"},
		{name: "reader token", token: apiToken("reader"), role: domain.RoleReader, api: true},
		reader,
		{name: "token that can only import", token: createToken("import", map[string]any{"role": "operator", "only": "import"}), role: domain.RoleOperator, api: true, only: importRoutes},
		{name: "token that can only import in one environment", token: createToken("import-env", map[string]any{"role": "operator", "only": "import", "environments": inDefault}),
			role: domain.RoleOperator, api: true, only: importRoutes},
		{name: "operator token of one environment", token: createToken("env", map[string]any{"role": "operator", "environments": inDefault}), role: domain.RoleOperator, api: true, only: environmentRoutes},
		{name: "operator token", token: apiToken("operator"), role: domain.RoleOperator, api: true},
		operator,
		owner, // last, so destructive owner calls cannot hide another principal's result
	}

	// Real resources, so path IDs exist and denials are not masked by 404s.
	var env struct {
		ID int `json:"id"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/environments", owner.token, map[string]string{"name": "matrix"}, http.StatusCreated, &env)
	var secret struct {
		ID      string `json:"id"`
		Version uint64 `json:"version"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/secrets", owner.token, map[string]string{"name": "matrix-key", "purpose": "ssh-credential",
		"value": matrixKey(c.t)}, http.StatusCreated, &secret)
	if secret.Version == 0 {
		secret.Version = 1
	}
	profileSpec := map[string]any{"connectorKind": "ssh", "authenticationMethod": "private-key", "username": "deploy", "enabled": true,
		"credential": map[string]any{"id": secret.ID, "version": secret.Version}}
	var profile struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
		ID string `json:"id"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", owner.token, map[string]any{"name": "matrix-profile", "spec": profileSpec}, http.StatusCreated, &profile)
	profileID := profile.ID
	if profileID == "" {
		profileID = profile.Metadata.ID
	}
	var host struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", owner.token, map[string]any{"name": "matrix-host", "labels": map[string]string{"tier": "web"},
		"spec": map[string]any{"presence": "Managed"}}, http.StatusCreated, &host)
	var group struct {
		ID string `json:"id"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/managed/groups", owner.token, map[string]any{"name": "matrix-group", "selector": "tier=web"}, http.StatusCreated, &group)
	// A well-formed ID of an Operation that does not exist: allowed callers
	// get 404, others must still get 403.
	missingOperation, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{
		"/api/v1/managed/operations/{id}":      string(missingOperation),
		"/api/v1/environments/{id}":            fmt.Sprint(env.ID),
		"/api/v1/secrets/{id}":                 secret.ID,
		"/api/v1/managed/access-profiles/{id}": profileID,
		"/api/v1/managed/hosts/{id}":           host.Metadata.ID,
		"/api/v1/managed/groups/{id}":          group.ID,
		// Likewise a schedule that does not exist.
		"/api/v1/managed/schedules/{id}":              string(missingOperation),
		"/api/v1/managed/configurations/{id}":         string(missingOperation),
		"/api/v1/managed/config-assignments/{id}":     string(missingOperation),
		"/api/v1/managed/config-policies/{id}":        string(missingOperation),
		"/api/v1/managed/config-plans/{id}":           string(missingOperation),
		"/api/v1/managed/config-rollouts/{id}":        string(missingOperation),
		"/api/v1/managed/workflows/{id}":              string(missingOperation),
		"/api/v1/managed/run-templates/{id}":          string(missingOperation),
		"/api/v1/managed/imports/{id}":                string(missingOperation),
		"/api/v1/managed/workflow-runs/{id}":          string(missingOperation),
		"/api/v1/managed/host-relationships/{id}":     string(missingOperation),
		"/api/v1/agents/join-tokens/{id}":             "join-missing",
		"/api/v1/members/{id}":                        fmt.Sprint(operatorID),
		"/api/v1/runtime-config/revisions/{revision}": "1",
	}
	resolve := func(path string) string {
		for prefix, id := range ids {
			if base := strings.TrimSuffix(prefix, "/{id}"); strings.HasPrefix(path, prefix) || strings.HasPrefix(path, base+"/{id}") {
				path = strings.Replace(path, "{id}", id, 1)
				path = strings.Replace(path, "{revision}", id, 1)
			}
		}
		return strings.NewReplacer("{id}", "missing", "{revision}", "1", "{version}", "1", "{number}", "1", "{hostId}", host.Metadata.ID, "{environmentId}", "1", "{file}", "missing").Replace(path)
	}
	// Bodies that pass validation where it is cheap, so a 400 cannot mask a
	// missing authorization check.
	bodies := map[string]any{
		"POST /api/v1/environments":                   map[string]string{"name": "matrix-new"},
		"PUT /api/v1/environments/{id}":               map[string]string{"name": "matrix"},
		"POST /api/v1/managed/hosts":                  map[string]any{"name": "matrix-new", "spec": map[string]any{"presence": "Managed"}},
		"POST /api/v1/managed/hosts/batch":            map[string]any{"hosts": []map[string]any{{"name": "matrix-batch", "spec": map[string]any{"presence": "Managed"}}}},
		"PATCH /api/v1/managed/hosts/{id}/labels":     map[string]any{"labels": map[string]string{"tier": "web"}},
		"POST /api/v1/managed/hosts/{id}/trust-agent": map[string]any{"expectedRevision": 1},
		"POST /api/v1/managed/hosts/{id}/trust": map[string]any{"generation": 1,
			"fingerprints": []string{"SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}},
		"POST /api/v1/managed/groups": map[string]any{"name": "matrix-other", "selector": "tier=web"},
		"POST /api/v1/managed/host-relationships": map[string]any{
			"from": map[string]any{"host": host.Metadata.ID, "service": "web.service"},
			"to":   map[string]any{"host": host.Metadata.ID, "service": "db.service"}},
		"PUT /api/v1/managed/groups/{id}":             map[string]any{"expectedRevision": 1, "selector": "tier=web"},
		"POST /api/v1/managed/schedules":              map[string]any{"name": "matrix-schedule"},
		"PUT /api/v1/managed/schedules/{id}":          map[string]any{"expectedRevision": 1},
		"POST /api/v1/managed/schedules/{id}/enable":  map[string]any{"expectedRevision": 1},
		"POST /api/v1/managed/schedules/{id}/disable": map[string]any{"expectedRevision": 1},
		"POST /api/v1/managed/operations/preview":     map[string]any{"selector": "tier=web"},
		"POST /api/v1/managed/configurations": map[string]any{"name": "matrix-config",
			"document": "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec: {path: /etc/motd, content: x}\n"},
		"POST /api/v1/managed/configurations/validate": map[string]any{
			"document": "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec: {path: /etc/motd, content: x}\n"},
		"POST /api/v1/managed/imports/{id}/rollback":  map[string]any{"to": 1, "validateOnly": true},
		"POST /api/v1/managed/imports/{id}/remove":    map[string]any{"validateOnly": true},
		"POST /api/v1/managed/imports":                map[string]any{"validateOnly": true, "file": map[string]any{"name": "matrix.yaml", "text": "name: matrix\nenvs: [{name: matrix-new}]\n"}},
		"POST /api/v1/managed/run-templates/validate": map[string]any{"spec": map[string]any{"program": "uptime"}},
		"POST /api/v1/managed/config-policies": map[string]any{"name": "matrix-policy",
			"document": "rules:\n  - {id: a, check: no_enforce}\n"},
		"POST /api/v1/managed/config-policy-tests":          map[string]any{"document": "rules:\n  - {id: a, check: no_enforce}\n"},
		"POST /api/v1/managed/run-templates":                map[string]any{"name": "matrix-template", "spec": map[string]any{"program": "uptime"}},
		"POST /api/v1/managed/run-templates/{id}/revisions": map[string]any{"expectedRevision": 1, "spec": map[string]any{"program": "uptime"}},
		"POST /api/v1/managed/workflows": map[string]any{"name": "matrix-workflow",
			"document": "apiVersion: machinarchy.io/workflow/v1\nstages:\n  - steps:\n      - {id: ok, kind: approval}\n"},
		"POST /api/v1/managed/access-profiles":  map[string]any{"name": "matrix-other", "spec": profileSpec},
		"POST /api/v1/agents/enrollment-tokens": map[string]any{},
		"POST /api/v1/agents/join-tokens": map[string]any{"name": "matrix-join", "maxHosts": 1,
			"accessProfileId": profileID},
		"PUT /api/v1/members/{id}/role":                              map[string]string{"role": "operator"},
		"PUT /api/v1/members/{id}/environments/{environmentId}/role": map[string]string{"role": "reader"},
		// Authorized callers reach validation (400): no password changes.
		"POST /api/v1/me/password": map[string]string{"currentPassword": "x", "newPassword": "short"},
	}

	// Every documented route must be in the matrix, and vice versa.
	status, specData := c.call(http.MethodGet, "/openapi.json", "", nil)
	if status != http.StatusOK {
		t.Fatalf("openapi.json = %d", status)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(specData, &spec); err != nil {
		t.Fatal(err)
	}
	var routes []string
	for path, methods := range spec.Paths {
		for method := range methods {
			routes = append(routes, strings.ToUpper(method)+" "+path)
		}
	}
	// Reads first, deletions last, so destructive calls run after everything
	// that needs the resources.
	weight := map[string]int{"GET": 0, "POST": 1, "PUT": 1, "PATCH": 1, "DELETE": 2}
	// "Log out everywhere" ends the caller's own sessions, so it runs last.
	last := func(route string) bool { return route == "DELETE /api/v1/sessions" }
	sort.Slice(routes, func(i, j int) bool {
		if last(routes[i]) != last(routes[j]) {
			return last(routes[j])
		}
		mi, mj := strings.Fields(routes[i])[0], strings.Fields(routes[j])[0]
		if weight[mi] != weight[mj] {
			return weight[mi] < weight[mj]
		}
		return routes[i] < routes[j]
	})
	for _, route := range routes {
		if _, ok := matrix[route]; !ok {
			t.Errorf("route %s has no entry in the authorization matrix", route)
		}
	}
	for route := range matrix {
		if _, ok := spec.Paths[strings.SplitN(route, " ", 2)[1]]; !ok {
			t.Errorf("matrix entry %s is not a documented route", route)
		}
	}

	for _, route := range routes {
		want, ok := matrix[route]
		if !ok || strings.HasPrefix(route, "POST /api/auth/") {
			continue // auth endpoints are covered by their own tests
		}
		method, path := strings.Fields(route)[0], strings.Fields(route)[1]
		for _, p := range principals {
			target := resolve(path)
			if route == "DELETE /api/v1/managed/hosts/{id}" || route == "DELETE /api/v1/managed/groups/{id}" || route == "DELETE /api/v1/managed/schedules/{id}" {
				target += "?revision=1"
			}
			switch route {
			case "DELETE /api/v1/managed/configurations/{id}", "DELETE /api/v1/managed/config-policies/{id}":
				target += "?revision=1"
			case "DELETE /api/v1/managed/config-assignments/{id}":
				target += "?resourceVersion=1"
			}
			if route == "DELETE /api/v1/members/{id}" {
				target = fmt.Sprintf("/api/v1/members/%d", removableID)
			}
			status, body := c.call(method, target, p.token, bodies[route])
			denied := status == http.StatusUnauthorized || status == http.StatusForbidden
			switch {
			case p.allowedOn(route, want) && denied:
				t.Errorf("%s as %s: denied with %d %s, want access", route, p.name, status, body)
			case !p.allowedOn(route, want) && p.token == "" && status != http.StatusUnauthorized:
				t.Errorf("%s as %s: %d, want 401", route, p.name, status)
			case !p.allowedOn(route, want) && p.token != "" && status != http.StatusForbidden:
				t.Errorf("%s as %s: %d %s, want 403", route, p.name, status, body)
			}
		}
	}
}

// matrixKey is a real private key: the secret store refuses one it cannot read.
func matrixKey(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "matrix")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}
