package managedresource_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/managedresource"
)

type apiFixture struct {
	t       *testing.T
	server  *echo.Echo
	hosts   []*resource.Host
	profile *resource.AccessProfile
	app     *service.ManagedResourceService
	stores  *store.Stores
	handler *managedresource.Handler
}

// newAPI serves /managed over a real SQLite store. The X-Role header picks
// the caller's role; without it the request is unauthenticated.
func newAPI(t *testing.T) *apiFixture {
	t.Helper()
	return newAPIWithChecker(t, nil)
}

// newAPIWithChecker is newAPI on a server that can check Hosts.
func newAPIWithChecker(t *testing.T, checker service.HostChecker) *apiFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "api.db"))
	stores, err := store.Open(ctx, store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "api.db"),
		EncryptionSecret: "handler-test-key-material-that-is-long-enough"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	secretService, err := secrets.New(stores.Secrets, &secrets.LocalProvider{KeyID: "k", Key: []byte("0123456789abcdef0123456789abcdef")}, secrets.DenyAllResolutionAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	secretService.SetPinChecker(stores.ResourceProfiles)
	policy := domain.ExecutionPolicy{Enabled: true, AllowAny: true}
	application, err := service.NewManagedResourceService(service.ManagedResourceDeps{Hosts: stores.ResourceHosts,
		Profiles: stores.ResourceProfiles, Operations: stores.Operations, ExecutionPolicy: func() domain.ExecutionPolicy { return policy },
		Secrets: secretService, Environments: stores.Environments, Identities: stores.Access, MemberGrants: stores.MemberGrants, HostChecker: checker,
		InOneStep: stores.InOneStep, EnvironmentStore: stores.Environments})
	if err != nil {
		t.Fatal(err)
	}

	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	secret, err := secretService.Create(ctx, owner, secrets.Input{Name: "ssh", Purpose: secrets.PurposeSSHCredential, Value: "top-secret-value"})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := application.CreateAccessProfile(ctx, owner, "deploy", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword,
		Credential: resource.SecretReference{ID: secret.ID, Version: secret.CurrentVersion}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f := &apiFixture{t: t, profile: profile, app: application, stores: stores}
	for i, tier := range []string{"web", "web", "db"} {
		host, err := application.CreateHost(ctx, owner, fmt.Sprintf("host-%d", i), map[string]string{"tier": tier},
			resource.HostSpec{AccessProfileID: profile.ID, AccessTarget: resource.HostAccessTarget{Endpoint: fmt.Sprintf("10.0.0.%d:22", i+1)}})
		if err != nil {
			t.Fatal(err)
		}
		f.hosts = append(f.hosts, host)
	}

	e := echo.New()
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if role := c.Request().Header.Get("X-Role"); role != "" {
				user := 1
				if id, err := strconv.Atoi(c.Request().Header.Get("X-User")); err == nil {
					user = id
				}
				middleware.SetPrincipal(c, domain.Principal{UserID: user, WorkspaceID: 1, Role: domain.Role(role)})
			}
			return next(c)
		}
	})
	f.handler = managedresource.NewHandler(application)
	managedresource.RegisterRoutes(e.Group(""), f.handler)
	f.server = e
	return f
}

type response struct {
	status   int
	body     map[string]any
	raw      string
	location string
}

func (f *apiFixture) do(role domain.Role, method, path string, body any) response {
	f.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Content-Type", "application/json")
	if role != "" {
		request.Header.Set("X-Role", string(role))
	}
	recorder := httptest.NewRecorder()
	f.server.ServeHTTP(recorder, request)
	out := response{status: recorder.Code, raw: recorder.Body.String(), location: recorder.Header().Get("Location")}
	_ = json.Unmarshal(recorder.Body.Bytes(), &out.body)
	return out
}

func (f *apiFixture) expect(got response, status int, what string) response {
	f.t.Helper()
	if got.status != status {
		f.t.Fatalf("%s: status %d, want %d (body %s)", what, got.status, status, got.raw)
	}
	if status >= 400 && (got.body["code"] == nil || got.body["error"] == nil) {
		f.t.Fatalf("%s: error body %s lacks error/code", what, got.raw)
	}
	// Every 202 names the Operation to poll, and nothing else does (ADR-033).
	id, _ := got.body["id"].(string)
	want := ""
	if status == http.StatusAccepted {
		want = "/api/v1/managed/operations/" + id
	}
	if got.location != want {
		f.t.Fatalf("%s: Location %q, want %q", what, got.location, want)
	}
	return got
}

