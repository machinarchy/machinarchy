package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/jobs/joinforget"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

const sharedAgentToken = "shared-development-token-0123456789abcdef"

// agentJoinSetup is a server with the agent gateway on. Its profile is an
// access entry for agents; ssh is one for SSH.
type agentJoinSetup struct {
	joinSetup
	runtime *Runtime
	db      *sql.DB
	ssh     string
}

func newAgentJoinSetup(t *testing.T, engine bootconfig.DatabaseEngine) agentJoinSetup {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := testConfig("")
	cfg.Database = engineDatabase(t, engine)
	cfg.AgentGateway = bootconfig.AgentGatewayConfig{On: true, LeaseTTL: time.Minute, Heartbeat: 15 * time.Second, EnrollmentToken: sharedAgentToken}
	runtime, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	server, err := runtime.NewAPIServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	c := apiClient{t: t, handler: server.Handler(), calls: new(int)}
	owner := login(c, "admin", "session-owner-secret-phrase")
	driver, source := "sqlite", cfg.Database.Path
	if engine == bootconfig.Postgres {
		driver, source = "pgx", cfg.Database.URL
	}
	db, err := sql.Open(driver, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var agents struct {
		ID string `json:"id"`
	}
	c.mustJSON(http.MethodPost, "/api/v1/managed/access-profiles", owner, map[string]any{"name": "agents",
		"spec": map[string]any{"connectorKind": "agent", "enabled": true}}, http.StatusCreated, &agents)
	return agentJoinSetup{joinSetup: joinSetup{c: c, owner: owner, profile: agents.ID, cfg: &cfg}, runtime: runtime, db: db,
		ssh: generatedProfile(c, owner, "deploy")}
}

func agentKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// register sends what an agent of today sends when it joins.
func (s agentJoinSetup) register(key ed25519.PrivateKey, token, hostname, requestID string) *agentv1.RegisterResponse {
	s.c.t.Helper()
	answer, err := s.tryRegister(key, token, hostname, requestID)
	if err != nil {
		s.c.t.Fatal(err)
	}
	return answer
}

func (s agentJoinSetup) tryRegister(key ed25519.PrivateKey, token, hostname, requestID string) (*agentv1.RegisterResponse, error) {
	raw, err := agentv1.Seal(key, agentv1.KindRegisterRequest, &agentv1.RegisterRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: fmt.Sprintf("%s-%x", requestID, key.Public().(ed25519.PublicKey)[:6]), EnrollmentToken: token, AgentPublicKey: key.Public().(ed25519.PublicKey), Hostname: hostname,
		AgentVersion: "0.16.0", OS: "linux", Architecture: "amd64", Capabilities: []string{agentv1.CapabilityRuntimeInfo}, SentAt: time.Now().UTC()})
	if err != nil {
		return nil, err
	}
	reply, err := s.runtime.agentGateway.Register(context.Background(), raw, agentgateway.ClientCert{Address: "198.51.100.7"}, nil)
	if err != nil || reply == nil {
		return nil, fmt.Errorf("no answer: %w", err)
	}
	var response agentv1.RegisterResponse
	err = agentv1.Open(s.runtime.agentGateway.ControllerPublicKey(), agentv1.KindRegisterResponse, reply, agentv1.MaxControlMessageBytes, &response)
	return &response, err
}

// written counts what a registration can leave behind.
func (s agentJoinSetup) written() string {
	s.c.t.Helper()
	var counts []string
	for _, table := range []string{"managed_hosts", "join_hosts", "agents", "agent_host_bindings", "audit_events"} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			s.c.t.Fatal(err)
		}
		counts = append(counts, fmt.Sprintf("%s %d", table, n))
	}
	return strings.Join(counts, ", ")
}

func (s agentJoinSetup) exec(query string) {
	s.c.t.Helper()
	if _, err := s.db.Exec(query); err != nil {
		s.c.t.Fatal(err)
	}
}

