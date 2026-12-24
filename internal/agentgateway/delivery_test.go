package agentgateway_test

// The delivery contract (ADR-082 §1 and §7): the same guarantees through the
// gateway with every engine, over the real command store.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/broker"
	natsbroker "github.com/machinarchy/machinarchy/internal/broker/nats"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq/rabbitmqtest"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/delivery/brokered"
	"github.com/machinarchy/machinarchy/internal/delivery/database"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/postgres"
	"github.com/machinarchy/machinarchy/internal/store/resources"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

const contractToken = "contract-enrollment-token-0123456789ab"

var quiet = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

// installation is one database (and broker) that gateway replicas share.
type installation struct {
	t       *testing.T
	engine  string
	storage store.Config
	broker  func(t *testing.T) broker.Broker // nil: the database engine
	stores  *store.Stores                    // used by the test itself
	agents  int
	// task is what request dispatches; service.status when unset.
	task *resource.TaskSpec
	// secrets is the gateways' CommandSecrets; nil delivers none.
	secrets agentgateway.CommandSecrets
}

type replica struct {
	gateway *agentgateway.Gateway
	stores  *store.Stores
	rows    resource.AgentDeliveryRepository
}

// options of one replica's database engine.
type options struct {
	listen   bool
	backstop time.Duration
}

func (i *installation) open() *store.Stores {
	i.t.Helper()
	stores, err := store.Open(context.Background(), i.storage)
	if err != nil {
		i.t.Fatal(err)
	}
	i.t.Cleanup(func() { _ = stores.Close() })
	return stores
}

func sqliteInstallation(t *testing.T, engine string) *installation {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "delivery.db"))
	return &installation{t: t, engine: engine, storage: store.Config{Engine: store.EngineSQLite,
		SQLitePath: filepath.Join(dir, "delivery.db"), EncryptionSecret: "delivery-test-key-material-long-enough"}}
}

// engines returns a constructor for every delivery engine.
var engines = map[string]func(t *testing.T) *installation{
	"database/sqlite": func(t *testing.T) *installation { return sqliteInstallation(t, delivery.Database) },
	"database/postgres": func(t *testing.T) *installation {
		return &installation{t: t, engine: delivery.Database, storage: store.Config{Engine: store.EnginePostgres,
			PostgresURL: pgtest.URL(t), EncryptionSecret: "delivery-test-key-material-long-enough"}}
	},
	"nats": func(t *testing.T) *installation {
		server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(),
			NoLog: true, NoSigs: true})
		if err != nil {
			t.Fatal(err)
		}
		go server.Start()
		if !server.ReadyForConnections(10 * time.Second) {
			t.Fatal("NATS did not start")
		}
		t.Cleanup(server.Shutdown)
		i := sqliteInstallation(t, "nats")
		i.broker = func(t *testing.T) broker.Broker {
			b, err := natsbroker.New(natsbroker.Config{URL: server.ClientURL(), Logger: quiet})
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		return i
	},
	"rabbitmq": func(t *testing.T) *installation {
		url := rabbitmqtest.URL(t)
		i := sqliteInstallation(t, "rabbitmq")
		i.broker = func(t *testing.T) broker.Broker {
			b, err := rabbitmq.New(rabbitmq.Config{URL: url, Logger: quiet})
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		return i
	},
}