func items(r response) []any {
	list, _ := r.body["items"].([]any)
	return list
}

func TestManagedAPIAuthorizationAndQueries(t *testing.T) {
	f := newAPI(t)
	const owner, operator, reader = domain.RoleOwner, domain.RoleOperator, domain.RoleReader
	host := f.hosts[0]

	f.expect(f.do("", http.MethodGet, "/managed/hosts", nil), http.StatusUnauthorized, "anonymous list")

	// Listing with keyset pagination and selectors.
	all := f.expect(f.do(reader, http.MethodGet, "/managed/hosts", nil), http.StatusOK, "reader list")
	if len(items(all)) != 3 {
		t.Fatalf("hosts = %d, want 3", len(items(all)))
	}
	first := f.expect(f.do(reader, http.MethodGet, "/managed/hosts?selector=tier%3Dweb&limit=1", nil), http.StatusOK, "selector page 1")
	cursor, _ := first.body["nextCursor"].(string)
	if len(items(first)) != 1 || cursor == "" {
		t.Fatalf("first selector page = %s", first.raw)
	}
	second := f.expect(f.do(reader, http.MethodGet, "/managed/hosts?selector=tier%3Dweb&limit=1&cursor="+cursor, nil), http.StatusOK, "selector page 2")
	if len(items(second)) != 1 || items(second)[0].(map[string]any)["metadata"].(map[string]any)["name"] == items(first)[0].(map[string]any)["metadata"].(map[string]any)["name"] {
		t.Fatalf("second selector page = %s", second.raw)
	}
	f.expect(f.do(reader, http.MethodGet, "/managed/hosts?selector=tier+in+(", nil), http.StatusBadRequest, "bad selector")

	// Labels and deletion need inventory:write and the current revision.
	labelsPath := "/managed/hosts/" + string(host.Metadata.ID) + "/labels"
	f.expect(f.do(reader, http.MethodPatch, labelsPath, map[string]any{"revision": host.Metadata.Revision, "labels": map[string]string{"tier": "canary"}}), http.StatusForbidden, "reader labels")
	f.expect(f.do(operator, http.MethodPatch, labelsPath, map[string]any{"revision": 99, "labels": map[string]string{"tier": "canary"}}), http.StatusConflict, "stale labels")
	labelled := f.expect(f.do(operator, http.MethodPatch, labelsPath, map[string]any{"revision": host.Metadata.Revision, "labels": map[string]string{"tier": "canary"}}), http.StatusOK, "operator labels")
	revision := labelled.body["metadata"].(map[string]any)["revision"].(float64)

	hostPath := "/managed/hosts/" + string(host.Metadata.ID)
	f.expect(f.do(reader, http.MethodDelete, fmt.Sprintf("%s?revision=%d", hostPath, int(revision)), nil), http.StatusForbidden, "reader delete")
	f.expect(f.do(operator, http.MethodDelete, hostPath, nil), http.StatusBadRequest, "delete without revision")
	f.expect(f.do(operator, http.MethodDelete, hostPath+"?revision=1", nil), http.StatusConflict, "stale delete")

	// Access Profiles: references only, owner-only deletion, refused while bound.
	profiles := f.expect(f.do(reader, http.MethodGet, "/managed/access-profiles", nil), http.StatusOK, "list profiles")
	if len(items(profiles)) != 1 || strings.Contains(profiles.raw, "top-secret-value") {
		t.Fatalf("profiles = %s", profiles.raw)
	}
	profilePath := "/managed/access-profiles/" + string(f.profile.ID)
	view := f.expect(f.do(reader, http.MethodGet, profilePath, nil), http.StatusOK, "get profile")
	if view.body["spec"] == nil || strings.Contains(view.raw, "top-secret-value") {
		t.Fatalf("profile view = %s", view.raw)
	}
	f.expect(f.do(operator, http.MethodDelete, profilePath, nil), http.StatusForbidden, "operator profile delete")
	f.expect(f.do(owner, http.MethodDelete, profilePath, nil), http.StatusConflict, "delete bound profile")

	// Preview, then submit bound to the previewed set.
	rule := map[string]any{"selector": "tier=web"}
	f.expect(f.do(reader, http.MethodPost, "/managed/operations/preview", map[string]any{"targets": map[string]any{}}), http.StatusBadRequest, "empty rule")
	preview := f.expect(f.do(reader, http.MethodPost, "/managed/operations/preview", map[string]any{"targets": rule}), http.StatusOK, "preview")
	hash, _ := preview.body["targetsHash"].(string)
	if len(preview.body["hosts"].([]any)) != 1 || hash == "" { // host-0 is now tier=canary
		t.Fatalf("preview = %s", preview.raw)
	}
	run := map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}
	f.expect(f.do(reader, http.MethodPost, "/managed/operations", map[string]any{"targets": rule, "task": run, "concurrency": 1}), http.StatusForbidden, "reader submit")
	changed := f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"targets": rule, "expectTargetsHash": "stale", "task": run, "concurrency": 1}), http.StatusConflict, "stale hash")
	if changed.body["code"] != "targets_changed" {
		t.Fatalf("stale hash body = %s", changed.raw)
	}
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"targets": rule, "hostIds": []string{string(host.Metadata.ID)}, "task": run, "concurrency": 1}), http.StatusBadRequest, "hostIds and targets")
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"targets": rule, "expectTargetsHash": hash, "task": run, "concurrency": 1}), http.StatusAccepted, "submit")

	// Operation summaries are visible to readers and carry no argv.
	ops := f.expect(f.do(reader, http.MethodGet, "/managed/operations", nil), http.StatusOK, "list operations")
	if len(items(ops)) != 1 || strings.Contains(ops.raw, "uptime") {
		t.Fatalf("operations = %s", ops.raw)
	}
	f.expect(f.do(reader, http.MethodGet, "/managed/operations?cursor=%21%21", nil), http.StatusBadRequest, "bad cursor")
	f.expect(f.do(reader, http.MethodGet, "/managed/operations?createdAfter=yesterday", nil), http.StatusBadRequest, "bad time")
	f.expect(f.do(reader, http.MethodGet, "/managed/operations?state=Failed&state=TimedOut", nil), http.StatusOK, "several states")
	f.expect(f.do(reader, http.MethodGet, "/managed/operations?"+strings.Repeat("state=Failed&", 17), nil), http.StatusBadRequest, "too many states")
	f.expect(f.do(reader, http.MethodGet, "/managed/operations?host="+string(f.hosts[2].Metadata.ID), nil), http.StatusOK, "host filter")

	// A host with an active Operation cannot be deleted.
	busy := f.hosts[1]
	f.expect(f.do(operator, http.MethodDelete, fmt.Sprintf("/managed/hosts/%s?revision=%d", busy.Metadata.ID, busy.Metadata.Revision), nil), http.StatusConflict, "delete busy host")
	idle := f.hosts[2]
	f.expect(f.do(operator, http.MethodDelete, fmt.Sprintf("/managed/hosts/%s?revision=%d", idle.Metadata.ID, idle.Metadata.Revision), nil), http.StatusNoContent, "delete idle host")
	f.expect(f.do(reader, http.MethodGet, "/managed/hosts/"+string(idle.Metadata.ID), nil), http.StatusNotFound, "deleted host")
}

