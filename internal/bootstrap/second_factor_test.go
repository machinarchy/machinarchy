package bootstrap

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// lockedBuffer collects the server's log.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func captureLog(t *testing.T) *lockedBuffer {
	t.Helper()
	log, previous := &lockedBuffer{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return log
}

// totp is the code offset steps from now for the key the API showed.
func totp(t *testing.T, key string, offset int64) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(key, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return domain.TOTPCode(raw, domain.TOTPStep(time.Now())+offset)
}

// setUpFactor gives the account of token a second factor.
func setUpFactor(t *testing.T, c apiClient, token, password string) (key string, recovery []string) {
	t.Helper()
	var setup struct{ Key, URI string }
	c.mustJSON(http.MethodPost, "/api/v1/me/second-factor", token, map[string]string{"password": password}, http.StatusOK, &setup)
	var done struct{ RecoveryCodes []string }
	c.mustJSON(http.MethodPost, "/api/v1/me/second-factor/confirm", token, map[string]string{"code": totp(t, setup.Key, 0)}, http.StatusOK, &done)
	return setup.Key, done.RecoveryCodes
}

func wantRefusal(t *testing.T, c apiClient, method, path, token string, body any, status int, code string) {
	t.Helper()
	got, data := c.call(method, path, token, body)
	var answer struct{ Code string }
	_ = json.Unmarshal(data, &answer)
	if got != status || answer.Code != code {
		t.Fatalf("%s %s = %d %s, want %d %s", method, path, got, data, status, code)
	}
}

const ownerPassword = "session-owner-secret-phrase"

// The second factor over HTTP (ADR-123): what the routes refuse, and that no
// key or code is in a log, an audit event or a second answer.
func TestSecondFactorRoutes(t *testing.T) {
	log := captureLog(t)
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	c := s.client
	mine, _ := s.login(ownerPassword)
	other, _ := s.login(ownerPassword)
	const path = "/api/v1/me/second-factor"
	wantRefusal(t, c, http.MethodPost, path, mine, map[string]string{"password": "not-the-password"}, http.StatusForbidden, "permission_denied")
	wantRefusal(t, c, http.MethodPost, path+"/confirm", mine, map[string]string{"code": "123456"}, http.StatusConflict, "second_factor_setup_expired")
	wantRefusal(t, c, http.MethodPost, path+"/remove", mine, map[string]string{"password": ownerPassword, "code": "123456"}, http.StatusNotFound, "not_found")

	var setup struct{ Key, URI string }
	c.mustJSON(http.MethodPost, path, mine, map[string]string{"password": ownerPassword}, http.StatusOK, &setup)
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") || setup.Key == "" {
		t.Fatalf("setup = %+v", setup)
	}
	first := totp(t, setup.Key, 0)
	wantRefusal(t, c, http.MethodPost, path+"/confirm", mine, map[string]string{"code": totp(t, setup.Key, 50)}, http.StatusForbidden, "second_factor_invalid")
	wantRefusal(t, c, http.MethodPost, path+"/confirm", other, map[string]string{"code": first}, http.StatusConflict, "second_factor_setup_expired")
	var done struct{ RecoveryCodes []string }
	c.mustJSON(http.MethodPost, path+"/confirm", mine, map[string]string{"code": first}, http.StatusOK, &done)
	if len(done.RecoveryCodes) != domain.RecoveryCodeCount {
		t.Fatalf("%d recovery codes", len(done.RecoveryCodes))
	}
	if s.me(other) != http.StatusUnauthorized || s.me(mine) != http.StatusOK {
		t.Fatal("the other session must end and this one must stay")
	}
	wantRefusal(t, c, http.MethodPost, path, mine, map[string]string{"password": ownerPassword}, http.StatusForbidden, "second_factor_required")
	wantRefusal(t, c, http.MethodPost, path+"/remove", mine, map[string]string{"password": ownerPassword}, http.StatusForbidden, "second_factor_required")
	wantRefusal(t, c, http.MethodPost, path+"/remove", mine, map[string]string{"password": ownerPassword, "code": first}, http.StatusForbidden, "second_factor_invalid")

	// The owner's route is not a way around the own password and code.
	var members []struct {
		UserID       int
		SecondFactor bool
	}
	c.mustJSON(http.MethodGet, "/api/v1/members", mine, nil, http.StatusOK, &members)
	if len(members) != 1 || !members[0].SecondFactor {
		t.Fatalf("members = %+v", members)
	}
	wantRefusal(t, c, http.MethodDelete, fmt.Sprintf("/api/v1/members/%d/second-factor", members[0].UserID), mine, nil, http.StatusBadRequest, "invalid_request")

	// Nothing shows a key or a code again.
	secrets := append([]string{setup.Key, strings.ReplaceAll(setup.Key, " ", "")}, done.RecoveryCodes...)
	for _, read := range []string{path, "/api/v1/me", "/api/v1/members", "/api/v1/audit/events"} {
		_, body := c.call(http.MethodGet, read, mine, nil)
		for _, secret := range secrets {
			if strings.Contains(string(body), secret) {
				t.Errorf("GET %s shows a secret", read)
			}
		}
	}
	c.mustJSON(http.MethodPost, path+"/remove", mine, map[string]string{"password": ownerPassword, "code": strings.ToUpper(done.RecoveryCodes[3])}, http.StatusNoContent, nil)
	var state domain.SecondFactorState
	c.mustJSON(http.MethodGet, path, mine, nil, http.StatusOK, &state)
	if state.Enabled {
		t.Fatal("still on after the removal")
	}
	_, events := c.call(http.MethodGet, "/api/v1/audit/events", mine, nil)
	for _, want := range []string{string(domain.AuditSecondFactorSet), string(domain.AuditRecoveryCodeUsed), string(domain.AuditSecondFactorRemoved)} {
		if !strings.Contains(string(events), want) {
			t.Errorf("no audit event %s", want)
		}
	}
	for _, secret := range append(secrets, ownerPassword) {
		if strings.Contains(log.String(), secret) || strings.Contains(string(events), secret) {
			t.Error("a secret is in the log or the audit trail")
		}
	}
}