// Two agents with one token are two hosts, which are what the token says.
func TestAgentsJoinWithOneToken(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		web := s.token("web", nil)
		if web.Username != "" || web.PublicKey != "" || !strings.HasPrefix(web.Token, "maj_") {
			t.Fatalf("token = %+v", web)
		}
		first := s.register(agentKey(t), web.Token, "Web-01.", "r1")
		second := s.register(agentKey(t), web.Token, "web-01", "r1")
		if first.Error != nil || second.Error != nil || first.HostID == second.HostID || first.AgentID == second.AgentID {
			t.Fatalf("joins = %+v, %+v", first, second)
		}
		hosts := s.hosts()
		if len(hosts) != 2 || hosts["web-01"].Metadata.ID != first.HostID {
			t.Fatalf("hosts = %+v", hosts)
		}
		for name, host := range hosts {
			if host.Metadata.EnvironmentID != web.EnvironmentID || len(host.Metadata.Labels) != 1 || host.Metadata.Labels["tier"] != "web" ||
				host.Spec.AccessProfileID != s.profile || host.Spec.AccessTarget.Endpoint != "" {
				t.Errorf("%s = %+v", name, host)
			}
			if name != "web-01" && (host.Metadata.ID != second.HostID || !strings.HasPrefix(name, "web-01-") || len(name) != len("web-01-")+4) {
				t.Errorf("the second host is %s %+v", name, host)
			}
		}
		if in, refused := s.tokenState(web.ID); in != 2 || refused != 0 {
			t.Errorf("token = %d hosts, %d refused", in, refused)
		}

		// The audit trail names the token and the host, never the secret.
		status, raw := s.c.call(http.MethodGet, "/api/v1/audit/events?limit=500", s.owner, nil)
		if status != http.StatusOK || strings.Contains(string(raw), web.Token) || strings.Contains(string(raw), resource.HashEnrollmentToken(web.Token)) {
			t.Errorf("the audit trail holds the secret or cannot be read: %d", status)
		}
		var events []struct {
			TargetID string            `json:"targetId"`
			Source   string            `json:"source"`
			Details  map[string]string `json:"details"`
		}
		s.c.mustJSON(http.MethodGet, "/api/v1/audit/events?action=resource_host.joined", s.owner, nil, http.StatusOK, &events)
		if len(events) != 2 {
			t.Fatalf("joined events = %+v", events)
		}
		for _, event := range events {
			joined := first
			if event.TargetID == second.HostID {
				joined = second
			}
			if event.TargetID != joined.HostID || event.Details["token_id"] != web.ID || event.Details["token_name"] != "web" ||
				event.Details["agent_id"] != joined.AgentID || event.Source != "join" {
				t.Errorf("event = %+v", event)
			}
		}
		s.c.mustJSON(http.MethodGet, "/api/v1/audit/events?action=agent.registered", s.owner, nil, http.StatusOK, &events)
		if len(events) != 2 || events[0].Details["enrollment"] != "join_token" || events[0].Details["token_id"] != web.ID || events[0].Details["host_id"] == "" {
			t.Errorf("registered events = %+v", events)
		}
	})
}