func TestCapabilityOperationsAPI(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	ctx := context.Background()
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	agents, err := f.app.CreateAccessProfile(ctx, owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	agentHost, err := f.app.CreateHost(ctx, owner, "agent-0", map[string]string{"tier": "agent"}, resource.HostSpec{AccessProfileID: agents.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.CreateAccessProfile(ctx, owner, "bad", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true, Username: "root"}); err == nil {
		t.Fatal("an agent profile with a username was accepted")
	}

	capability := map[string]any{"name": "service.status", "input": map[string]any{"service": "nginx.service"}, "timeoutSeconds": 30}
	run := map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}
	agentIDs := []string{string(agentHost.Metadata.ID)}
	f.expect(f.do(reader, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs, "task": capability}), http.StatusForbidden, "reader capability")
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs}), http.StatusBadRequest, "no task")
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs, "task": capability, "run": map[string]any{"argv": []string{"uptime"}}}), http.StatusBadRequest, "a task beside the old run shape")
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs, "task": map[string]any{"name": "Bad Name!"}}), http.StatusBadRequest, "bad capability name")
	// Old shapes and unknown members are refused, never half-accepted.
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs, "capability": capability}), http.StatusBadRequest, "the old capability shape")
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs, "task": map[string]any{"name": "config.apply"}}), http.StatusBadRequest, "a reserved task name")
	// Each task needs hosts of its connector.
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": agentIDs, "task": run, "concurrency": 1}), http.StatusBadRequest, "run on an agent host")
	f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"hostIds": []string{string(f.hosts[0].Metadata.ID)}, "task": capability}), http.StatusBadRequest, "capability on an SSH host")

	submitted := f.expect(f.do(operator, http.MethodPost, "/managed/operations", map[string]any{"targets": map[string]any{"selector": "tier=agent"}, "task": capability}), http.StatusAccepted, "submit capability")
	if spec, _ := submitted.body["spec"].(map[string]any); spec["task"].(map[string]any)["name"] != "service.status" {
		t.Fatalf("submitted = %s", submitted.raw)
	}
	id, _ := submitted.body["id"].(string)
	view := f.expect(f.do(reader, http.MethodGet, "/managed/operations/"+id, nil), http.StatusOK, "get capability Operation")
	if !strings.Contains(view.raw, "service.status") || strings.Contains(view.raw, "nginx.service") {
		t.Fatalf("capability view must name the capability and hide its input: %s", view.raw)
	}
}