// The server command works beside a running server and without a route.
func TestResetSecondFactorCommand(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	dbPath := newDBPath(t)
	s := startSessionServer(t, dbPath, sessionKeyA)
	token, _ := s.login(ownerPassword)
	setUpFactor(t, s.client, token, ownerPassword)

	cfg := testConfig(dbPath)
	// The command reads the environment: nothing of the shell may lead it to
	// another database or key.
	t.Setenv("MACHINARCHY_DATABASE_ENGINE", "sqlite")
	t.Setenv("MACHINARCHY_DATABASE_PATH", dbPath)
	t.Setenv("MACHINARCHY_OPERATOR_TOKEN", "")
	t.Setenv("MACHINARCHY_SESSION_SIGNING_KEY", cfg.SessionSigningKey)
	t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", cfg.EncryptionSecret)
	t.Setenv("MACHINARCHY_CORS_ALLOWED_ORIGINS", "https://m.example.test")
	t.Setenv("MACHINARCHY_SSH_ALLOWED_CIDRS", "10.0.0.0/8")
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		status := RunResetSecondFactor(context.Background(), "machinarchy-test", args, &stdout, &stderr)
		return status, stdout.String(), stderr.String()
	}
	for _, args := range [][]string{nil, {""}, {"--database-path=x"}} {
		if status, _, stderr := run(args...); status != 2 || !strings.Contains(stderr, "reset-second-factor USERNAME") {
			t.Errorf("%q = %d %q, want the usage", args, status, stderr)
		}
	}
	if status, stdout, stderr := run("nobody"); status != 1 || stdout != "" || !strings.Contains(stderr, `no member named "nobody"`) {
		t.Fatalf("an unknown name = %d %q %q", status, stdout, stderr)
	}
	if s.me(token) != http.StatusOK {
		t.Fatal("a refused command changed something")
	}
	if status, stdout, stderr := run("Admin"); status != 0 || !strings.Contains(stdout, "is removed") {
		t.Fatalf("reset = %d %q %q", status, stdout, stderr)
	}
	if s.me(token) != http.StatusUnauthorized {
		t.Fatal("the sessions must end")
	}
	if status, stdout, _ := run("admin"); status != 0 || !strings.Contains(stdout, "Nothing was changed") {
		t.Fatalf("a second reset = %d %q", status, stdout)
	}
	token, _ = s.login(ownerPassword)
	_, events := s.client.call(http.MethodGet, "/api/v1/audit/events", token, nil)
	if !strings.Contains(string(events), domain.SecondFactorRemovedByCommand) || !strings.Contains(string(events), "server command") {
		t.Fatalf("the audit trail lacks the command: %s", events)
	}
}