// Every refusal is the answer for a wrong token, and it writes nothing.
func TestAgentJoinRefusals(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		full := s.token("full", map[string]any{"maxHosts": 1})
		if got := s.register(agentKey(t), full.Token, "one", "r1"); got.Error != nil {
			t.Fatalf("join = %+v", got.Error)
		}
		revoked := s.token("revoked", nil)
		s.c.mustJSON(http.MethodDelete, "/api/v1/agents/join-tokens/"+revoked.ID, s.owner, nil, http.StatusNoContent, nil)
		over := s.token("over", nil)
		s.exec(fmt.Sprintf(`UPDATE join_tokens SET expires_at = '%s' WHERE id = '%s'`,
			time.Now().Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000000000Z07:00"), over.ID))
		var staging struct {
			ID int `json:"id"`
		}
		s.c.mustJSON(http.MethodPost, "/api/v1/environments", s.owner, map[string]any{"name": "staging"}, http.StatusCreated, &staging)
		protected := s.token("protected", map[string]any{"environmentId": staging.ID})
		s.c.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/environments/%d", staging.ID), s.owner,
			map[string]any{"name": "staging", "protected": true}, http.StatusOK, nil)
		ssh := s.token("ssh", map[string]any{"accessProfileId": s.ssh})
		badName := s.token("bad-name", nil)
		demoted := s.token("demoted", nil)

		before := s.written()
		refused := func(name, token, hostname string) {
			t.Helper()
			got := s.register(agentKey(t), token, hostname, "r1")
			if got.Error == nil || got.Error.Code != agentv1.ErrorEnrollmentRejected || got.Error.Retryable || got.AgentID != "" || got.HostID != "" || got.Lease != nil {
				t.Errorf("%s: answer = %+v, want the one for a wrong token", name, got)
			}
			if after := s.written(); after != before {
				t.Errorf("%s: written\n%s, was\n%s", name, after, before)
			}
		}
		refused("wrong", "maj_"+strings.Repeat("x", 43), "n")
		for name, token := range map[string]joinTokenAnswer{"full": full, "revoked": revoked, "over": over, "protected": protected, "ssh": ssh} {
			refused(name, token.Token, "n")
			if _, count := s.tokenState(token.ID); count != 1 {
				t.Errorf("the token %s counts %d refusals, want 1", name, count)
			}
		}
		refused("a bad name", badName.Token, "a b;c")

		// A token of an agent entry brings in no server over SSH.
		key, _ := hostKey(t)
		wrong := s.join("203.0.113.1", "", map[string]any{"token": "maj_unknown", "name": "n", "hostKeys": []string{key}})
		crossed := s.join("203.0.113.2", "", map[string]any{"token": badName.Token, "name": "n", "hostKeys": []string{key}})
		if crossed.status != http.StatusUnauthorized || crossed.body != wrong.body {
			t.Errorf("an agent token over SSH = %d %s, want %s", crossed.status, crossed.body, wrong.body)
		}
		if after := s.written(); after != before {
			t.Errorf("an agent token over SSH wrote\n%s, was\n%s", after, before)
		}

		// An entry that is changed to agents does not turn its SSH tokens over.
		s.c.mustJSON(http.MethodPut, "/api/v1/managed/access-profiles/"+s.ssh, s.owner, map[string]any{"expectedRevision": 1,
			"spec": map[string]any{"connectorKind": "agent", "enabled": true}}, http.StatusCreated, nil)
		before = s.written()
		refused("ssh, entry changed", ssh.Token, "n")

		s.exec(`UPDATE workspace_memberships SET role = 'operator'`)
		refused("demoted", demoted.Token, "n")
	})
}

// A limit holds when agents join at the same moment.
func TestAgentsJoinAtOnce(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		for round := range 3 {
			token := s.token(fmt.Sprintf("web%d", round), map[string]any{"maxHosts": 1})
			many := s.token(fmt.Sprintf("many%d", round), map[string]any{"maxHosts": 5})
			type try struct {
				token string
				key   ed25519.PrivateKey
			}
			tries := []try{{token.Token, agentKey(t)}, {token.Token, agentKey(t)}}
			for range 10 {
				tries = append(tries, try{many.Token, agentKey(t)})
			}
			answers, errs := make([]*agentv1.RegisterResponse, len(tries)), make([]error, len(tries))
			var group sync.WaitGroup
			for i, try := range tries {
				group.Go(func() { answers[i], errs[i] = s.tryRegister(try.key, try.token, "web", "r1") })
			}
			group.Wait()
			in := map[string]int{}
			for i, answer := range answers {
				switch {
				case errs[i] != nil:
					t.Fatal(errs[i])
				case answer.Error == nil:
					in[tries[i].token]++
				case answer.Error.Code != agentv1.ErrorEnrollmentRejected:
					t.Errorf("answer = %+v", answer.Error)
				}
			}
			for made, want := range map[*joinTokenAnswer]int{&token: 1, &many: 5} {
				if hosts, _ := s.tokenState(made.ID); in[made.Token] != want || hosts != want {
					t.Errorf("round %d: %s let %d in and has %d hosts, want %d", round, made.Name, in[made.Token], hosts, want)
				}
			}
		}
	})
}