// C-01: a host without environmentId joins the default environment (ID 1 on
// a fresh database), an explicit one is kept, and an unknown one is a 422.
func TestHostEnvironmentOverHTTP(t *testing.T) {
	f := newAPI(t)
	hostBody := func(name string, environment int) map[string]any {
		body := map[string]any{"name": name, "spec": map[string]any{"accessTarget": map[string]any{"endpoint": "192.0.2.9:22"}}}
		if environment != 0 {
			body["environmentId"] = environment
		}
		return body
	}
	created := f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/hosts", hostBody("env-a", 0)), http.StatusCreated, "create without env")
	metadata, _ := created.body["metadata"].(map[string]any)
	if metadata["environmentId"] != float64(1) {
		t.Fatalf("default environment = %v, want 1 (%s)", metadata["environmentId"], created.raw)
	}
	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/hosts", hostBody("env-b", 1)), http.StatusCreated, "create in env 1")
	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/hosts", hostBody("env-c", 9999)), http.StatusUnprocessableEntity, "create in unknown env")

	path := "/managed/hosts/" + metadata["id"].(string)
	update := map[string]any{"revision": 1, "generation": 1, "environmentId": 9999,
		"spec": map[string]any{"presence": "Managed", "accessTarget": map[string]any{"endpoint": "192.0.2.9:22"}}}
	f.expect(f.do(domain.RoleOperator, http.MethodPut, path, update), http.StatusUnprocessableEntity, "move to unknown env")
	f.expect(f.do(domain.RoleReader, http.MethodPut, path, update), http.StatusForbidden, "reader move")
	update["environmentId"] = 1
	f.expect(f.do(domain.RoleOperator, http.MethodPut, path, update), http.StatusNoContent, "update with the current env")
}