// The code at sign-in over HTTP: the answers a client decides by.
func TestSignInWithASecondFactor(t *testing.T) {
	log := captureLog(t)
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	c := s.client
	token, _ := s.login(ownerPassword)
	key, recovery := setUpFactor(t, c, token, ownerPassword)
	var created struct{ Token string }
	c.mustJSON(http.MethodPost, "/api/v1/tokens", token, map[string]string{"name": "script", "role": "operator"}, http.StatusCreated, &created)

	const path = "/api/auth/login"
	body := func(password, code string) map[string]string {
		return map[string]string{"username": "admin", "password": password, "code": code}
	}
	_, plain := c.call(http.MethodPost, path, "", map[string]string{"username": "nobody", "password": "not-the-password"})
	_, wrong := c.call(http.MethodPost, path, "", body("not-the-password", ""))
	if !bytes.Equal(plain, wrong) {
		t.Fatalf("a wrong password reveals the second factor: %s, %s", plain, wrong)
	}
	wantRefusal(t, c, http.MethodPost, path, "", body("not-the-password", totp(t, key, 1)), http.StatusUnauthorized, "unauthorized")
	wantRefusal(t, c, http.MethodPost, path, "", body(ownerPassword, ""), http.StatusUnauthorized, "second_factor_required")
	wantRefusal(t, c, http.MethodPost, path, "", body(ownerPassword, totp(t, key, 40)), http.StatusUnauthorized, "second_factor_invalid")
	c.mustJSON(http.MethodPost, path, "", body(ownerPassword, totp(t, key, 1)), http.StatusOK, nil)
	c.mustJSON(http.MethodPost, path, "", body(ownerPassword, recovery[0]), http.StatusOK, nil)
	if s.me(created.Token) != http.StatusOK {
		t.Fatal("an API token must not need a code")
	}
	for range domain.MaxWrongCodes - 1 {
		wantRefusal(t, c, http.MethodPost, path, "", body(ownerPassword, totp(t, key, 40)), http.StatusUnauthorized, "second_factor_invalid")
	}
	wantRefusal(t, c, http.MethodPost, path, "", body(ownerPassword, totp(t, key, 1)), http.StatusTooManyRequests, "second_factor_locked")
	c.mustJSON(http.MethodPost, path, "", body(ownerPassword, recovery[1]), http.StatusOK, nil)
	for _, secret := range append(recovery, key, ownerPassword) {
		if strings.Contains(log.String(), secret) {
			t.Error("a secret is in the log")
		}
	}
}

