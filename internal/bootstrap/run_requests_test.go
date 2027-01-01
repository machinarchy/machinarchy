package bootstrap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// requestServer is a server where programs run, with one host in the
// environment production and people who may only look.
type requestServer struct {
	apiClient
	owner      string
	host       string
	production int
}

const requestPassword = "quiet-orchard-lantern-47"

func newRequestServer(t *testing.T, engine bootconfig.DatabaseEngine, requests bool) *requestServer {
	t.Helper()
	execution, err := domain.NewExecutionPolicy(true, []string{"uptime"})
	if err != nil {
		t.Fatal(err)
	}
	s := &requestServer{apiClient: newEngineServer(t, engine, "requests", requestPassword, func(cfg *bootconfig.Config) {
		cfg.RunApproval = domain.RunApprovalPolicy{TTL: time.Hour, Requests: requests}
		cfg.Execution = execution
		cfg.SSHTargetPolicy.AllowedPorts = []uint16{22}
		cfg.SSHTargetPolicy.Allow = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	})}
	s.owner = s.login("admin")
	var production struct{ ID int }
	s.mustJSON(http.MethodPost, "/api/v1/environments", s.owner, map[string]string{"name": "production"}, http.StatusCreated, &production)
	s.production = production.ID
	var secret struct {
		ID      string
		Version int
	}
	s.mustJSON(http.MethodPost, "/api/v1/secrets", s.owner, map[string]string{"name": "key", "purpose": "ssh-credential", "value": matrixKey(t)}, http.StatusCreated, &secret)
	var profile struct{ ID string }
	s.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", s.owner, map[string]any{"name": "web", "spec": map[string]any{"connectorKind": "ssh",
		"authenticationMethod": "private-key", "username": "deploy", "enabled": true, "credential": map[string]any{"id": secret.ID, "version": max(secret.Version, 1)}}}, http.StatusCreated, &profile)
	var host struct{ Metadata struct{ ID string } }
	s.mustJSON(http.MethodPost, "/api/v1/managed/hosts", s.owner, map[string]any{"name": "web-01", "environmentId": production.ID, "spec": map[string]any{"presence": "Managed",
		"accessProfileId": profile.ID, "accessTarget": map[string]any{"endpoint": "192.0.2.10:22", "trust": []string{"SHA256:test"}}}}, http.StatusCreated, &host)
	s.host = host.Metadata.ID
	return s
}

func (s *requestServer) login(name string) string {
	s.t.Helper()
	var session struct{ Token string }
	s.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": name, "password": requestPassword}, http.StatusOK, &session)
	return session.Token
}

// person signs up, as a reader.
func (s *requestServer) person(name string) (string, int) {
	s.t.Helper()
	var created struct{ User struct{ ID int } }
	s.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": name, "email": name + "@example.test", "password": requestPassword}, http.StatusCreated, &created)
	return s.login(name), created.User.ID
}

func (s *requestServer) command(ask bool, argv ...string) map[string]any {
	return map[string]any{"hostIds": []string{s.host}, "task": resource.ExecTask(argv, false, 30), "concurrency": 1, "askApproval": ask, "reason": "disk is full"}
}

// refused wants a refusal with this status and code, and returns what it says.
func (s *requestServer) refused(what, token, method, path string, body any, status int, code string) string {
	s.t.Helper()
	got, data := s.call(method, path, token, body)
	var answer struct{ Error, Code string }
	if err := json.Unmarshal(data, &answer); err != nil || got != status || answer.Code != code {
		s.t.Errorf("%s = %d %s, want %d %s", what, got, data, status, code)
	}
	return answer.Error
}

const submitPath = "/api/v1/managed/operations"