func (i *installation) newGateway(o options) (*replica, delivery.Delivery) {
	t := i.t
	t.Helper()
	stores := i.open()
	rows := stores.Operations.(resource.AgentDeliveryRepository)
	var engine delivery.Delivery
	var err error
	if i.broker == nil {
		cfg := database.Config{Rows: rows, Backstop: o.backstop, Logger: quiet}
		if cfg.Backstop == 0 {
			cfg.Backstop = 100 * time.Millisecond
		}
		if o.listen {
			cfg.Listen = func(ctx context.Context, wake func(string)) {
				postgres.Listen(ctx, i.storage.PostgresURL, resources.AgentCommandChannel, wake, quiet)
			}
		}
		engine, err = database.New(cfg)
	} else {
		engine, err = brokered.New(brokered.Config{Name: i.engine, Broker: i.broker(t), Rows: rows, Logger: quiet})
	}
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := agentgateway.New(stores.Agents, agentgateway.Config{Delivery: engine, Commands: rows, Secrets: i.secrets,
		Signer: seedKey(1), EnrollmentToken: contractToken, LeaseTTL: time.Minute, Heartbeat: 5 * time.Second,
		Logger: quiet, Registerer: prometheus.NewRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	return &replica{gateway: gateway, stores: stores, rows: rows}, engine
}

// start runs one more replica until the test ends.
func (i *installation) start(o options) *replica {
	t := i.t
	t.Helper()
	r, _ := i.newGateway(o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.gateway.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("gateway stopped with %v", err)
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for r.gateway.CheckReadiness(ctx) != nil {
		select {
		case err := <-done:
			t.Fatalf("gateway did not start: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("gateway not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	i.stores = r.stores
	return r
}

func seedKey(seed byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
}

// register enrols a new agent through the gateway with token.
func (i *installation) register(r *replica, token string) string {
	t := i.t
	t.Helper()
	i.agents++
	key := seedKey(byte(10 + i.agents))
	raw, err := agentv1.Seal(key, agentv1.KindRegisterRequest, &agentv1.RegisterRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: fmt.Sprintf("req-%d", i.agents), EnrollmentToken: token, AgentPublicKey: key.Public().(ed25519.PublicKey),
		Hostname: "web-01", AgentVersion: "1.0.0", OS: "linux", Architecture: "amd64",
		Capabilities: []string{agentv1.CapabilityRuntimeInfo}, SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.gateway.Register(context.Background(), raw, agentgateway.ClientCert{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var response agentv1.RegisterResponse
	if err := agentv1.Open(seedKey(1).Public().(ed25519.PublicKey), agentv1.KindRegisterResponse, reply,
		agentv1.MaxControlMessageBytes, &response); err != nil || response.Error != nil {
		t.Fatalf("registration = %+v, %v", response.Error, err)
	}
	return response.AgentID
}

// queueAck queues a result acknowledgement, the simplest command.
func queueAck(t *testing.T, r *replica, agentID, operation string, lifetime time.Duration) string {
	t.Helper()
	now := time.Now().UTC()
	id := "cmd-" + operation
	if err := r.rows.AddResultAck(context.Background(), resource.AgentCommand{CommandID: id, AgentID: agentID,
		AgentOperationID: operation, Type: resource.AgentCommandResultAck, CreatedAt: now, ExpiresAt: now.Add(lifetime)}); err != nil {
		t.Fatal(err)
	}
	return id
}

type received struct {
	command  agentv1.Command
	delivery agentgateway.Delivery
}

// next asks for the agent's next command until one comes or within ends.
func next(t *testing.T, r *replica, agentID string, within time.Duration) (received, bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		d, ok, err := r.gateway.NextCommand(context.Background(), agentID, max(time.Until(deadline), 10*time.Millisecond))
		if err != nil {
			t.Fatalf("NextCommand: %v", err)
		}
		if ok {
			var command agentv1.Command
			if err := agentv1.Open(seedKey(1).Public().(ed25519.PublicKey), agentv1.KindCommand, d.Payload,
				agentv1.MaxCommandMessageBytes, &command); err != nil {
				t.Fatalf("command does not verify: %v", err)
			}
			if command.AgentID != agentID {
				t.Fatalf("agent %s was given a command of %s", agentID, command.AgentID)
			}
			return received{command, d}, true
		}
		if time.Now().After(deadline) {
			return received{}, false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func expect(t *testing.T, r *replica, agentID, commandID string) received {
	t.Helper()
	got, ok := next(t, r, agentID, 10*time.Second)
	if !ok || got.command.CommandID != commandID {
		t.Fatalf("next command = %q (got one: %v), want %q", got.command.CommandID, ok, commandID)
	}
	return got
}

func none(t *testing.T, r *replica, agentID string) {
	t.Helper()
	if got, ok := next(t, r, agentID, 600*time.Millisecond); ok {
		t.Fatalf("unexpected command %q", got.command.CommandID)
	}
}

// request dispatches a request command to the agent bound to a new Host and
// returns the Host's ID and the command.
func (i *installation) request(r *replica, enrol func(hostID string) string) (string, resource.AgentCommand) {
	t := i.t
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := r.stores.Users.CreateUser(ctx, "delivery-owner", "owner@example.test", "hash"); err != nil {
		t.Fatal(err)
	}
	profile, revision, err := resource.NewAccessProfile(1, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(1, 0, "web", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	agentID := enrol(string(host.Metadata.ID))
	bound, err := r.stores.Agents.HostAgent(ctx, 1, string(host.Metadata.ID))
	if err != nil || bound.ID != agentID {
		t.Fatalf("binding = %+v, %v", bound, err)
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}},
		Task: i.requestTask()}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	expected := op.Revision
	if err := op.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := r.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
		t.Fatal(err)
	}
	command := resource.AgentCommand{CommandID: "cmd-request-0001", OperationID: op.ID, HostID: host.Metadata.ID, WorkspaceID: 1,
		AgentID: agentID, BindingEpoch: bound.BindingEpoch, AgentOperationID: "op-request-0001", Type: resource.AgentCommandRequest,
		CreatedAt: now, ExpiresAt: now.Add(5 * time.Minute), ResultDueAt: now.Add(10 * time.Minute)}
	if err := r.stores.Operations.(resource.CapabilityRepository).DispatchCapabilityTarget(ctx, command); err != nil {
		t.Fatal(err)
	}
	return string(host.Metadata.ID), command
}

// cancel cancels the Operation of request.
func (i *installation) cancel(r *replica, request resource.AgentCommand) {
	i.t.Helper()
	n, err := r.stores.Operations.(resource.CapabilityRepository).AddCancelCommands(context.Background(), request.WorkspaceID,
		request.OperationID, time.Now().UTC(), 5*time.Minute)
	if err != nil || n != 1 {
		i.t.Fatalf("cancel commands = %d, %v", n, err)
	}
}

// requestAgain dispatches the task of request in a new Operation.
func (i *installation) requestAgain(r *replica, request resource.AgentCommand) resource.AgentCommand {
	t, ctx, now := i.t, context.Background(), time.Now().UTC()
	t.Helper()
	first, err := r.stores.Operations.GetOperation(ctx, request.WorkspaceID, request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, first.Spec, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	expected := op.Revision
	if err := op.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := r.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
		t.Fatal(err)
	}
	request.CommandID, request.AgentOperationID, request.OperationID = "cmd-request-0002", "op-request-0002", op.ID
	request.CreatedAt, request.ExpiresAt, request.ResultDueAt = now, now.Add(5*time.Minute), now.Add(10*time.Minute)
	if err := r.stores.Operations.(resource.CapabilityRepository).DispatchCapabilityTarget(ctx, request); err != nil {
		t.Fatal(err)
	}
	return request
}

func (i *installation) requestTask() resource.TaskSpec {
	if i.task != nil {
		return *i.task
	}
	return resource.TaskSpec{Name: "service.status", Input: json.RawMessage(`{"service":"nginx.service"}`), TimeoutSeconds: 30}
}

// Only a privileged task is signed as privileged, with the Host it is for
// (ADR-075 §4).
func TestCommandsAreMarkedPrivilegedByTheTaskTable(t *testing.T) {
	for name, task := range map[string]resource.TaskSpec{
		"privileged": {Name: agentv1.TaskExecutorProbe, Input: json.RawMessage(`{}`), TimeoutSeconds: 30},
		"configuration": {Name: agentv1.TaskConfigObserve, TimeoutSeconds: 30, Input: json.RawMessage(`{"fingerprintKey":"` +
			strings.Repeat("A", 43) + `=","items":[{"id":"motd","type":"file","spec":{"path":"/etc/motd","content":"x"}}]}`)},
		"unprivileged": {Name: "service.status", Input: json.RawMessage(`{"privileged":true}`), TimeoutSeconds: 30},
	} {
		t.Run(name, func(t *testing.T) {
			i := sqliteInstallation(t, delivery.Database)
			i.task = &task
			r := i.start(options{})
			var agentID string
			hostID, command := i.request(r, func(hostID string) string {
				agentID = i.register(r, i.hostToken(r, hostID))
				return agentID
			})
			got := expect(t, r, agentID, command.CommandID).command
			want := name != "unprivileged"
			if got.Privileged != want || (got.HostID != "") != want || (want && got.HostID != hostID) {
				t.Fatalf("command privileged=%v host=%q", got.Privileged, got.HostID)
			}
		})
	}
}

func (i *installation) hostToken(r *replica, hostID string) string {
	t := i.t
	t.Helper()
	secret, token, err := resource.NewEnrollmentToken("", 0, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token.HostID = hostID
	if err := r.stores.Agents.CreateEnrollmentToken(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	return secret
}

func sends(t *testing.T, r *replica, agentID, id string) int {
	t.Helper()
	row, err := r.rows.GetQueuedAgentCommand(context.Background(), agentID, id)
	if err != nil {
		t.Fatalf("queued command %s: %v", id, err)
	}
	return row.Sends
}

func TestDeliveryContract(t *testing.T) {
	for name, install := range engines {
		t.Run(name, func(t *testing.T) { deliveryContract(t, install) })
	}
}

func deliveryContract(t *testing.T, install func(t *testing.T) *installation) {
	t.Run("the queue holds commands while the agent is away and keeps order", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		a := i.register(r, contractToken)
		var ids []string
		for n := range 3 {
			ids = append(ids, queueAck(t, r, a, fmt.Sprintf("op-%010d", n), time.Minute))
		}
		for _, id := range ids {
			expect(t, r, a, id).delivery.Ack()
		}
		none(t, r, a)
		if _, err := r.rows.GetQueuedAgentCommand(context.Background(), a, ids[0]); !errors.Is(err, resource.ErrAgentCommandNotFound) {
			t.Fatalf("an acknowledged command is still queued: %v", err)
		}
	})

	t.Run("an agent never receives another agent's commands", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		a, b := i.register(r, contractToken), i.register(r, contractToken)
		id := queueAck(t, r, b, "op-for-b-000001", time.Minute)
		none(t, r, a)
		expect(t, r, b, id).delivery.Ack()
	})

	t.Run("a rejected command is sent again, before the ones behind it", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		a := i.register(r, contractToken)
		first := queueAck(t, r, a, "op-0000000001", time.Minute)
		second := queueAck(t, r, a, "op-0000000002", time.Minute)
		expect(t, r, a, first).delivery.Nack()
		again := expect(t, r, a, first)
		if got := sends(t, r, a, first); got != 2 {
			t.Fatalf("sends = %d, want 2", got)
		}
		again.delivery.Ack()
		expect(t, r, a, second).delivery.Ack()
	})

	t.Run("a cancel goes first with the database engine, in creation order with a broker", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		var a string
		_, request := i.request(r, func(hostID string) string { a = i.register(r, i.hostToken(r, hostID)); return a })
		expect(t, r, a, request.CommandID).delivery.Ack()
		stuck := queueAck(t, r, a, "op-0000000001", time.Minute)
		expect(t, r, a, stuck).delivery.Nack()
		i.cancel(r, request)
		want := []agentv1.CommandType{agentv1.CommandOperationCancel, agentv1.CommandResultAck}
		if i.broker != nil {
			slices.Reverse(want)
		}
		for _, kind := range want {
			got, ok := next(t, r, a, 10*time.Second)
			if !ok || got.command.Type != kind {
				t.Fatalf("next command = %q (got one: %v), want %q", got.command.Type, ok, kind)
			}
			got.delivery.Ack()
		}
		none(t, r, a)
	})

	t.Run("a revoked or lease-expired agent receives nothing", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		revoked, expired := i.register(r, contractToken), i.register(r, contractToken)
		forRevoked := queueAck(t, r, revoked, "op-0000000001", time.Minute)
		forExpired := queueAck(t, r, expired, "op-0000000002", time.Minute)
		if err := r.gateway.Revoke(context.Background(), revoked); err != nil {
			t.Fatal(err)
		}
		past := time.Now().Add(-time.Second)
		if err := r.stores.Agents.RenewAgentLease(context.Background(), resource.RenewAgentLeaseCommand{
			AgentID:    expired,
			LeaseID:    "lease-old",
			ExpiresAt:  past,
			Now:        past,
			ClientCert: false,
		}); err != nil {
			t.Fatal(err)
		}
		for agentID, id := range map[string]string{revoked: forRevoked, expired: forExpired} {
			none(t, r, agentID)
			if got := sends(t, r, agentID, id); got != 0 {
				t.Fatalf("recorded %d sends to an agent that may not receive", got)
			}
		}
	})

	t.Run("an expired command is not sent", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		a := i.register(r, contractToken)
		queueAck(t, r, a, "op-0000000001", time.Millisecond)
		time.Sleep(10 * time.Millisecond)
		live := queueAck(t, r, a, "op-0000000002", time.Minute)
		expect(t, r, a, live).delivery.Ack()
	})

	t.Run("a request is signed at delivery and recorded", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		var a string
		_, command := i.request(r, func(hostID string) string { a = i.register(r, i.hostToken(r, hostID)); return a })
		got := expect(t, r, a, command.CommandID)
		if got.command.Type != agentv1.CommandOperationRequest || got.command.Capability != "service.status" ||
			string(got.command.Input) != `{"service":"nginx.service"}` || got.command.TimeoutMillis != 30000 ||
			got.command.OperationID != command.AgentOperationID {
			t.Fatalf("request = %+v", got.command)
		}
		got.delivery.Ack()
		stored, err := r.stores.Operations.(resource.CapabilityRepository).GetAgentRequest(context.Background(), command.AgentOperationID)
		if err != nil || stored.State != resource.AgentCommandDelivered || stored.Sends != 1 {
			t.Fatalf("stored request = %+v, %v", stored, err)
		}
	})

	t.Run("a request of a superseded binding is not sent", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		var a, host string
		host, command := i.request(r, func(hostID string) string { a = i.register(r, i.hostToken(r, hostID)); return a })
		replacement := i.register(r, i.hostToken(r, host))
		none(t, r, a)
		none(t, r, replacement)
		if got := sends(t, r, a, command.CommandID); got != 0 {
			t.Fatalf("a superseded request was sent %d times", got)
		}
	})

	t.Run("a command never acknowledged stops after the send cap and releases the queue", func(t *testing.T) {
		i := install(t)
		r := i.start(options{})
		a := i.register(r, contractToken)
		head := queueAck(t, r, a, "op-0000000001", time.Minute)
		behind := queueAck(t, r, a, "op-0000000002", time.Minute)
		for range resource.MaxAgentSends {
			expect(t, r, a, head).delivery.Nack()
		}
		// The dispatcher's sweep gives the head up.
		capabilities := r.stores.Operations.(resource.CapabilityRepository)
		unsettled, err := capabilities.ListUnsettledAgentCommands(context.Background(), time.Now().Add(resource.AgentAckTimeout+time.Second), 10)
		if err != nil || len(unsettled) != 1 || unsettled[0].CommandID != head {
			t.Fatalf("unsettled = %+v, %v", unsettled, err)
		}
		if got := sends(t, r, a, head); got != resource.MaxAgentSends {
			t.Fatalf("sends = %d, want %d", got, resource.MaxAgentSends)
		}
		// A sixth attempt before the sweep is refused. The database engine
		// then waits for the sweep; a broker engine drops the message and goes
		// on to the next.
		if i.broker == nil {
			none(t, r, a)
		}
		if settled, err := capabilities.SettleAgentCommand(context.Background(), unsettled[0], resource.AgentCommandUndeliverable); err != nil || !settled {
			t.Fatalf("settle = %v, %v", settled, err)
		}
		expect(t, r, a, behind).delivery.Ack()
	})

	t.Run("two replicas never deliver out of order", func(t *testing.T) {
		i := install(t)
		one, two := i.start(options{}), i.start(options{})
		a := i.register(one, contractToken)
		if err := two.gateway.CheckReadiness(context.Background()); err != nil {
			t.Fatal(err)
		}
		first := queueAck(t, one, a, "op-0000000001", time.Minute)
		second := queueAck(t, one, a, "op-0000000002", time.Minute)
		held := expect(t, one, a, first)
		none(t, two, a) // the head is held elsewhere
		held.delivery.Nack()
		expect(t, two, a, first).delivery.Ack()
		expect(t, one, a, second).delivery.Ack()
	})

	t.Run("a replica with another engine refuses to start", func(t *testing.T) {
		i := install(t)
		i.start(options{})
		other := sqliteInstallation(t, "other")
		other.storage = i.storage
		r := other.open()
		rows := r.Operations.(resource.AgentDeliveryRepository)
		gateway, err := agentgateway.New(r.Agents, agentgateway.Config{Delivery: otherEngine{}, Commands: rows, Signer: seedKey(1), Logger: quiet})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := gateway.Start(ctx); !errors.Is(err, resource.ErrDeliveryEngineMismatch) {
			t.Fatalf("Start = %v, want an engine mismatch", err)
		}
	})
}

// otherEngine is never served: starting it must fail first.
type otherEngine struct{ delivery.Delivery }

func (otherEngine) Name() string { return "other" }

// Wake-ups only lower latency in the database engine (ADR-082 §2).
func TestDatabaseDeliveryWakeUps(t *testing.T) {
	t.Run("a lost notification still delivers", func(t *testing.T) {
		i := engines["database/postgres"](t)
		holder := i.start(options{backstop: 200 * time.Millisecond}) // hears nothing
		writer := i.start(options{})
		a := i.register(writer, contractToken)
		none(t, holder, a)
		id := queueAck(t, writer, a, "op-0000000001", time.Minute)
		expect(t, holder, a, id).delivery.Ack()
	})
	t.Run("PostgreSQL NOTIFY wakes the replica that holds the stream", func(t *testing.T) {
		i := engines["database/postgres"](t)
		holder := i.start(options{listen: true, backstop: time.Hour})
		writer := i.start(options{})
		a := i.register(writer, contractToken)
		none(t, holder, a) // connected, and its first look is done
		woken := make(chan received, 1)
		go func() {
			d, ok, err := holder.gateway.NextCommand(context.Background(), a, 10*time.Second)
			if err == nil && ok {
				woken <- received{delivery: d}
			}
			close(woken)
		}()
		time.Sleep(100 * time.Millisecond) // let NextCommand wait
		queueAck(t, writer, a, "op-0000000001", time.Minute)
		got, ok := <-woken
		if !ok {
			t.Fatal("the notification did not wake the stream")
		}
		got.delivery.Ack()
	})
}