// MACHINARCHY_OWNER_SECOND_FACTOR=required: an owner without one can only set
// one up, also with a session from before the setting.
func TestOwnerSecondFactorRequired(t *testing.T) {
	dbPath := newDBPath(t)
	before := startSessionServer(t, dbPath, sessionKeyA)
	old, _ := before.login(ownerPassword)
	var api struct{ Token string }
	before.client.mustJSON(http.MethodPost, "/api/v1/tokens", old, map[string]string{"name": "script", "role": "operator"}, http.StatusCreated, &api)
	before.close()

	s := startSessionServerWith(t, dbPath, func(cfg *bootconfig.Config) { cfg.OwnerSecondFactorRequired = true })
	c := s.client
	fresh, status := s.login(ownerPassword)
	if status != http.StatusOK {
		t.Fatalf("an owner without one must be able to sign in: %d", status)
	}
	setupRequired := func(token string) bool {
		var me struct{ SecondFactorSetupRequired bool }
		c.mustJSON(http.MethodGet, "/api/v1/me", token, nil, http.StatusOK, &me)
		return me.SecondFactorSetupRequired
	}
	for name, token := range map[string]string{"new session": fresh, "session from before": old} {
		if !setupRequired(token) {
			t.Errorf("%s: /me does not say what is asked for", name)
		}
		for _, route := range []string{"GET /api/v1/members", "GET /api/v1/environments", "GET /api/v1/managed/hosts", "GET /api/v1/runtime-config",
			"PUT /api/v1/runtime-config", "GET /api/v1/sessions", "POST /api/v1/tokens", "POST /api/v1/me/password", "POST /api/v1/me/second-factor/remove"} {
			method, path, _ := strings.Cut(route, " ")
			wantRefusal(t, c, method, path, token, map[string]string{}, http.StatusForbidden, "second_factor_setup_required")
		}
	}
	if status, _ := c.call(http.MethodGet, "/api/v1/environments", api.Token, nil); status != http.StatusOK {
		t.Errorf("an API token = %d", status)
	}
	setUpFactor(t, c, fresh, ownerPassword)
	c.mustJSON(http.MethodGet, "/api/v1/members", fresh, nil, http.StatusOK, nil)
	if setupRequired(fresh) {
		t.Error("still asked for after the setup")
	}
}