// Asking over HTTP (ADR-139), with a real session, token and database.
func TestReadersAskOverHTTP(t *testing.T) {
	t.Parallel()
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newRequestServer(t, engine, true)
		reader, readerID := s.person("olena")

		var me struct{ RunRequests bool }
		s.mustJSON(http.MethodGet, "/api/v1/me", reader, nil, http.StatusOK, &me)
		if !me.RunRequests {
			t.Error("/me does not say that they can ask")
		}
		said := s.refused("without asking", reader, http.MethodPost, submitPath, s.command(false, "uptime"), http.StatusForbidden, "permission_denied")
		if !strings.Contains(said, "--ask-approval") || !strings.Contains(said, "the operator role") {
			t.Errorf("the refusal says %q", said)
		}
		said = s.refused("a template", reader, http.MethodPost, submitPath, map[string]any{"hostIds": []string{s.host}, "template": map[string]any{"ref": "none"}, "askApproval": true},
			http.StatusForbidden, "permission_denied")
		if !strings.Contains(said, "only a command can be asked for") {
			t.Errorf("the refusal of a template says %q", said)
		}
		said = s.refused("not allowed", reader, http.MethodPost, submitPath, s.command(true, "reboot"), http.StatusForbidden, "execution_not_allowed")
		if strings.Contains(said, "uptime") || strings.Contains(said, "pattern") {
			t.Errorf("the refusal lists what is allowed: %q", said)
		}

		// A reader's API token stays read-only.
		var token struct {
			ID    int
			Token string
		}
		s.mustJSON(http.MethodPost, "/api/v1/tokens", s.owner, map[string]any{"name": "ci", "role": "reader"}, http.StatusCreated, &token)
		for name, ask := range map[string]bool{"a token that asks": true, "a token": false} {
			if said := s.refused(name, token.Token, http.MethodPost, submitPath, s.command(ask, "uptime"), http.StatusForbidden, "permission_denied"); said != "permission denied" {
				t.Errorf("%s is told %q", name, said)
			}
		}
		me.RunRequests = false
		s.mustJSON(http.MethodGet, "/api/v1/me", token.Token, nil, http.StatusOK, &me)
		if me.RunRequests {
			t.Error("/me tells a token that it can ask")
		}

		type operation struct {
			ID        string
			Requested bool
			Spec      struct {
				Reason          string
				ApprovalReasons []struct {
					Code         string
					Environments []string
				}
			}
			Status struct{ State string }
		}
		var asked, seen operation
		s.mustJSON(http.MethodPost, submitPath, reader, s.command(true, "uptime"), http.StatusAccepted, &asked)
		if !asked.Requested || asked.Status.State != "PendingApproval" || asked.Spec.Reason != "disk is full" {
			t.Fatalf("asked = %+v", asked)
		}
		path := submitPath + "/" + asked.ID
		s.mustJSON(http.MethodGet, path, s.owner, nil, http.StatusOK, &seen)
		if len(seen.Spec.ApprovalReasons) != 2 || seen.Spec.ApprovalReasons[0].Code != "role" || !slices.Equal(seen.Spec.ApprovalReasons[0].Environments, []string{"production"}) {
			t.Fatalf("the owner reads %+v", seen.Spec.ApprovalReasons)
		}
		s.refused("the author approves", reader, http.MethodPost, path+"/approve", map[string]any{"roleMissingIn": []string{"production"}}, http.StatusForbidden, "permission_denied")
		if said := s.refused("an older client", s.owner, http.MethodPost, path+"/approve", nil, http.StatusConflict, "author_role_missing"); !strings.Contains(said, "production") {
			t.Errorf("the refusal says %q", said)
		}
		s.mustJSON(http.MethodPost, path+"/approve", s.owner, map[string]any{"roleMissingIn": []string{"production"}}, http.StatusOK, &seen)
		if seen.Status.State != "Queued" {
			t.Fatalf("approved = %+v", seen)
		}
		s.refused("the output", reader, http.MethodGet, path+"/targets/"+s.host+"/output?stream=stdout", nil, http.StatusForbidden, "permission_denied")
		s.mustJSON(http.MethodPost, path+"/cancel", reader, nil, http.StatusAccepted, nil)

		// The limit, and then the member is removed.
		for range domain.MaxWaitingRunRequests {
			s.mustJSON(http.MethodPost, submitPath, reader, s.command(true, "uptime"), http.StatusAccepted, &asked)
		}
		s.refused("one too many", reader, http.MethodPost, submitPath, s.command(true, "uptime"), http.StatusConflict, "run_request_limit")
		if status, data := s.call(http.MethodDelete, fmt.Sprintf("/api/v1/members/%d", readerID), s.owner, nil); status >= 300 {
			t.Fatalf("remove = %d %s", status, data)
		}
		s.mustJSON(http.MethodGet, submitPath+"/"+asked.ID, s.owner, nil, http.StatusOK, &seen)
		if seen.Status.State != "Cancelled" {
			t.Errorf("after the removal = %+v", seen.Status)
		}
		s.refused("approve after the removal", s.owner, http.MethodPost, submitPath+"/"+asked.ID+"/approve", nil, http.StatusConflict, "conflict")
	})
}

// With the setting left out nobody can ask, and no answer says that one could.
func TestReadersCannotAskByDefault(t *testing.T) {
	t.Parallel()
	s := newRequestServer(t, bootconfig.SQLite, false)
	reader, _ := s.person("olena")
	for name, ask := range map[string]bool{"asking": true, "not asking": false} {
		if said := s.refused(name, reader, http.MethodPost, submitPath, s.command(ask, "uptime"), http.StatusForbidden, "permission_denied"); strings.Contains(said, "ask") {
			t.Errorf("%s is told %q", name, said)
		}
	}
	_, me := s.call(http.MethodGet, "/api/v1/me", reader, nil)
	_, rights := s.call(http.MethodGet, "/api/v1/rights", reader, nil)
	if strings.Contains(string(me), "runRequests") || strings.Contains(string(rights), "Ask an owner") {
		t.Errorf("me = %s, rights = %s", me, rights)
	}
}

// Every route refuses and answers as the matrix says where people can ask, too.
func TestRouteAuthorizationMatrixWithRequests(t *testing.T) {
	t.Parallel()
	runRouteAuthorizationMatrix(t, newEngineServer(t, bootconfig.SQLite, "matrix", "matrix-owner-secret-phrase", func(cfg *bootconfig.Config) {
		cfg.RunApproval = domain.RunApprovalPolicy{TTL: time.Hour, Requests: true}
	}))
}

func TestRightsSayThatPeopleCanAsk(t *testing.T) {
	t.Parallel()
	s := newRequestServer(t, bootconfig.SQLite, true)
	reader, _ := s.person("olena")
	var rights struct {
		May []struct{ Text, Needs string }
	}
	s.mustJSON(http.MethodGet, "/api/v1/rights", reader, nil, http.StatusOK, &rights)
	at := slices.IndexFunc(rights.May, func(line struct{ Text, Needs string }) bool { return strings.HasPrefix(line.Text, "Ask an owner") })
	if at < 1 || rights.May[at].Needs != "reader" || rights.May[at-1].Needs != "reader" || rights.May[at+1].Needs != "operator" {
		t.Errorf("rights = %+v", rights.May)
	}
}