// An agent whose answer was lost gets its own host, also when it fills the
// token and when it asks with a new request.
func TestAgentJoinsAgainAfterALostAnswer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		web := s.token("web", map[string]any{"maxHosts": 1})
		key := agentKey(t)
		first := s.register(key, web.Token, "web-01", "r1")
		if first.Error != nil {
			t.Fatalf("join = %+v", first.Error)
		}
		for _, request := range []string{"r1", "r2"} {
			again := s.register(key, web.Token, "web-01", request)
			if again.Error != nil || again.HostID != first.HostID || again.AgentID != first.AgentID {
				t.Errorf("%s: again = %+v, want host %s", request, again, first.HostID)
			}
		}
		if hosts := s.hosts(); len(hosts) != 1 {
			t.Errorf("hosts = %v", hosts)
		}
		if in, refused := s.tokenState(web.ID); in != 1 || refused != 0 {
			t.Errorf("token = %d hosts, %d refused", in, refused)
		}

		// The retry is answered also when the token has ended since; a new
		// request with it is not.
		s.c.mustJSON(http.MethodDelete, "/api/v1/agents/join-tokens/"+web.ID, s.owner, nil, http.StatusNoContent, nil)
		if again := s.register(key, web.Token, "web-01", "r2"); again.Error != nil || again.HostID != first.HostID {
			t.Errorf("the same request after the end = %+v", again)
		}
		if again := s.register(key, web.Token, "web-01", "r3"); again.Error == nil {
			t.Error("a revoked token let an agent register anew")
		}

		// A host never moves to another token.
		other := s.token("other", nil)
		if got := s.register(key, other.Token, "web-01", "r4"); got.Error == nil || got.Error.Code != agentv1.ErrorEnrollmentRejected {
			t.Errorf("the agent of a host with another token = %+v", got)
		}
		if host := s.hosts()["web-01"]; host.Metadata.ID != first.HostID || host.Metadata.Labels["tier"] != "web" || len(s.hosts()) != 1 {
			t.Errorf("hosts = %+v", s.hosts())
		}
	})
}

// The host, the agent, its binding and the audit events come together or not
// at all.
func TestAgentJoinIsOneTransaction(t *testing.T) {
	for _, table := range []string{"join_hosts", "agents", "agent_host_bindings"} {
		t.Run(table, func(t *testing.T) {
			s := newAgentJoinSetup(t, bootconfig.SQLite)
			web := s.token("web", nil)
			before := s.written()
			s.exec(`CREATE TRIGGER broken BEFORE INSERT ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'broken'); END`)
			key := agentKey(t)
			if got := s.register(key, web.Token, "web-01", "r1"); got.Error == nil || got.Error.Code != agentv1.ErrorUnavailable || !got.Error.Retryable {
				t.Fatalf("join on a broken database = %+v", got)
			}
			if after := s.written(); after != before {
				t.Errorf("left behind: %s, was %s", after, before)
			}
			s.exec(`DROP TRIGGER broken`)
			if got := s.register(key, web.Token, "web-01", "r1"); got.Error != nil || len(s.hosts()) != 1 {
				t.Errorf("the next try = %+v", got)
			}
		})
	}
}

// Tokens for one host and the shared token of development do what they did.
func TestOtherEnrolmentsStayAsTheyWere(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		var host joinedHost
		s.c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", s.owner, map[string]any{"name": "db-01",
			"spec": map[string]any{"accessProfileId": s.profile}}, http.StatusCreated, &host)
		var issued struct {
			Token string `json:"token"`
		}
		s.c.mustJSON(http.MethodPost, "/api/v1/agents/enrollment-tokens", s.owner, map[string]any{"hostId": host.Metadata.ID}, http.StatusCreated, &issued)
		key := agentKey(t)
		if got := s.register(key, issued.Token, "db-01", "r1"); got.Error != nil || got.HostID != host.Metadata.ID {
			t.Fatalf("one-time token = %+v", got)
		}
		if got := s.register(agentKey(t), issued.Token, "db-01", "r1"); got.Error == nil {
			t.Error("a one-time token let a second agent in")
		}
		if got := s.register(agentKey(t), sharedAgentToken, "dev", "r1"); got.Error != nil || got.HostID != got.AgentID {
			t.Errorf("shared token = %+v, want an agent without a host", got)
		}
		if hosts := s.hosts(); len(hosts) != 1 {
			t.Errorf("hosts = %v", hosts)
		}
		// A join token does not take a host that came another way.
		if got := s.register(key, s.token("web", nil).Token, "db-01", "r2"); got.Error == nil || len(s.hosts()) != 1 {
			t.Errorf("the agent of db-01 with a join token = %+v, hosts %v", got, s.hosts())
		}
	})
}