// A fresh code for one action over HTTP (ADR-123 §5): every row of the table is
// refused without one and has changed nothing, and works with one.
func TestActionsThatNeedAFreshCode(t *testing.T) {
	log := captureLog(t)
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	c := s.client
	owner, _ := s.login(ownerPassword)
	var invited struct {
		User struct{ ID int }
	}
	c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "anna", "email": "anna@example.test", "password": ownerPassword}, http.StatusCreated, &invited)
	anna := fmt.Sprintf("/api/v1/members/%d", invited.User.ID)

	type document struct {
		Revision struct {
			Revision uint64
			Config   map[string]any
		}
	}
	active := func() document {
		var d document
		c.mustJSON(http.MethodGet, "/api/v1/runtime-config", owner, nil, http.StatusOK, &d)
		return d
	}
	publish := func(change func(ssh, operations map[string]any)) map[string]any {
		d := active()
		change(d.Revision.Config["ssh"].(map[string]any), d.Revision.Config["operations"].(map[string]any))
		return map[string]any{"expectedRevision": d.Revision.Revision, "config": d.Revision.Config}
	}
	const config = "/api/v1/runtime-config"
	execution := publish(func(_, operations map[string]any) {
		operations["enabled"], operations["allowedPrograms"] = true, []string{"uptime"}
	})

	// An owner without a second factor is told where to set one up.
	wantRefusal(t, c, http.MethodPut, config, owner, execution, http.StatusForbidden, "fresh_code_needs_second_factor")
	wantRefusal(t, c, http.MethodPut, anna+"/role", owner, map[string]string{"role": "owner"}, http.StatusForbidden, "fresh_code_needs_second_factor")
	key, recovery := setUpFactor(t, c, owner, ownerPassword)

	refuse := func(method, path string, body any, code string, status int, want string) {
		t.Helper()
		got, data := c.callWithCode(method, path, owner, code, body)
		var answer struct{ Code string }
		_ = json.Unmarshal(data, &answer)
		if got != status || answer.Code != want {
			t.Fatalf("%s %s = %d %s, want %d %s", method, path, got, data, status, want)
		}
	}
	// The code of the step after now works once; the store is told that it was
	// not used yet, so that the test need not wait half a minute per action.
	accept := func(method, path string, body any, status int) {
		t.Helper()
		refuse(method, path, body, "", http.StatusForbidden, "fresh_code_required")
		refuse(method, path, body, recovery[0], http.StatusForbidden, "second_factor_invalid")
		s.forgetUsedCodes(t)
		code := totp(t, key, 0)
		if got, data := c.callWithCode(method, path, owner, code, body); got != status {
			t.Fatalf("%s %s with a code = %d %s, want %d", method, path, got, data, status)
		}
	}
	unchanged := active().Revision.Revision
	refuse(http.MethodPut, config, execution, "", http.StatusForbidden, "fresh_code_required")
	refuse(http.MethodPut, config, execution, totp(t, key, 40), http.StatusForbidden, "second_factor_invalid")
	refuse(http.MethodPut, config, execution, "abc", http.StatusForbidden, "second_factor_invalid")
	if now := active().Revision.Revision; now != unchanged {
		t.Fatalf("a refused change published revision %d", now)
	}

	accept(http.MethodPut, config, execution, http.StatusCreated)
	wide := active().Revision.Revision
	// The code that was just used does not make the next change.
	network := publish(func(ssh, _ map[string]any) { ssh["allowedCIDRs"] = []string{"10.0.0.0/8"}; ssh["allowPrivate"] = true })
	refuse(http.MethodPut, config, network, totp(t, key, 0), http.StatusForbidden, "second_factor_invalid")
	accept(http.MethodPut, config, network, http.StatusCreated)
	accept(http.MethodPut, config, publish(func(_, operations map[string]any) {
		operations["allowedPrograms"] = []string{"uptime", "df"}
	}), http.StatusCreated)

	// Narrower needs none; going back to what was allowed does.
	c.mustJSON(http.MethodPut, config, owner, publish(func(_, operations map[string]any) { operations["enabled"] = false }), http.StatusCreated, nil)
	accept(http.MethodPost, config+"/rollback", map[string]any{"expectedRevision": active().Revision.Revision, "targetRevision": wide}, http.StatusCreated)

	c.mustJSON(http.MethodPut, anna+"/role", owner, map[string]string{"role": "operator"}, http.StatusOK, nil)
	accept(http.MethodPut, anna+"/role", map[string]string{"role": "owner"}, http.StatusOK)

	// Removing the second factor of another owner.
	_, data := c.call(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "anna", "password": ownerPassword})
	var session struct{ Token string }
	if err := json.Unmarshal(data, &session); err != nil || session.Token == "" {
		t.Fatalf("anna signs in: %s", data)
	}
	c.mustJSON(http.MethodDelete, anna+"/second-factor", owner, nil, http.StatusNotFound, nil)
	setUpFactor(t, c, session.Token, ownerPassword)
	accept(http.MethodDelete, anna+"/second-factor", nil, http.StatusNoContent)
	if s.me(session.Token) != http.StatusUnauthorized {
		t.Error("the sessions of the other owner must end")
	}

	// An API token never gets as far as a code.
	var created struct{ Token string }
	c.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]string{"name": "script", "role": "operator"}, http.StatusCreated, &created)
	s.forgetUsedCodes(t)
	if status, body := c.callWithCode(http.MethodPut, anna+"/role", created.Token, totp(t, key, 0), map[string]string{"role": "owner"}); status != http.StatusForbidden || !strings.Contains(string(body), "permission_denied") {
		t.Errorf("an API token with a code = %d %s", status, body)
	}

	// Too many wrong codes stop them here as at sign-in, and say for how long.
	loopback := publish(func(ssh, _ map[string]any) { ssh["allowLoopback"] = true })
	for range domain.MaxWrongCodes {
		_, _ = c.callWithCode(http.MethodPut, config, owner, totp(t, key, 40), loopback)
	}
	refuse(http.MethodPut, config, loopback, totp(t, key, 0), http.StatusTooManyRequests, "second_factor_locked")
	for _, secret := range append(recovery, key) {
		if strings.Contains(log.String(), secret) {
			t.Error("a secret is in the log")
		}
	}
}

// forgetUsedCodes makes the code of this half minute usable again, so that a
// test need not wait for the next one.
func (s *sessionServer) forgetUsedCodes(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite", s.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(context.Background(), `PRAGMA busy_timeout = 5000; UPDATE second_factors SET last_step = 0`); err != nil {
		t.Fatal(err)
	}
}