// A protected environment is enforced for every HTTP client, curl included:
// no confirmation, a wrong name, or the right one as a string or a list.
func TestProtectedEnvironmentOverHTTP(t *testing.T) {
	f := newAPI(t)
	ctx := context.Background()
	protected := true
	if _, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: 1, WorkspaceID: 1, Name: "default", Protected: &protected}); err != nil {
		t.Fatal(err)
	}
	host := f.hosts[0]
	id := string(host.Metadata.ID)
	refused := func(got response, what string) {
		t.Helper()
		f.expect(got, http.StatusConflict, what)
		if got.body["code"] != "protected_environment_confirmation_required" || !strings.Contains(got.raw, "default") {
			t.Fatalf("%s: body %s", what, got.raw)
		}
	}
	run := func(extra map[string]any) map[string]any {
		body := map[string]any{"hostIds": []string{id}, "task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}, "concurrency": 1}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	refused(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations", run(nil)), "run without confirmation")
	refused(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations", run(map[string]any{"confirmEnvironment": "prod"})), "run with a wrong name")
	refused(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations",
		map[string]any{"targets": map[string]any{"all": true}, "task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}, "concurrency": 1}), "bulk run on all")
	refused(f.do(domain.RoleOperator, http.MethodDelete, fmt.Sprintf("/managed/hosts/%s?revision=%d", id, host.Metadata.Revision), nil), "delete without confirmation")
	refused(f.do(domain.RoleOperator, http.MethodDelete, fmt.Sprintf("/managed/hosts/%s?revision=%d&confirmEnvironment=x", id, host.Metadata.Revision), nil), "delete with a wrong name")
	update := map[string]any{"revision": host.Metadata.Revision, "generation": host.Metadata.Generation, "spec": host.Spec}
	refused(f.do(domain.RoleOperator, http.MethodPut, "/managed/hosts/"+id, update), "update without confirmation")
	refused(f.do(domain.RoleOwner, http.MethodPost, "/managed/hosts/"+id+"/trust",
		map[string]any{"generation": host.Metadata.Generation, "fingerprints": []string{"SHA256:" + strings.Repeat("A", 43)}}), "trust without confirmation")

	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations", run(map[string]any{"confirmEnvironment": "default"})), http.StatusAccepted, "run confirmed by a string")
	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations", run(map[string]any{"confirmEnvironment": []string{"default"}})), http.StatusAccepted, "run confirmed by a list")
	update["confirmEnvironment"] = "default"
	f.expect(f.do(domain.RoleOperator, http.MethodPut, "/managed/hosts/"+id, update), http.StatusNoContent, "confirmed update")
}

func TestHostDetailFacts(t *testing.T) {
	f := newAPI(t)
	id := f.hosts[0].Metadata.ID
	path := "/managed/hosts/" + string(id)

	// Absent facts are explicit, not a missing key.
	got := f.expect(f.do(domain.RoleReader, http.MethodGet, path, nil), http.StatusOK, "no facts")
	if value, present := got.body["facts"]; !present || value != nil || got.body["metadata"] == nil {
		t.Fatalf("detail without facts = %s", got.raw)
	}

	collected := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	facts, ok := f.stores.ResourceHosts.(resource.HostFactsRepository)
	if !ok {
		t.Fatal("the store keeps no facts")
	}
	if err := facts.SaveHostFacts(context.Background(), resource.HostFacts{WorkspaceID: 1, HostID: id, CollectedAt: collected,
		OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: 2}); err != nil {
		t.Fatal(err)
	}
	got = f.expect(f.do(domain.RoleReader, http.MethodGet, path, nil), http.StatusOK, "facts")
	stored, _ := got.body["facts"].(map[string]any)
	if stored["collectedAt"] != collected.Format(time.RFC3339) || stored["osPlatform"] != "linux" || stored["logicalCpus"] != float64(2) {
		t.Fatalf("detail = %s", got.raw)
	}

	// Reading facts takes exactly what reading the Host takes.
	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous detail")
	f.expect(f.do(domain.Role("nobody"), http.MethodGet, path, nil), http.StatusForbidden, "unknown role detail")
	if _, err := f.app.GetHostDetail(context.Background(), domain.Principal{UserID: 1, WorkspaceID: 2, Role: domain.RoleOwner}, id); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("another workspace: %v", err)
	}

	// History has the same authority; an unknown Host is not an empty history.
	history := f.expect(f.do(domain.RoleReader, http.MethodGet, path+"/facts/history", nil), http.StatusOK, "history")
	entries, _ := history.body["items"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["collectedAt"] != collected.Format(time.RFC3339) {
		t.Fatalf("history = %s", history.raw)
	}
	f.expect(f.do("", http.MethodGet, path+"/facts/history", nil), http.StatusUnauthorized, "anonymous history")
	f.expect(f.do(domain.Role("nobody"), http.MethodGet, path+"/facts/history", nil), http.StatusForbidden, "unknown role history")
	if _, err := f.app.GetHostFactsHistory(context.Background(), domain.Principal{UserID: 1, WorkspaceID: 2, Role: domain.RoleOwner}, id); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("history from another workspace: %v", err)
	}
	f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts/00000000-0000-4000-8000-00000000dead/facts/history", nil), http.StatusNotFound, "history of an unknown host")

	// The inventory is a separate read with the same authority.
	none := f.expect(f.do(domain.RoleReader, http.MethodGet, path+"/packages", nil), http.StatusOK, "no inventory")
	if value, present := none.body["inventory"]; !present || value != nil {
		t.Fatalf("without an inventory = %s", none.raw)
	}
	if err := f.stores.ResourceHosts.(resource.HostPackagesRepository).SaveHostPackages(context.Background(), resource.HostPackages{WorkspaceID: 1,
		HostID: id, CollectedAt: collected, Manager: "dpkg", Truncated: true, Packages: []resource.HostPackage{{Name: "bash", Version: "5.2"}}}); err != nil {
		t.Fatal(err)
	}
	some := f.expect(f.do(domain.RoleReader, http.MethodGet, path+"/packages", nil), http.StatusOK, "inventory")
	inventory, _ := some.body["inventory"].(map[string]any)
	if packages, _ := inventory["packages"].([]any); len(packages) != 1 || inventory["truncated"] != true || inventory["manager"] != "dpkg" {
		t.Fatalf("inventory = %s", some.raw)
	}
	if detail := f.expect(f.do(domain.RoleReader, http.MethodGet, path, nil), http.StatusOK, "detail"); strings.Contains(detail.raw, "bash") {
		t.Fatalf("the detail carries packages: %s", detail.raw)
	}
	f.expect(f.do("", http.MethodGet, path+"/packages", nil), http.StatusUnauthorized, "anonymous inventory")
	f.expect(f.do(domain.Role("nobody"), http.MethodGet, path+"/packages", nil), http.StatusForbidden, "unknown role inventory")
	if _, err := f.app.GetHostPackages(context.Background(), domain.Principal{UserID: 1, WorkspaceID: 2, Role: domain.RoleOwner}, id); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("inventory from another workspace: %v", err)
	}
	f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts/00000000-0000-4000-8000-00000000dead/packages", nil), http.StatusNotFound, "inventory of an unknown host")

	// The list does not carry facts.
	list := f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts", nil), http.StatusOK, "list")
	if strings.Contains(list.raw, `"facts"`) {
		t.Fatalf("list = %s", list.raw)
	}
}

