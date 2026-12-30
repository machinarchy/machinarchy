package bench

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
	grpctransport "github.com/machinarchy/machinarchy/internal/transport/grpc"
)

// TestAgentFleetStatusLoad measures what the status of a large fleet of agent
// hosts costs the database, and what happens to it when the server restarts
// (docs/operator/observability.md). The server is the real program; the agents
// are simulated: they renew, hold their command stream and retry as the agent
// does. It needs MACHINARCHY_BENCH_AGENTS (how many), MACHINARCHY_BENCH_SERVER
// (the server binary) and MACHINARCHY_TEST_POSTGRES_URL, a disposable server
// with pg_stat_statements loaded. It takes about twenty minutes, or six and a
// half a restart with MACHINARCHY_BENCH_RESTARTS, which measures nothing else:
//
//	MACHINARCHY_BENCH_AGENTS=2000 MACHINARCHY_BENCH_SERVER=/tmp/machinarchy \
//	  go test -run AgentFleetStatusLoad -v -timeout 30m ./test/bench/
func TestAgentFleetStatusLoad(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("MACHINARCHY_BENCH_AGENTS"))
	binary, base := os.Getenv("MACHINARCHY_BENCH_SERVER"), os.Getenv("MACHINARCHY_TEST_POSTGRES_URL")
	if n <= 0 || binary == "" || base == "" {
		t.Skip("set MACHINARCHY_BENCH_AGENTS, MACHINARCHY_BENCH_SERVER and MACHINARCHY_TEST_POSTGRES_URL")
	}
	const encryption = "fleet-benchmark-secret-long-enough-for-keys"
	cfg := postgresConfig(t, base, encryption)
	began := time.Now()
	fleet := seedAgents(t, cfg, n)
	t.Logf("seeded %d agent hosts in %s", n, time.Since(began).Round(time.Second))

	db, err := sql.Open("pgx", cfg.PostgresURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(2)
	if _, err := db.Exec(`CREATE EXTENSION IF NOT EXISTS pg_stat_statements SCHEMA public`); err != nil {
		t.Fatal(err)
	}

	server := newBenchServer(t, binary, cfg.PostgresURL, encryption)
	server.start(t)
	for _, a := range fleet {
		a.controller = server.controller
		a.run(t.Context(), server.grpc)
	}
	count := func(reason string) int {
		var c int
		if err := db.QueryRow(`/* bench_probe */ SELECT count(*) FROM managed_hosts WHERE conditions LIKE $1`,
			`%"`+reason+`"%`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	wait := func(what string, within time.Duration, done func() bool) time.Duration {
		began := time.Now()
		for !done() {
			if time.Since(began) > within {
				t.Fatalf("%s: not after %s (%d connected, %d gone)", what, within, count("AgentConnected"), count("AgentDisconnected"))
			}
			time.Sleep(time.Second)
		}
		return time.Since(began)
	}
	t.Logf("all hosts ready after %s", wait("all ready", 10*time.Minute, func() bool { return count("AgentConnected") == n }).Round(time.Second))
	time.Sleep(time.Minute) // the checks of the first round settle

	reset := func() {
		if _, err := db.Exec(`SELECT public.pg_stat_statements_reset()`); err != nil {
			t.Fatal(err)
		}
	}
	report := func(phase string, over time.Duration) {
		var calls int64
		var ms float64
		const own = ` WHERE query NOT LIKE '%pg_stat%' AND query NOT LIKE '%bench_probe%'`
		if err := db.QueryRow(`/* bench_probe */ SELECT coalesce(sum(calls), 0), coalesce(sum(total_exec_time), 0) FROM public.pg_stat_statements`+own).Scan(&calls, &ms); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d statements (%.0f/s), %.1f s of execution (%.1f%% of one core) over %s", phase, calls,
			float64(calls)/over.Seconds(), ms/1000, ms/10/over.Seconds(), over.Round(time.Second))
		rows, err := db.Query(`/* bench_probe */ SELECT calls, total_exec_time, query FROM public.pg_stat_statements` + own + ` ORDER BY total_exec_time DESC LIMIT 6`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var query string
			if err := rows.Scan(&calls, &ms, &query); err != nil {
				t.Fatal(err)
			}
			query = strings.Join(strings.Fields(query), " ")
			t.Logf("    %8d × %8.0f ms  %.150s", calls, ms, query)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}

	restart := func() {
		server.stop(t)
		time.Sleep(90 * time.Second)
		reset()
		began := time.Now()
		restarted.Store(began.UnixNano())
		ready := server.start(t)
		goneMost, back := 0, time.Duration(0)
		for time.Since(began) < 5*time.Minute {
			goneMost = max(goneMost, count("AgentDisconnected"))
			if back == 0 && count("AgentConnected") == n && fleetRenewedSince(fleet, began) {
				back = time.Since(began)
			}
			time.Sleep(time.Second)
		}
		report("the five minutes after a restart", time.Since(began))
		var last int64
		for _, a := range fleet {
			last = max(last, a.firstAfter.Load())
		}
		t.Logf("restart: the last agent renewed first %s after the server was started", time.Duration(last).Round(time.Second))
		// back is first looked at when the server is ready to be asked; 0 says
		// that not every host was ready at once within the five minutes.
		t.Logf("restart: ready after %s, every host ready within %s, most hosts called gone at once %d",
			ready.Round(100*time.Millisecond), back.Round(time.Second), goneMost)
		if goneMost != 0 {
			t.Errorf("%d hosts were called gone after the restart", goneMost)
		}
	}
	// MACHINARCHY_BENCH_RESTARTS measures that many restarts and nothing else.
	if restarts, _ := strconv.Atoi(os.Getenv("MACHINARCHY_BENCH_RESTARTS")); restarts > 0 {
		for range restarts {
			restart()
			wait("all ready again", 10*time.Minute, func() bool { return count("AgentConnected") == n })
		}
		return
	}

	reset()
	time.Sleep(3 * time.Minute)
	report("steady", 3*time.Minute)
	t.Logf("command streams held: %d", streaming.Load())
	if int(streaming.Load()) != n {
		t.Errorf("%d of %d agents hold their command stream", streaming.Load(), n)
	}

	// A restart: the server is away for longer than a lease.
	restart()

	// Every agent goes at once.
	reset()
	began = time.Now()
	for _, a := range fleet {
		a.quiet.Store(true)
	}
	first := wait("the first host gone", 10*time.Minute, func() bool { return count("AgentDisconnected") > 0 })
	wait("all gone", 20*time.Minute, func() bool { return count("AgentDisconnected") == n })
	t.Logf("all agents gone: the first host said so after %s, the last after %s", first.Round(time.Second), time.Since(began).Round(time.Second))
	report("all agents gone", time.Since(began))
}

// streaming counts the command streams that are open.
var streaming atomic.Int64

// restarted is when the server was last started again, in Unix nanoseconds.
var restarted atomic.Int64

type benchAgent struct {
	key        ed25519.PrivateKey
	id         string
	lease      atomic.Pointer[string]
	renewed    atomic.Int64 // unix nanoseconds of the last renewal
	quiet      atomic.Bool
	firstAfter atomic.Int64 // how long after restarted it renewed first
	controller ed25519.PublicKey
	sequence   atomic.Int64
}

// seedAgents creates n agent hosts and joins an agent to each, through the
// stores, as the gateway records them.
func seedAgents(t *testing.T, cfg store.Config, n int) []*benchAgent {
	t.Helper()
	ctx := context.Background()
	stores, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	user, err := stores.Users.CreateUser(ctx, "admin", "owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Users.UpdateWorkspaceMemberRole(ctx, user.WorkspaceID, user.ID, domain.RoleOwner, 0); err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: user.ID, WorkspaceID: user.WorkspaceID, Role: domain.RoleOwner}
	secretService, err := secrets.New(stores.Secrets, &secrets.LocalProvider{KeyID: "k1", Key: make([]byte, 32)}, allowResolution{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := service.NewManagedResourceService(service.ManagedResourceDeps{Hosts: stores.ResourceHosts, Profiles: stores.ResourceProfiles,
		Operations: stores.Operations, ExecutionPolicy: func() domain.ExecutionPolicy { return domain.ExecutionPolicy{} }, Secrets: secretService,
		Environments: stores.Environments, HostChecker: fakeChecker{}})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := app.CreateAccessProfile(ctx, owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	creations := make([]service.HostCreate, n)
	for i := range creations {
		creations[i] = service.HostCreate{Name: fmt.Sprintf("agent-%05d", i),
			Spec: resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID, ProfileRevision: 1}}
	}
	fleet := make([]*benchAgent, 0, n)
	for from := 0; from < n; from += service.MaxHostBatch {
		batch := creations[from:min(from+service.MaxHostBatch, n)]
		if res, err := app.CreateHostsBatch(ctx, owner, batch, false); err != nil || res.Created != len(batch) {
			t.Fatalf("create the hosts: %v", err)
		}
	}
	hosts, err := hostIDs(ctx, cfg.PostgresURL)
	if err != nil || len(hosts) != n {
		t.Fatalf("read the hosts: %d, %v", len(hosts), err)
	}
	for i, host := range hosts {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		token := fmt.Sprintf("bench-token-%05d-%s", i, host)
		if err := stores.Agents.CreateEnrollmentToken(ctx, resource.EnrollmentToken{ID: fmt.Sprintf("enr-%05d", i), HostID: host,
			Hash: resource.HashEnrollmentToken(token), CreatedBy: user.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		a := &benchAgent{key: key, id: fmt.Sprintf("agent-%024x", i)}
		lease := "lease-seed"
		a.lease.Store(&lease)
		if _, err := stores.Agents.RegisterAgent(ctx, resource.Agent{ID: a.id, Hostname: host, AgentVersion: "0.14.0", OS: "linux",
			Architecture: "amd64", Capabilities: []string{agentv1.CapabilityRuntimeInfo}, PublicKey: key.Public().(ed25519.PublicKey),
			LeaseID: lease, LeaseExpiresAt: now.Add(10 * time.Minute), RegisteredAt: now, LastSeenAt: now},
			fmt.Sprintf("seed-%05d", i), resource.Enrollment{TokenHash: resource.HashEnrollmentToken(token), Hostname: host}); err != nil {
			t.Fatal(err)
		}
		fleet = append(fleet, a)
	}
	return fleet
}

func hostIDs(ctx context.Context, url string) ([]string, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT id FROM managed_hosts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func fleetRenewedSince(fleet []*benchAgent, since time.Time) bool {
	for _, a := range fleet {
		if a.renewed.Load() < since.UnixNano() {
			return false
		}
	}
	return true
}

func (a *benchAgent) request() *agentv1.RenewRequest {
	return &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion, AgentID: a.id, LeaseID: *a.lease.Load(),
		RequestID: fmt.Sprintf("%s-%d-%d", a.id, time.Now().UnixNano(), a.sequence.Add(1)), AgentVersion: "0.14.0", SentAt: time.Now().UTC()}
}

// run renews every heartbeat and keeps a command stream open, with the backoff
// of the agent, until the context ends.
func (a *benchAgent) run(ctx context.Context, address string) {
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()),
		// As the agent connects (machinarchy-agent, internal/transport): the
		// library alone would wait up to two minutes between attempts.
		grpc.WithConnectParams(grpc.ConnectParams{Backoff: backoff.Config{BaseDelay: time.Second, Multiplier: 1.6,
			Jitter: 0.2, MaxDelay: 15 * time.Second}, MinConnectTimeout: 20 * time.Second}),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 20 * time.Second, PermitWithoutStream: true}),
		grpc.WithDefaultCallOptions(grpctransport.Codec()))
	if err != nil {
		panic(err)
	}
	context.AfterFunc(ctx, func() { _ = conn.Close() })
	pause := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	retryIn := func(delay, ceiling time.Duration) (wait, next time.Duration) {
		return delay/2 + mathrand.N(delay/2+1), min(delay*2, ceiling) // #nosec G404 -- jitter
	}
	renew := func() bool {
		raw, err := agentv1.Seal(a.key, agentv1.KindRenewRequest, a.request())
		if err != nil {
			panic(err)
		}
		call, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		out := grpctransport.NewFrame(nil)
		if err := conn.Invoke(call, "/"+grpctransport.ServiceName+"/Renew", grpctransport.NewFrame(raw), out); err != nil {
			return false
		}
		var response agentv1.RenewResponse
		if err := agentv1.Open(a.controller, agentv1.KindRenewResponse, out.Bytes(), agentv1.MaxControlMessageBytes, &response); err != nil || response.Error != nil {
			return false
		}
		a.lease.Store(&response.Lease.LeaseID)
		now := time.Now().UnixNano()
		if since := restarted.Load(); a.renewed.Load() < since {
			a.firstAfter.Store(now - since)
		}
		a.renewed.Store(now)
		return true
	}
	go func() {
		if !pause(mathrand.N(15 * time.Second)) { // #nosec G404 -- spread
			return
		}
		delay := time.Second
		for ctx.Err() == nil {
			var wait time.Duration
			switch {
			case a.quiet.Load():
				wait = time.Second
			case renew():
				wait, delay = 15*time.Second, time.Second
			default:
				wait, delay = retryIn(delay, 15*time.Second)
			}
			if !pause(wait) {
				return
			}
		}
	}()
	go func() {
		delay := time.Second
		for ctx.Err() == nil {
			if !a.quiet.Load() && a.renewed.Load() > time.Now().Add(-time.Minute).UnixNano() {
				began := time.Now()
				a.stream(ctx, conn)
				if time.Since(began) >= 10*time.Second {
					delay = time.Second
				}
			}
			var wait time.Duration
			wait, delay = retryIn(delay, 10*time.Second)
			if !pause(wait) {
				return
			}
		}
	}()
}

// stream holds one command stream until it ends or the agent goes quiet.
func (a *benchAgent) stream(ctx context.Context, conn *grpc.ClientConn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, "/"+grpctransport.ServiceName+"/Commands")
	if err != nil {
		return
	}
	raw, err := agentv1.Seal(a.key, agentv1.KindRenewRequest, a.request())
	if err != nil {
		panic(err)
	}
	if err := stream.SendMsg(grpctransport.NewFrame(raw)); err != nil {
		return
	}
	go func() {
		for ctx.Err() == nil {
			if a.quiet.Load() {
				cancel()
				return
			}
			time.Sleep(time.Second)
		}
	}()
	streaming.Add(1)
	defer streaming.Add(-1)
	var err2 error
	for err2 == nil {
		err2 = stream.RecvMsg(grpctransport.NewFrame(nil))
	}
}

type benchServer struct {
	binary, grpc, ready, log string
	env                      []string
	controller               ed25519.PublicKey
	cmd                      *exec.Cmd
}

func newBenchServer(t *testing.T, binary, database, encryption string) *benchServer {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "signing.key")
	if err := os.WriteFile(key, []byte(base64.StdEncoding.EncodeToString(seed)), 0o600); err != nil {
		t.Fatal(err)
	}
	address := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		return l.Addr().String()
	}
	web, gateway := address(), address()
	return &benchServer{binary: binary, grpc: gateway, ready: "http://" + web + "/healthz/ready", log: filepath.Join(dir, "server.log"),
		controller: ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey),
		env: []string{"PATH=" + os.Getenv("PATH"),
			"MACHINARCHY_ENVIRONMENT=development",
			"MACHINARCHY_LOG_LEVEL=warn",
			"MACHINARCHY_LISTEN_ADDR=" + web,
			"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=" + gateway,
			"MACHINARCHY_AGENT_GATEWAY_ENABLED=true",
			"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS_PER_ADDRESS=9000",
			"MACHINARCHY_OPERATOR_TOKEN=bench-operator-token-0123456789abcdef",
			"MACHINARCHY_ENCRYPTION_SECRET=" + encryption,
			"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=bench-owner-secret-phrase",
			"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE=" + key,
			"MACHINARCHY_DATABASE_ENGINE=postgres",
			"MACHINARCHY_DATABASE_URL=" + database,
		}}
}

// start runs the server and returns how long it took to be ready.
func (s *benchServer) start(t *testing.T) time.Duration {
	t.Helper()
	out, err := os.OpenFile(s.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	s.cmd = exec.Command(s.binary) // #nosec G204 -- the server under test
	s.cmd.Env, s.cmd.Stdout, s.cmd.Stderr = s.env, out, out
	began := time.Now()
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cmd := s.cmd
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	for {
		response, err := http.Get(s.ready) // #nosec G107 -- the server under test
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return time.Since(began)
			}
		}
		if time.Since(began) > 10*time.Minute {
			raw, _ := os.ReadFile(s.log)
			t.Fatalf("the server is not ready:\n%.4000s", raw)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (s *benchServer) stop(t *testing.T) {
	t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = s.cmd.Wait()
}