// A held run of a server with one owner, over HTTP: confirmed with a fresh code,
// and recorded as that and not as an approval (ADR-123 §6).
func TestTheOnlyOwnerConfirmsARun(t *testing.T) {
	s := startSessionServerWith(t, newDBPath(t), func(cfg *bootconfig.Config) {
		cfg.RunApproval = domain.RunApprovalPolicy{Programs: []string{"uptime"}, TTL: time.Hour}
	})
	c := s.client
	owner, _ := s.login(ownerPassword)
	key, _ := setUpFactor(t, c, owner, ownerPassword)
	withCode := func(method, path string, body any) (int, []byte) {
		t.Helper()
		s.forgetUsedCodes(t)
		return c.callWithCode(method, path, owner, totp(t, key, 0), body)
	}

	var active struct {
		Revision struct {
			Revision uint64
			Config   map[string]any
		}
	}
	c.mustJSON(http.MethodGet, "/api/v1/runtime-config", owner, nil, http.StatusOK, &active)
	operations := active.Revision.Config["operations"].(map[string]any)
	operations["enabled"], operations["allowedPrograms"] = true, []string{"uptime"}
	ssh := active.Revision.Config["ssh"].(map[string]any)
	ssh["allowedPorts"], ssh["allowedCIDRs"] = []int{22}, []string{"192.0.2.0/24"}
	if status, data := withCode(http.MethodPut, "/api/v1/runtime-config", map[string]any{"expectedRevision": active.Revision.Revision, "config": active.Revision.Config}); status != http.StatusCreated {
		t.Fatalf("turning execution on = %d %s", status, data)
	}
	var secret struct {
		ID      string
		Version int
	}
	c.mustJSON(http.MethodPost, "/api/v1/secrets", owner, map[string]string{"name": "key", "purpose": "ssh-credential", "value": matrixKey(t)}, http.StatusCreated, &secret)
	var profile struct{ ID string }
	var host struct{ Metadata struct{ ID string } }
	c.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", owner, map[string]any{"name": "web", "spec": map[string]any{"connectorKind": "ssh",
		"authenticationMethod": "private-key", "username": "deploy", "enabled": true, "credential": map[string]any{"id": secret.ID, "version": max(secret.Version, 1)}}}, http.StatusCreated, &profile)
	c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", owner, map[string]any{"name": "web-01", "spec": map[string]any{"presence": "Managed",
		"accessProfileId": profile.ID, "accessTarget": map[string]any{"endpoint": "192.0.2.10:22", "trust": []string{"SHA256:test"}}}}, http.StatusCreated, &host)

	type operation struct {
		ID     string
		Status struct {
			State    string
			Approval struct{ Decision, Note string }
		}
	}
	var held operation
	c.mustJSON(http.MethodPost, "/api/v1/managed/operations", owner, map[string]any{"hostIds": []string{host.Metadata.ID},
		"task": resource.ExecTask([]string{"uptime"}, false, 30), "concurrency": 1}, http.StatusAccepted, &held)
	if held.Status.State != "PendingApproval" {
		t.Fatalf("the run is not held: %+v", held)
	}
	path := "/api/v1/managed/operations/" + held.ID
	wantRefusal(t, c, http.MethodPost, path+"/approve", owner, nil, http.StatusForbidden, "fresh_code_required")
	if status, data := c.callWithCode(http.MethodPost, path+"/approve", owner, totp(t, key, 40), nil); status != http.StatusForbidden || !strings.Contains(string(data), "second_factor_invalid") {
		t.Fatalf("with a wrong code = %d %s", status, data)
	}
	c.mustJSON(http.MethodGet, path, owner, nil, http.StatusOK, &held)
	if held.Status.State != "PendingApproval" || held.Status.Approval.Decision != "" {
		t.Fatalf("a refused confirmation changed the run: %+v", held.Status)
	}
	if status, data := withCode(http.MethodPost, path+"/approve", nil); status != http.StatusOK {
		t.Fatalf("with a code = %d %s", status, data)
	}
	c.mustJSON(http.MethodGet, path, owner, nil, http.StatusOK, &held)
	if held.Status.Approval.Decision != "confirmed" || held.Status.Approval.Note != "confirmed by the only owner, who also asked for it" {
		t.Fatalf("recorded as %+v", held.Status.Approval)
	}
	_, events := c.call(http.MethodGet, "/api/v1/audit/events?limit=100", owner, nil)
	if !strings.Contains(string(events), "operation.confirmed") || strings.Contains(string(events), "operation.approved") {
		t.Fatalf("audit trail: %s", events)
	}
}