// List, preview and run resolve Hosts by their stored facts; a Host without
// facts is not selected by a comparison.
func TestTargetsByFacts(t *testing.T) {
	f := newAPI(t)
	facts := f.stores.ResourceHosts.(resource.HostFactsRepository)
	for i, platform := range []string{"linux", "darwin"} { // host-2 reports none
		if err := facts.SaveHostFacts(context.Background(), resource.HostFacts{WorkspaceID: 1, HostID: f.hosts[i].Metadata.ID,
			CollectedAt: time.Now().UTC(), OSPlatform: platform, Architecture: "amd64", LogicalCPUs: 1,
			Custom: map[string]string{"role": platform + "+1"}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(got response, key string, want ...int) {
		t.Helper()
		list, _ := got.body[key].([]any)
		if len(list) != len(want) {
			t.Fatalf("matched = %s, want hosts %v", got.raw, want)
		}
		for _, i := range want {
			if !strings.Contains(got.raw, string(f.hosts[i].Metadata.ID)) {
				t.Fatalf("matched = %s, want hosts %v", got.raw, want)
			}
		}
	}
	for query, want := range map[string][]int{
		"facts.os%3Dlinux":               {0},
		"facts.os!%3Dlinux":              {1},
		"!facts.os":                      {2},
		"facts.custom.role%3Dlinux%2B1":  {0},
		"facts.custom.role!%3Dlinux%2B1": {1},
		"!facts.custom.role":             {2},
		"facts.arch%3Damd64,tier%3Dweb":  {0, 1},
	} {
		check(f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts?selector="+query, nil), http.StatusOK, query), "items", want...)
	}
	f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts?selector=facts.oss%3Dx", nil), http.StatusBadRequest, "unknown fact")

	preview := func(rule map[string]any) response {
		return f.do(domain.RoleReader, http.MethodPost, "/managed/operations/preview", map[string]any{"targets": rule})
	}
	rule := map[string]any{"selector": "facts.os=linux"}
	got := f.expect(preview(rule), http.StatusOK, "preview")
	check(got, "hosts", 0)
	f.expect(preview(map[string]any{"selector": "facts.oss=linux"}), http.StatusBadRequest, "preview unknown fact")
	// A Host named in exclude is evaluated with its facts too: host-0 has
	// them, so "!facts.os" never lists it as excluded.
	excluded := f.expect(preview(map[string]any{"selector": "!facts.os", "exclude": []string{"host-0"}}), http.StatusOK, "exclude")
	check(excluded, "hosts", 2)
	if list, _ := excluded.body["excluded"].([]any); len(list) != 0 {
		t.Fatalf("excluded = %s", excluded.raw)
	}

	run := f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations",
		map[string]any{"targets": rule, "expectTargetsHash": got.body["targetsHash"],
			"task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}, "concurrency": 1}), http.StatusAccepted, "run")
	if !strings.Contains(run.raw, string(f.hosts[0].Metadata.ID)) || strings.Contains(run.raw, string(f.hosts[1].Metadata.ID)) {
		t.Fatalf("run targets = %s", run.raw)
	}
}

// List, preview and run resolve Hosts by package; a Host whose inventory is
// truncated or missing is never selected by a negation.
func TestTargetsByPackages(t *testing.T) {
	f := newAPI(t)
	inventories := f.stores.ResourceHosts.(resource.HostPackagesRepository)
	save := func(host int, truncated bool, packages ...resource.HostPackage) {
		t.Helper()
		if err := inventories.SaveHostPackages(context.Background(), resource.HostPackages{WorkspaceID: 1, HostID: f.hosts[host].Metadata.ID,
			CollectedAt: time.Now().UTC().Add(-time.Minute), Manager: "dpkg", Truncated: truncated, Packages: packages}); err != nil {
			t.Fatal(err)
		}
	}
	save(0, false, resource.HostPackage{Name: "nginx", Version: "1.24"}, resource.HostPackage{Name: "bash", Version: "5.2"})
	save(1, true, resource.HostPackage{Name: "bash", Version: "5.1"}) // host-2 reports none
	check := func(got response, key string, want ...int) {
		t.Helper()
		list, _ := got.body[key].([]any)
		if len(list) != len(want) {
			t.Fatalf("matched = %s, want hosts %v", got.raw, want)
		}
		for _, i := range want {
			if !strings.Contains(got.raw, string(f.hosts[i].Metadata.ID)) {
				t.Fatalf("matched = %s, want hosts %v", got.raw, want)
			}
		}
	}
	preview := func(rule map[string]any) response {
		t.Helper()
		return f.expect(f.do(domain.RoleReader, http.MethodPost, "/managed/operations/preview", map[string]any{"targets": rule}), http.StatusOK, "preview")
	}
	for _, tc := range []struct {
		selector string
		want     []int
	}{
		{"facts.package.bash", []int{0, 1}},
		{"facts.package.bash=5.1", []int{1}},
		{"facts.package.bash!=5.1", []int{0}},
		{"facts.package.bash notin (9)", []int{0}},
		{"facts.package.nginx", []int{0}},
		{"!facts.package.nginx", nil},
		{"!facts.package.curl", []int{0}},
		{"facts.package.bash,tier=web", []int{0, 1}},
	} {
		listed := f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts?selector="+url.QueryEscape(tc.selector), nil), http.StatusOK, tc.selector)
		check(listed, "items", tc.want...)
		check(preview(map[string]any{"selector": tc.selector}), "hosts", tc.want...)
	}
	// A Host named in exclude is evaluated with its packages too.
	excluded := preview(map[string]any{"selector": "facts.package.bash", "exclude": []string{"host-0"}})
	check(excluded, "hosts", 1)
	if list, _ := excluded.body["excluded"].([]any); len(list) != 1 {
		t.Fatalf("excluded = %s", excluded.raw)
	}

	rule := map[string]any{"selector": "!facts.package.curl"}
	got := preview(rule)
	run := f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/operations",
		map[string]any{"targets": rule, "expectTargetsHash": got.body["targetsHash"],
			"task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}, "concurrency": 1}), http.StatusAccepted, "run")
	if !strings.Contains(run.raw, string(f.hosts[0].Metadata.ID)) || strings.Contains(run.raw, string(f.hosts[1].Metadata.ID)) {
		t.Fatalf("run targets = %s", run.raw)
	}
}

// A refused value says which value it is, and the answer never repeats a
// secret that came with the request.
func TestInvalidHostValueNamesTheValue(t *testing.T) {
	f := newAPI(t)
	const secret = "s3cr3t-marker-value"
	body := map[string]any{"name": "bad-trust-" + secret, "spec": map[string]any{
		"accessTarget": map[string]any{"endpoint": "192.0.2.9:22", "trust": []string{"  "}}}}
	got := f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/hosts", body), http.StatusBadRequest, "invalid trust value")
	if got.body["code"] != "invalid_request" || !strings.Contains(fmt.Sprint(got.body["error"]), "trust value is invalid") {
		t.Fatalf("body = %s, want a message that names the trust value", got.raw)
	}
	if strings.Contains(got.raw, secret) {
		t.Fatalf("answer repeats the secret: %s", got.raw)
	}
}