// An identity ends with its host (ADR-134 §5), and its place is free again.
func TestAJoinedAgentEndsWithItsHost(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		web := s.token("web", map[string]any{"maxHosts": 1})
		key := agentKey(t)
		joined := s.register(key, web.Token, "web-01", "r1")
		s.c.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v1/managed/hosts/%s?revision=%d", joined.HostID, s.hosts()["web-01"].Metadata.Revision),
			s.owner, nil, http.StatusNoContent, nil)
		if got := s.register(key, web.Token, "web-01", "r2"); got.Error == nil || got.Error.Code != agentv1.ErrorEnrollmentRejected {
			t.Errorf("the key of a removed host = %+v", got)
		}
		if got := s.register(agentKey(t), web.Token, "web-01", "r1"); got.Error != nil || s.hosts()["web-01"].Metadata.ID != got.HostID {
			t.Errorf("a new machine in the free place = %+v", got)
		}
	})
}

// --forget-after removes the host of an agent that stays away, and only while
// other agents come in: else the gateway may be what is down.
func TestForgetAgentsThatAreGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s := newAgentJoinSetup(t, engine)
		token := s.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		gone, stays := agentKey(t), agentKey(t)
		for name, key := range map[string]ed25519.PrivateKey{"gone": gone, "stays": stays} {
			if got := s.register(key, token.Token, name, "r1"); got.Error != nil {
				t.Fatalf("%s = %+v", name, got.Error)
			}
		}
		checker, err := s.runtime.newAccessChecker()
		if err != nil {
			t.Fatal(err)
		}
		job, err := joinforget.New(joinforget.Stores{Joined: s.runtime.stores.Agents, Hosts: s.runtime.stores.ResourceHosts,
			InOneStep: s.runtime.stores.InOneStep}, checker, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		pass := func(times int) {
			t.Helper()
			for range times {
				now = now.Add(tick)
				if err := job.At(context.Background(), now); err != nil {
					t.Fatal(err)
				}
			}
		}
		lease := func(name string, ends time.Duration) {
			s.exec(fmt.Sprintf(`UPDATE agents SET lease_expires_at = '%s' WHERE hostname = '%s'`,
				time.Now().Add(ends).UTC().Format("2006-01-02T15:04:05.000000000Z07:00"), name))
		}
		names := func() []string {
			var names []string
			for name := range s.hosts() {
				names = append(names, name)
			}
			slices.Sort(names)
			return names
		}
		lease("gone", -time.Hour)
		lease("stays", -time.Hour)
		pass(12) // no agent comes in at all
		if got := names(); !slices.Equal(got, []string{"gone", "stays"}) {
			t.Fatalf("while no agent comes in: hosts = %v", got)
		}
		lease("stays", time.Hour)
		// Until the agents had time to come back after a start, nothing counts.
		job.WaitForAgents(now.Add(4*tick + time.Second))
		pass(4)
		pass(3)
		if got := names(); !slices.Equal(got, []string{"gone", "stays"}) {
			t.Fatalf("too early: hosts = %v", got)
		}
		pass(1)
		if got := names(); !slices.Equal(got, []string{"stays"}) {
			t.Fatalf("hosts = %v, want only the one whose agent is there", got)
		}
		if got := s.register(gone, token.Token, "gone", "r2"); got.Error == nil {
			t.Error("the identity of a forgotten host is still good")
		}
	})
}
