// Package bootstrap assembles the infrastructure adapters shared by Machinarchy
// process entry points.
package bootstrap

import (
	"context"
	"crypto"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/agentkeys"

	"golang.org/x/time/rate"

	"github.com/machinarchy/machinarchy/internal/auditanchor/job"
	"github.com/machinarchy/machinarchy/internal/bootconfig"
	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/dispatch"
	dispatchagent "github.com/machinarchy/machinarchy/internal/dispatch/agent"
	"github.com/machinarchy/machinarchy/internal/dispatch/probe"
	"github.com/machinarchy/machinarchy/internal/dispatch/slots"
	dispatchssh "github.com/machinarchy/machinarchy/internal/dispatch/ssh"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/factshistory"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/outputretention"
	"github.com/machinarchy/machinarchy/internal/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/sessionkey"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/postgres"
	"github.com/machinarchy/machinarchy/internal/store/resources"
	"github.com/machinarchy/machinarchy/internal/store/sqlite"
	httpserver "github.com/machinarchy/machinarchy/internal/transport/http"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
	httpv1 "github.com/machinarchy/machinarchy/internal/transport/http/v1"
	secretapi "github.com/machinarchy/machinarchy/internal/transport/http/v1/secret"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// Runtime owns the process-local database connections.
// Close it only after all servers and workers using it have stopped.
type Runtime struct {
	hostKeyPolicy    string // deployment default host-key policy (MACHINARCHY_SSH_HOST_KEY_POLICY)
	stores           *store.Stores
	sqlitePath       string    // database file when the engine is SQLite
	managerLock      io.Closer // held by the control manager on SQLite (ADR-047)
	shutdownTimeout  time.Duration
	configuration    *runtimeconfig.Service
	snapshots        *runtimeconfig.SnapshotManager
	secrets          *secrets.Service
	operationSecrets *secrets.Service
	itemSecrets      *secrets.Service
	agentSecrets     *dispatchagent.CommandSecrets
	configCancel     context.CancelFunc
	configWG         sync.WaitGroup
	// metrics collects component metrics (agent gateway, workers) that every
	// server of this process also serves on /metrics.
	metrics      *prometheus.Registry
	agentGateway *agentgateway.Gateway
	agentGRPC    *agentGRPC
	agentKeys    *agentkeys.Manager
	// anchorer sends audit head hashes to the external sink (ADR-063); nil when
	// anchoring is off. anchorGuard is set only when anchoring is required.
	anchorer    *job.Anchorer
	anchorGuard domain.AnchorGuard
	// outputSweeper clears old run output (ADR-066); nil when retention is off.
	outputSweeper *outputretention.Sweeper
	// factsHistorySweeper prunes old fact history; nil when retention is off.
	factsHistorySweeper *factshistory.Sweeper
	// factsRefresher asks Hosts for their facts again; nil when off.
	factsRefresher *controlmanager.FactsRefresher
	// packagesRefresher does the same for package inventories; nil when off.
	packagesRefresher *controlmanager.FactsRefresher
	// driftInterval is how often detect-mode config assignments are observed
	// again; zero turns the drift checker off.
	driftInterval time.Duration
	// runApproval holds scheduled runs as it holds submitted ones (ADR-073 §6).
	runApproval domain.RunApprovalPolicy
	// scheduler fires due schedules; set with the Control Manager.
	scheduler *controlmanager.Scheduler
	// prober checks Hosts for the Host controller (ADR-074 §4); set with the
	// Control Manager. slotMetrics serve it and the Operation dispatcher.
	prober     *probe.Prober
	probeSlots int
	// executorDir holds the pinned executor builds; without them SSH tasks
	// fail. signingSeed is the optional signing-key file, imported once.
	executorDir string
	signingSeed []byte
	taskKeys    *agentkeys.Manager
	slotMetrics *slots.Metrics
}

// Open initializes the shared persistence infrastructure for the API and the
// monolith. No process connects to NATS: the controller's internal events use
// the database outbox (AUDIT A-04).
func Open(ctx context.Context, cfg bootconfig.Config) (*Runtime, error) {
	return open(ctx, cfg, "application")
}

// OpenControlManager initializes the database-backed control-loop
// infrastructure.
func OpenControlManager(ctx context.Context, cfg bootconfig.Config) (*Runtime, error) {
	return open(ctx, cfg, "control-manager")
}

func open(ctx context.Context, cfg bootconfig.Config, role string) (*Runtime, error) {
	if ctx == nil {
		return nil, errors.New("runtime context is required")
	}
	if ctx.Done() == nil {
		return nil, errors.New("runtime context must be cancellable")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("runtime startup canceled: %w", err)
	}

	// The root of trust (MACHINARCHY_KMS_PROVIDER=local): the Secret Store and
	// the Operation data store share it, so one rewrap covers both.
	keys, err := secrets.NewLocalProvider(cfg.EncryptionKeyID, cfg.EncryptionSecret, cfg.EncryptionPreviousKeys)
	if err != nil {
		return nil, fmt.Errorf("initialize key provider: %w", err)
	}
	var previousSecrets []string
	for _, secret := range cfg.EncryptionPreviousKeys {
		previousSecrets = append(previousSecrets, secret)
	}
	stores, err := store.Open(ctx, store.Config{
		Engine: string(cfg.Database.Engine), SQLitePath: cfg.Database.Path,
		PostgresURL: cfg.Database.URL, MaxOpenConns: cfg.Database.MaxOpenConns,
		MaxIdleConns: cfg.Database.MaxIdleConns, ConnMaxLifetime: cfg.Database.ConnMaxLifetime,
		ConnectTimeout: cfg.Database.ConnectTimeout, MigrationTimeout: cfg.Database.MigrationTimeout, EncryptionSecret: cfg.EncryptionSecret,
		StatementTimeout: cfg.HTTP.StatementTimeout(),
		Keys:             keys, PreviousSecrets: previousSecrets,
		Logger: slog.Default(),
	})
	if err != nil {
		return nil, fmt.Errorf("open datastore: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(fmt.Errorf("runtime startup canceled: %w", err),
			wrapCloseError("close datastore after canceled startup", stores.Close()))
	}

	runtime, err := newConfigurationRuntime(ctx, stores, cfg, role)
	if err != nil {
		return nil, errors.Join(err, wrapCloseError("close datastore after configuration startup failure", stores.Close()))
	}
	return runtime, nil
}

func newConfigurationRuntime(ctx context.Context, stores *store.Stores, cfg bootconfig.Config, role string) (*Runtime, error) {
	if stores == nil || stores.Management == nil {
		return nil, errors.New("configuration repositories are unavailable")
	}
	processID, err := resource.NewResourceID()
	if err != nil {
		return nil, err
	}
	snapshots, err := runtimeconfig.NewSnapshotManager(stores.Management, string(processID), role,
		logLevelApplier{level: processLogLevel, pinned: cfg.LogLevelPinned})
	if err != nil {
		return nil, err
	}
	configuration, err := runtimeconfig.NewService(stores.Management, snapshots)
	if err != nil {
		return nil, err
	}
	defaults := runtimeconfig.Defaults()
	defaults.Features.SignupEnabled = cfg.SignupEnabled
	if cfg.LogLevel != "" {
		defaults.Logging.Level = cfg.LogLevel
	}
	defaults.SSH.AllowPrivate = cfg.SSHTargetPolicy.AllowPrivate
	defaults.SSH.AllowLoopback = cfg.SSHTargetPolicy.AllowLoopback
	for _, prefix := range cfg.SSHTargetPolicy.Allow {
		defaults.SSH.AllowedCIDRs = append(defaults.SSH.AllowedCIDRs, prefix.String())
	}
	for _, prefix := range cfg.SSHTargetPolicy.Deny {
		defaults.SSH.DeniedCIDRs = append(defaults.SSH.DeniedCIDRs, prefix.String())
	}
	for _, port := range cfg.SSHTargetPolicy.AllowedPorts {
		defaults.SSH.AllowedPorts = append(defaults.SSH.AllowedPorts, int(port))
	}
	defaults.Operations.Enabled = cfg.Execution.Enabled
	defaults.Operations.AllowedPrograms = append(defaults.Operations.AllowedPrograms, cfg.Execution.Entries...)
	if cfg.Execution.AllowAny {
		defaults.Operations.AllowedPrograms = []string{"*"}
	}
	if err = configuration.Bootstrap(ctx, defaults); err != nil {
		return nil, fmt.Errorf("initialize runtime configuration: %w", err)
	}
	logLevelSource := "runtime_config"
	if cfg.LogLevelPinned {
		logLevelSource = "environment"
	}
	slog.Info("log level", "level", strings.ToLower(processLogLevel.Level().String()), "source", logLevelSource)
	bindings := runtimeProfileBindings{profiles: stores.ResourceProfiles, hosts: stores.ResourceHosts, operations: stores.Operations}
	cmAuthorizer, err := secrets.NewProfileAuthorizer(bindings, secrets.WorkloadControlManager)
	if err != nil {
		return nil, fmt.Errorf("initialize Control Manager Secret Store authorization: %w", err)
	}
	operationAuthorizer, err := secrets.NewProfileAuthorizer(bindings, secrets.WorkloadDispatcher)
	if err != nil {
		return nil, fmt.Errorf("initialize dispatcher Secret Store authorization: %w", err)
	}
	keyProvider := stores.Keys // shared with the Operation data store
	secretService, err := secrets.New(stores.Management, keyProvider, cmAuthorizer)
	if err != nil {
		return nil, err
	}
	if pins, ok := stores.ResourceProfiles.(secrets.PinChecker); ok {
		secretService.SetPinChecker(pins)
	}
	operationSecretService, err := secrets.New(stores.Management, keyProvider, operationAuthorizer)
	if err != nil {
		return nil, err
	}
	configurations, ok := any(stores.ResourceHosts).(resource.ConfigurationRepository)
	if !ok {
		return nil, errors.New("resource store does not support configurations")
	}
	itemAuthorizer, err := secrets.NewItemAuthorizer(runtimeItemBindings{runtimeProfileBindings: bindings, configurations: configurations,
		agents: stores.Agents})
	if err != nil {
		return nil, fmt.Errorf("initialize configuration secret authorization: %w", err)
	}
	itemSecretService, err := secrets.New(stores.Management, keyProvider, itemAuthorizer)
	if err != nil {
		return nil, err
	}
	auditor, ok := stores.Operations.(resource.SecretResolutionAuditor)
	if !ok {
		return nil, errors.New("operation store cannot audit secret resolutions")
	}
	agentSecrets, err := dispatchagent.NewCommandSecrets(itemSecretService, itemAuthorizer, auditor, componentLogger("agent-secrets"))
	if err != nil {
		return nil, err
	}
	metrics := prometheus.NewRegistry()
	var listenAgentCommands func(context.Context, func(string))
	if stores.Engine() == store.EnginePostgres {
		listenAgentCommands = func(ctx context.Context, wake func(string)) {
			postgres.Listen(ctx, cfg.Database.URL, resources.AgentCommandChannel, wake, componentLogger("agent-delivery"))
		}
	}
	gateway, agentKeys, err := newAgentGateway(ctx, cfg.AgentGateway, stores, secretService, agentSecrets, metrics, listenAgentCommands)
	if err != nil {
		return nil, errors.Join(err, wrapCloseError("close datastore after agent gateway failure", stores.Close()))
	}
	if agentKeys == nil {
		// No gateway here (an API replica): serve the keys agents pin and the
		// rotation endpoints from the shared store, without the private key
		// (AUDIT/20 F20-02). Keys appear once a gateway has created them.
		if agentKeys, err = agentkeys.NewPublicOnly(stores.Agents, secretService, componentLogger("agent-keys")); err != nil {
			return nil, errors.Join(err, wrapCloseError("close datastore after agent key failure", stores.Close()))
		}
		if err := agentKeys.Refresh(ctx); err != nil && !errors.Is(err, resource.ErrNoActiveSigningKey) {
			slog.Warn("agent signing keys not loaded yet", "error", err)
		}
	}
	grpcService, err := newAgentGRPC(cfg.AgentGateway, gateway, cfg.ShutdownTimeout)
	if err != nil {
		return nil, errors.Join(err, wrapCloseError("close datastore after agent gRPC failure", stores.Close()))
	}
	watchCtx, cancel := context.WithCancel(ctx)
	runtime := &Runtime{executorDir: cfg.ExecutorDir, signingSeed: importSeed(cfg.AgentGateway), probeSlots: cfg.HostProbeSlots, runApproval: cfg.RunApproval, driftInterval: cfg.DriftCheckInterval, hostKeyPolicy: cfg.SSHHostKeyPolicy, stores: stores, configuration: configuration, snapshots: snapshots, secrets: secretService,
		operationSecrets: operationSecretService, itemSecrets: itemSecretService, agentSecrets: agentSecrets, configCancel: cancel, shutdownTimeout: cfg.ShutdownTimeout,
		metrics: metrics, agentGateway: gateway, agentGRPC: grpcService, agentKeys: agentKeys}
	if stores.Engine() == store.EngineSQLite {
		runtime.sqlitePath = cfg.Database.Path
	}
	if runtime.anchorer, runtime.anchorGuard, err = newAuditAnchor(cfg.AuditAnchor, stores.AuditAnchors, metrics); err != nil {
		cancel()
		return nil, errors.Join(err, wrapCloseError("close datastore after audit anchor failure", stores.Close()))
	}
	if cfg.RunOutputRetention > 0 {
		expirer, ok := stores.Operations.(resource.OutputExpirer)
		if !ok {
			cancel()
			return nil, errors.Join(errors.New("operation store does not support run output retention"), wrapCloseError("close datastore after retention failure", stores.Close()))
		}
		if runtime.outputSweeper, err = outputretention.New(expirer, cfg.RunOutputRetention, metrics, componentLogger("output-retention")); err != nil {
			cancel()
			return nil, errors.Join(err, wrapCloseError("close datastore after retention failure", stores.Close()))
		}
	}
	if cfg.FactsHistoryRetention > 0 {
		history, ok := stores.Operations.(resource.HostFactsHistoryRepository)
		if !ok {
			cancel()
			return nil, errors.Join(errors.New("operation store does not support fact history"), wrapCloseError("close datastore after fact history failure", stores.Close()))
		}
		if runtime.factsHistorySweeper, err = factshistory.New(history, cfg.FactsHistoryRetention, metrics, componentLogger("facts-history")); err != nil {
			cancel()
			return nil, errors.Join(err, wrapCloseError("close datastore after fact history failure", stores.Close()))
		}
	}
	if cfg.FactsRefreshInterval > 0 {
		if gateway == nil && !cfg.FactsRefreshSSH {
			slog.Warn("fact refresh is off: agent hosts need the agent gateway in this process")
		} else if runtime.factsRefresher, err = newFactsRefresher(stores, cfg.FactsRefreshInterval, gateway != nil, cfg.FactsRefreshSSH, metrics); err != nil {
			cancel()
			return nil, errors.Join(err, wrapCloseError("close datastore after fact refresh failure", stores.Close()))
		}
	}
	if cfg.PackagesRefreshInterval > 0 {
		if gateway == nil {
			slog.Warn("package inventory refresh is off: it needs the agent gateway in this process")
		} else if runtime.packagesRefresher, err = newPackagesRefresher(stores, cfg.PackagesRefreshInterval, metrics); err != nil {
			cancel()
			return nil, errors.Join(err, wrapCloseError("close datastore after packages refresh failure", stores.Close()))
		}
	}
	runtime.configWG.Add(1)
	go func() {
		defer runtime.configWG.Done()
		if e := configuration.Watch(watchCtx, 30*time.Second); e != nil && watchCtx.Err() == nil {
			slog.Error("runtime configuration watcher stopped", "error", e)
		}
	}()
	if agentKeys != nil {
		// Follow signing-key activations made through another replica.
		runtime.configWG.Add(1)
		go func() {
			defer runtime.configWG.Done()
			agentKeys.Run(watchCtx, agentkeys.DefaultRefreshInterval)
		}()
	}
	return runtime, nil
}

// newFactsRefresher builds the fact refresh controller.
func newFactsRefresher(stores *store.Stores, interval time.Duration, agents, ssh bool, registerer prometheus.Registerer) (*controlmanager.FactsRefresher, error) {
	due, ok := stores.Operations.(resource.FactsRefreshRepository)
	if !ok {
		return nil, errors.New("operation store does not support fact refresh")
	}
	return controlmanager.NewFactsRefresher(controlmanager.FactsRefresherDependencies{Due: due, Hosts: stores.ResourceHosts,
		Profiles: stores.ResourceProfiles, Operations: stores.Operations, Agents: agents, SSH: ssh, Registerer: registerer, Logger: componentLogger("facts-refresh")}, interval)
}

// packagesDue adapts the inventory's due query to the refresher.
type packagesDue struct {
	resource.HostPackagesRepository
}

func (d packagesDue) ListHostsDueForFacts(ctx context.Context, cutoff time.Time, _ bool, after resource.HostKey, limit int) ([]resource.FactsDueHost, error) {
	return d.ListHostsDueForPackages(ctx, cutoff, after, limit)
}

func newPackagesRefresher(stores *store.Stores, interval time.Duration, registerer prometheus.Registerer) (*controlmanager.FactsRefresher, error) {
	packages, ok := stores.Operations.(resource.HostPackagesRepository)
	if !ok {
		return nil, errors.New("operation store does not support package inventories")
	}
	return controlmanager.NewFactsRefresher(controlmanager.FactsRefresherDependencies{Due: packagesDue{packages}, Hosts: stores.ResourceHosts,
		Profiles: stores.ResourceProfiles, Operations: stores.Operations, Agents: true, Packages: true,
		Registerer: registerer, Logger: componentLogger("packages-refresh")}, interval)
}

type runtimeProfileBindings struct {
	profiles   resource.AccessProfileRepository
	hosts      resource.HostRepository
	operations resource.OperationRepository
}

// runtimeItemBindings adds what authorizes a configuration secret.
type runtimeItemBindings struct {
	runtimeProfileBindings
	configurations resource.ConfigurationRepository
	agents         interface {
		HostAgent(context.Context, int, string) (*resource.Agent, error)
	}
}

func (b runtimeItemBindings) HostAgent(ctx context.Context, workspace int, hostID string) (*resource.Agent, error) {
	return b.agents.HostAgent(ctx, workspace, hostID)
}

func (b runtimeItemBindings) GetConfigPlanByOperation(ctx context.Context, workspace int, operationID resource.ID) (*resource.ConfigPlan, error) {
	return b.configurations.GetConfigPlanByOperation(ctx, workspace, operationID)
}
func (b runtimeItemBindings) GetConfigPlanByGateOperation(ctx context.Context, workspace int, operationID resource.ID) (*resource.ConfigPlan, error) {
	return b.configurations.GetConfigPlanByGateOperation(ctx, workspace, operationID)
}

func (b runtimeItemBindings) GetConfigPlanByApplyOperation(ctx context.Context, workspace int, operationID resource.ID) (*resource.ConfigPlan, error) {
	return b.configurations.GetConfigPlanByApplyOperation(ctx, workspace, operationID)
}
func (b runtimeItemBindings) GetConfigAssignment(ctx context.Context, workspace int, ref string) (*resource.ConfigAssignment, error) {
	return b.configurations.GetConfigAssignment(ctx, workspace, ref)
}

func (b runtimeProfileBindings) GetAccessProfile(ctx context.Context, workspace int, id resource.ID) (*resource.AccessProfile, error) {
	return b.profiles.GetAccessProfile(ctx, workspace, id)
}
func (b runtimeProfileBindings) GetAccessProfileRevision(ctx context.Context, workspace int, id resource.ID, revision uint64) (*resource.AccessProfileRevision, error) {
	return b.profiles.GetAccessProfileRevision(ctx, workspace, id, revision)
}
func (b runtimeProfileBindings) GetHost(ctx context.Context, workspace int, id resource.ID) (*resource.Host, error) {
	return b.hosts.GetHost(ctx, workspace, id)
}
func (b runtimeProfileBindings) GetOperation(ctx context.Context, workspace int, id resource.ID) (*resource.Operation, error) {
	return b.operations.GetOperation(ctx, workspace, id)
}

// GetOperationTarget lets the authorizer read one target row
// (resource.OperationTargetReader); every store engine implements it.
func (b runtimeProfileBindings) GetOperationTarget(ctx context.Context, workspace int, operationID, hostID resource.ID) (resource.OperationState, resource.OperationTargetSpec, error) {
	reader, ok := b.operations.(resource.OperationTargetReader)
	if !ok {
		return "", resource.OperationTargetSpec{}, resource.ErrOperationNotFound
	}
	return reader.GetOperationTarget(ctx, workspace, operationID, hostID)
}

// Close releases shared infrastructure. Stop servers and workers before calling it.
func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	var closeErrors []error
	if r.configCancel != nil {
		r.configCancel()
		r.configWG.Wait()
	}
	if r.stores != nil {
		if err := r.stores.Close(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close datastore: %w", err))
		}
	}
	// Last, so a successor cannot start while this process still writes.
	if r.managerLock != nil {
		if err := r.managerLock.Close(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("release control manager lock: %w", err))
		}
		r.managerLock = nil
	}
	return errors.Join(closeErrors...)
}

// newHostReconciler builds the SSH Host verifier used by the control manager
// and by the on-demand host check, each with its own connector and limit.
func (r *Runtime) newHostReconciler() (*hostaccess.HostReconciler, error) {
	sshLimit := defaultSSHConcurrency
	// One SSH call of a reconcile gets the whole reconcile budget
	// (reconciliation.timeoutSeconds); a fixed 30 s used to cap it.
	reconcileTimeout := controlmanager.DefaultConfig().ReconcileTimeout
	if snap, ok := r.configuration.Snapshot(); ok {
		sshLimit = snap.Revision.Config.SSH.MaxConcurrent
		reconcileTimeout = time.Duration(snap.Revision.Config.Reconciliation.TimeoutSeconds) * time.Second
	}
	connector, err := hostaccess.NewSSHConnectorWithPolicyProvider(r.secrets, r.targetPolicyProvider(netpolicy.Default()), sshLimit,
		reconcileTimeout, secrets.WorkloadControlManager)
	if err != nil {
		return nil, fmt.Errorf("construct managed Host SSH connector: %w", err)
	}
	reconcilerOptions := []hostaccess.Option{hostaccess.WithDefaultHostKeyPolicy(resource.HostKeyPolicy(r.hostKeyPolicy))}
	if records, ok := any(r.stores.ResourceHosts).(resource.HostExecutorRepository); ok {
		reconcilerOptions = append(reconcilerOptions, hostaccess.WithExecutorRecords(records))
	}
	if records, ok := any(r.stores.ResourceHosts).(resource.HostRootExecutorRepository); ok {
		reconcilerOptions = append(reconcilerOptions, hostaccess.WithRootExecutorRecords(records))
	}
	if r.agentGateway != nil {
		reconcilerOptions = append(reconcilerOptions, hostaccess.WithAgentBindings(r.stores.Agents))
	}
	converger, err := hostaccess.NewHostReconciler(r.stores.ResourceProfiles, connector, reconcilerOptions...)
	if err != nil {
		return nil, fmt.Errorf("construct managed Host reconciler: %w", err)
	}
	return converger, nil
}

// NewControlManager creates the background event processor over this runtime's
// host store and event connection. On SQLite, which has no leases, it first
// takes the database's control-manager lock and fails if another holds it.
func (r *Runtime) NewControlManager() (*controlmanager.Engine, error) {
	if r == nil || r.stores == nil || r.stores.ResourceHosts == nil || r.stores.Outbox == nil {
		return nil, errors.New("runtime is not initialized")
	}
	if r.sqlitePath != "" && r.managerLock == nil {
		lock, err := sqlite.LockManager(r.sqlitePath)
		if err != nil {
			return nil, err
		}
		r.managerLock = lock
	}
	var leases = r.stores.ResourceLeases
	if leases != nil && r.stores.Engine() == store.EngineSQLite {
		leases = nil
	}
	engineConfig := controlmanager.DefaultConfig()
	engineConfig.ShutdownTimeout = engineDrainTimeout(r.shutdownTimeout)
	if snap, ok := r.configuration.Snapshot(); ok {
		c := snap.Revision.Config
		engineConfig.Workers = c.ControlManager.Workers
		engineConfig.QueueCapacity = c.WorkQueue.Capacity
		engineConfig.RetryBaseDelay = time.Duration(c.WorkQueue.RetryBaseSeconds) * time.Second
		engineConfig.RetryMaxDelay = time.Duration(c.WorkQueue.RetryMaxSeconds) * time.Second
		engineConfig.ResyncInterval = time.Duration(c.ControlManager.ResyncSeconds) * time.Second
		engineConfig.ReconcileTimeout = time.Duration(c.Reconciliation.TimeoutSeconds) * time.Second
		engineConfig.RateLimitPerSecond = rate.Limit(c.WorkQueue.RatePerSecond)
	}
	engine, err := controlmanager.NewEngine(controlmanager.Dependencies{
		Profiles: r.stores.ResourceProfiles, Outbox: r.stores.Outbox, Leases: leases,
		Registerer: r.metrics, Logger: componentLogger("control-manager"),
	}, engineConfig)
	if err != nil {
		return nil, err
	}
	hostResync := 5 * time.Minute
	sshCheck := runtimeconfig.Defaults().Reconciliation.SSHHostCheckInterval()
	if snap, ok := r.configuration.Snapshot(); ok {
		hostResync = time.Duration(snap.Revision.Config.Reconciliation.ManagedHostResyncSeconds) * time.Second
		sshCheck = snap.Revision.Config.Reconciliation.SSHHostCheckInterval()
	}
	converger, err := r.newHostReconciler()
	if err != nil {
		return nil, err
	}
	r.prober, err = probe.New(probe.Dependencies{Hosts: r.stores.ResourceHosts, Checker: converger, Leases: leases,
		Slots: r.probeSlots, Capacity: engineConfig.QueueCapacity, Timeout: engineConfig.ReconcileTimeout,
		Metrics: r.dispatchSlots(), Logger: componentLogger("host-prober")})
	if err != nil {
		return nil, fmt.Errorf("construct Host prober: %w", err)
	}
	hostController, err := controlmanager.NewHostControllerWithOperations(r.stores.ResourceHosts, r.prober, hostResync, r.stores.Operations)
	if err != nil {
		return nil, err
	}
	hostController.SetWake(engine.Wake)
	hostController.SetSSHCheckInterval(sshCheck)
	hostController.SetProbeStaleness(2 * engineConfig.ResyncInterval)
	r.prober.SetSink(hostController)
	hostController.RegisterMetrics(r.metrics)
	if err := engine.Register(hostController); err != nil {
		return nil, err
	}
	if r.scheduler, err = r.newScheduler(); err != nil {
		return nil, fmt.Errorf("construct scheduler: %w", err)
	}
	if err := engine.Register(r.scheduler, r.scheduler.Settings()); err != nil {
		return nil, err
	}
	rollouts, err := r.newRolloutController()
	if err != nil {
		return nil, fmt.Errorf("construct rollout controller: %w", err)
	}
	if err := engine.Register(rollouts, rollouts.Settings()); err != nil {
		return nil, err
	}
	workflows, err := r.newWorkflowController()
	if err != nil {
		return nil, fmt.Errorf("construct workflow controller: %w", err)
	}
	if err := engine.Register(workflows, workflows.Settings()); err != nil {
		return nil, err
	}
	if r.driftInterval > 0 {
		checker, err := r.newDriftChecker()
		if err != nil {
			return nil, fmt.Errorf("construct drift checker: %w", err)
		}
		if err := engine.Register(checker, checker.Settings()); err != nil {
			return nil, err
		}
	}
	for _, refresher := range []*controlmanager.FactsRefresher{r.factsRefresher, r.packagesRefresher} {
		if refresher == nil {
			continue
		}
		if err := engine.Register(refresher, refresher.Settings()); err != nil {
			return nil, err
		}
	}
	return engine, nil
}

// dispatchSlots are the per-class dispatcher metrics of this process.
func (r *Runtime) dispatchSlots() *slots.Metrics {
	if r.slotMetrics == nil {
		r.slotMetrics = slots.NewMetrics(r.metrics)
	}
	return r.slotMetrics
}

// newScheduler fires schedules through the same service, with the same
// policies, as a submission to the API (ADR-073).
func (r *Runtime) newScheduler() (*controlmanager.Scheduler, error) {
	schedules, ok := r.stores.Operations.(interface {
		resource.ScheduleRepository
		resource.ScheduleFiringRepository
	})
	if !ok {
		return nil, errors.New("operation store does not support schedules")
	}
	managed, err := service.NewManagedResourceService(r.stores.ResourceHosts, r.stores.ResourceProfiles, r.stores.Operations,
		r.executionPolicyProvider(domain.ExecutionPolicy{}))
	if err != nil {
		return nil, err
	}
	managed.UseEnvironments(r.stores.Environments)
	managed.UseTargetPolicy(r.targetPolicyProvider(netpolicy.Default()))
	managed.SetRunApprovalPolicy(r.runApproval)
	managed.UseScheduleIdentities(r.stores.Access)
	slog.Info("scheduled runs use this approval policy", "min_targets", r.runApproval.MinTargets,
		"programs", r.runApproval.Programs, "ttl", r.runApproval.TTL)
	return controlmanager.NewScheduler(controlmanager.SchedulerDependencies{Schedules: schedules, Firer: managed,
		Registerer: r.metrics, Logger: componentLogger("scheduler")})
}

// newRolloutController releases rollout batches through the same service, with
// the same policies, as an apply requested through the API (ADR-085).
func (r *Runtime) newRolloutController() (*controlmanager.RolloutController, error) {
	managed, err := service.NewManagedResourceService(r.stores.ResourceHosts, r.stores.ResourceProfiles, r.stores.Operations,
		r.executionPolicyProvider(domain.ExecutionPolicy{}), r.secrets)
	if err != nil {
		return nil, err
	}
	managed.UseEnvironments(r.stores.Environments)
	managed.UseTargetPolicy(r.targetPolicyProvider(netpolicy.Default()))
	managed.SetRunApprovalPolicy(r.runApproval)
	managed.UseAgentBindings(r.stores.Agents)
	// A batch runs as whoever started or last resumed the rollout, rebuilt from storage.
	managed.UseScheduleIdentities(r.stores.Access)
	rollouts, err := managed.RolloutSource()
	if err != nil {
		return nil, err
	}
	return controlmanager.NewRolloutController(controlmanager.RolloutControllerDependencies{Rollouts: rollouts, Stepper: managed,
		Logger: componentLogger("rollout-controller")})
}

// newWorkflowController starts workflow steps through the same service, with
// the same policies, as a run submitted to the API (ADR-088).
func (r *Runtime) newWorkflowController() (*controlmanager.WorkflowController, error) {
	managed, err := service.NewManagedResourceService(r.stores.ResourceHosts, r.stores.ResourceProfiles, r.stores.Operations,
		r.executionPolicyProvider(domain.ExecutionPolicy{}), r.secrets)
	if err != nil {
		return nil, err
	}
	managed.UseEnvironments(r.stores.Environments)
	managed.UseTargetPolicy(r.targetPolicyProvider(netpolicy.Default()))
	managed.SetRunApprovalPolicy(r.runApproval)
	managed.UseAgentBindings(r.stores.Agents)
	// A step runs as whoever created or last resumed the run, rebuilt from storage.
	managed.UseScheduleIdentities(r.stores.Access)
	runs, err := managed.WorkflowRunSource()
	if err != nil {
		return nil, err
	}
	return controlmanager.NewWorkflowController(controlmanager.WorkflowControllerDependencies{Runs: runs, Stepper: managed,
		Logger: componentLogger("workflow-controller")})
}

// newDriftChecker plans assignments through the same service, with the same
// policies, as a plan requested through the API (vision F1).
func (r *Runtime) newDriftChecker() (*controlmanager.DriftChecker, error) {
	managed, err := service.NewManagedResourceService(r.stores.ResourceHosts, r.stores.ResourceProfiles, r.stores.Operations,
		r.executionPolicyProvider(domain.ExecutionPolicy{}), r.secrets)
	if err != nil {
		return nil, err
	}
	managed.UseEnvironments(r.stores.Environments)
	managed.UseTargetPolicy(r.targetPolicyProvider(netpolicy.Default()))
	managed.SetRunApprovalPolicy(r.runApproval)
	managed.UseAgentBindings(r.stores.Agents)
	// An enforce apply runs as the assignment's last editor, rebuilt from storage.
	managed.UseScheduleIdentities(r.stores.Access)
	due, err := managed.DriftCheckSource()
	if err != nil {
		return nil, err
	}
	enforce, err := managed.EnforceSource()
	if err != nil {
		return nil, err
	}
	// Catalogs of agent-local convergence are signed with the controller's
	// signing key, as agent commands are.
	signer, err := r.taskSigner(context.Background())
	if err != nil {
		return nil, fmt.Errorf("catalog signing key: %w", err)
	}
	managed.UseCatalogSigner(signer)
	if _, err := managed.CatalogSource(); err != nil {
		return nil, err
	}
	slog.Info("drift checks are on", "interval", r.driftInterval)
	return controlmanager.NewDriftChecker(controlmanager.DriftCheckerDependencies{Due: due, Checker: managed, Enforce: enforce, Enforcer: managed,
		Catalogs: managed, Registerer: r.metrics, Logger: componentLogger("drift-checker")}, r.driftInterval)
}

// NewDispatcher constructs the dispatcher of Operation targets and
// registers the Operation controller that feeds it with engine, which must
// not have started.
func (r *Runtime) NewDispatcher(engine *controlmanager.Engine) (*dispatch.Dispatcher, error) {
	if engine == nil {
		return nil, errors.New("a Control Manager engine is required for Operation execution")
	}
	if r == nil || r.stores == nil || r.stores.Operations == nil || r.stores.ResourceHosts == nil || r.stores.ResourceProfiles == nil {
		return nil, errors.New("runtime is not initialized for Operation execution")
	}
	concurrency := defaultSSHConcurrency
	workers := 4
	defaults := runtimeconfig.Defaults()
	targetLease, keepalive := defaults.Operations.TargetLease(), defaults.SSH.Keepalive()
	if snap, ok := r.configuration.Snapshot(); ok {
		concurrency = snap.Revision.Config.SSH.MaxConcurrent
		workers = snap.Revision.Config.ControlManager.Workers
		targetLease, keepalive = snap.Revision.Config.Operations.TargetLease(), snap.Revision.Config.SSH.Keepalive()
	}
	connector, err := hostaccess.NewSSHConnectorWithPolicyProvider(r.operationSecrets, r.targetPolicyProvider(netpolicy.Default()),
		concurrency, domain.MaxRunTimeout*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		return nil, fmt.Errorf("construct Operation SSH connector: %w", err)
	}
	connector.SetKeepalive(keepalive)
	operationStore, ok := r.stores.Operations.(interface {
		resource.OperationStore
		resource.DispatchRepository
		resource.OperationApprovalRepository
	})
	if !ok {
		return nil, errors.New("operation repository does not support dispatch")
	}
	operationLeases := r.stores.ResourceLeases
	if r.stores.Engine() == store.EngineSQLite {
		operationLeases = nil
	}
	var controller *controlmanager.OperationController
	var installer dispatchssh.Executor
	if r.executorDir != "" {
		// A build that is not the pinned one stops the process here.
		release, err := executor.Load(r.executorDir)
		if err != nil {
			return nil, fmt.Errorf("load executor builds: %w", err)
		}
		records, ok := any(r.stores.ResourceHosts).(resource.HostExecutorRepository)
		if !ok {
			return nil, errors.New("host repository does not store executor records")
		}
		signer, err := r.taskSigner(context.Background())
		if err != nil {
			return nil, fmt.Errorf("SSH task signing key: %w", err)
		}
		built, err := executor.NewInstaller(release, connector, records, signer)
		if err != nil {
			return nil, err
		}
		installer = built
	} else {
		slog.Warn("MACHINARCHY_EXECUTOR_DIR is not set: runs and facts on SSH hosts fail with executor_unavailable")
	}
	deps := dispatch.Dependencies{Executor: installer, LeaseTTL: targetLease, Operations: r.stores.Operations, Hosts: r.stores.ResourceHosts,
		Profiles: r.stores.ResourceProfiles, Connector: connector,
		ExecutionPolicy: r.executionPolicyProvider(domain.ExecutionPolicy{}), Logger: componentLogger("dispatcher"), Leases: operationLeases,
		Registerer: r.metrics, Slots: r.dispatchSlots(), ItemSecrets: r.itemSecrets, AgentSecrets: r.agentSecrets,
		Wake: func(key resource.OperationKey) {
			engine.Wake(controlmanager.ResourceKey{Kind: controlmanager.OperationResourceKind, WorkspaceID: key.WorkspaceID, ID: string(key.ID)})
		},
		Settle: func(ctx context.Context, key resource.OperationKey) { controller.Settle(ctx, key) }}
	if rechecker, ok := any(r.stores.ResourceHosts).(dispatch.HostRechecker); ok {
		deps.HostRechecker = rechecker
	}
	if r.agentGateway != nil {
		// Capability Operations go through the gateway (ADR-057); it hands
		// every agent result to the worker before acknowledging it.
		deps.Agents, deps.AgentBindings = r.agentGateway, r.stores.Agents
	}
	worker, err := dispatch.New(deps, workers)
	if err != nil {
		return nil, err
	}
	controller, err = controlmanager.NewOperationController(controlmanager.OperationControllerDependencies{
		Operations: operationStore, Dispatcher: worker, ExecutionPolicy: deps.ExecutionPolicy, Logger: componentLogger("operation-controller"),
		LeaseTTL: deps.LeaseTTL})
	if err != nil {
		return nil, fmt.Errorf("construct Operation controller: %w", err)
	}
	if err := engine.Register(controller, controller.Settings()); err != nil {
		return nil, err
	}
	if r.agentGateway != nil {
		r.agentGateway.SetResultHandler(worker.HandleAgentResult)
	}
	return worker, nil
}

// defaultSSHConcurrency bounds concurrent SSH sessions per connector until a
// runtime configuration snapshot provides SSH.MaxConcurrent.
const defaultSSHConcurrency = 32

// NewAPIServer constructs the API adapter. Additional readiness checks are
// included when the API and a worker run together in one process.
func (r *Runtime) NewAPIServer(
	ctx context.Context,
	cfg bootconfig.Config,
	additionalReadiness ...httpserver.ReadinessChecker,
) (*httpserver.Server, error) {
	if ctx == nil {
		return nil, errors.New("API startup context is required")
	}
	if r == nil || r.stores == nil {
		return nil, errors.New("runtime is not initialized")
	}

	sessionKeys, err := sessionkey.New(cfg.OperatorToken, cfg.SessionPreviousKeys)
	if err != nil {
		return nil, fmt.Errorf("configure session signing keys: %w", err)
	}
	// One effective lifetime for issuing and verifying sessions.
	sessionTTL := cfg.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = service.DefaultSessionTTL
	}
	throttle := cfg.LoginThrottle
	if throttle == (domain.LoginThrottlePolicy{}) {
		throttle = domain.DefaultLoginThrottlePolicy()
	}
	authService, err := service.NewAuthService(r.stores.Users, r.stores.Sessions, sessionKeys, sessionTTL,
		service.WithLoginThrottle(r.stores.LoginThrottle, throttle))
	if err != nil {
		return nil, err
	}
	if err := r.ensureOwner(ctx, cfg); err != nil {
		return nil, err
	}

	managedResources, err := service.NewManagedResourceService(r.stores.ResourceHosts, r.stores.ResourceProfiles, r.stores.Operations,
		r.executionPolicyProvider(domain.ExecutionPolicy{}), r.secrets)
	if err != nil {
		return nil, fmt.Errorf("construct managed resource application service: %w", err)
	}
	managedResources.UseEnvironments(r.stores.Environments)
	managedResources.UseTargetPolicy(r.targetPolicyProvider(netpolicy.Default()))
	managedResources.SetRunApprovalPolicy(cfg.RunApproval)
	hostChecker, err := r.newHostReconciler()
	if err != nil {
		return nil, err
	}
	managedResources.UseHostChecker(hostChecker)
	// A workflow run acts for a stored actor, so the API accepts one only with these.
	managedResources.UseScheduleIdentities(r.stores.Access)
	managedResources.UseAgentBindings(r.stores.Agents)
	managedResources.UseAuditTrail(r.stores.Audit)
	invitations, err := newInvitationService(r.stores, cfg)
	if err != nil {
		return nil, err
	}
	repositories := httpv1.Repositories{
		Invitations: invitations,
		Users:       r.stores.Users, Environments: r.stores.Environments, Access: r.stores.Access,
		Sessions: r.stores.Sessions, SessionKeys: sessionKeys, SessionTTL: sessionTTL,
		Audit: r.stores.Audit, DenialAudit: middleware.NewDenialAuditor(r.stores.AuthzDenials, r.metrics, componentLogger("denial-audit")), TokenAudit: middleware.NewTokenAuditor(r.stores.TokenRejections, r.metrics, componentLogger("token-audit")), AnchorGuard: r.anchorGuard, Configuration: r.configuration, Secrets: r.secrets, OperationData: operationData(r.stores), ManagedResources: managedResources,
		Agents:    r.stores.Agents,
		AgentKeys: agentKeyAPI(r.agentKeys),
		SignupEnabled: func() bool {
			if snapshot, ok := r.configuration.Snapshot(); ok {
				return snapshot.Revision.Config.Features.SignupEnabled
			}
			return cfg.SignupEnabled
		},
	}

	if r.agentGateway != nil {
		repositories.AgentGateway = r.agentGateway // only when present: a nil pointer in the interface is not nil
	}
	server, err := httpserver.NewServer(cfg, authService, repositories, r.stores, additionalReadiness...)
	if err != nil {
		return nil, err
	}
	server.AddMetrics(r.metrics)
	return server, nil
}

// NewControlManagerOperationsServer creates the HTTP surface used for worker
// health probes and database/process metrics without registering API routes.
func (r *Runtime) NewControlManagerOperationsServer(
	engine *controlmanager.Engine,
) (*httpserver.Server, error) {
	if r == nil || r.stores == nil {
		return nil, errors.New("runtime is not initialized")
	}
	readiness := []httpserver.ReadinessChecker{engine}
	if r.agentGateway != nil {
		readiness = append(readiness, r.agentGateway)
	}
	server, err := httpserver.NewOperationsServer(r.stores, readiness...)
	if err != nil {
		return nil, err
	}
	server.AddMetrics(r.metrics)
	return server, nil
}

// ConfigureLogging installs the common structured JSON logger.
func ConfigureLogging(level string) {
	processLogLevel.Set(parseLogLevel(level))
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout,
		&slog.HandlerOptions{Level: processLogLevel})))
}

var processLogLevel = &slog.LevelVar{}

// componentLogger is the process logger for one part of it: every line carries
// the component. The broker, delivery, gateway and gRPC packages add their own,
// so they get the process logger as it is.
func componentLogger(component string) *slog.Logger {
	return slog.Default().With("component", component)
}

func parseLogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// logLevelApplier applies logging.level of the runtime configuration. When
// pinned, the level set at start stays.
type logLevelApplier struct {
	level  *slog.LevelVar
	pinned bool
}

func (a logLevelApplier) Prepare(_ context.Context, s runtimeconfig.Snapshot) (runtimeconfig.PreparedApply, error) {
	if a.level == nil {
		return runtimeconfig.PreparedApply{}, errors.New("logger level adapter is unavailable")
	}
	if a.pinned {
		return runtimeconfig.PreparedApply{Commit: func() error { return nil }, Rollback: func() {}}, nil
	}
	next := parseLogLevel(s.Revision.Config.Logging.Level)
	previous := a.level.Level()
	return runtimeconfig.PreparedApply{Commit: func() error { a.level.Set(next); return nil }, Rollback: func() { a.level.Set(previous) }}, nil
}

func (r *Runtime) targetPolicyProvider(fallback netpolicy.Policy) func() netpolicy.Policy {
	return func() netpolicy.Policy {
		snapshot, ok := r.snapshots.Current()
		if !ok {
			return fallback
		}
		cfg := snapshot.Revision.Config.SSH
		allowed, err := netpolicy.ParsePrefixes(strings.Join(cfg.AllowedCIDRs, ","))
		if err != nil {
			slog.Warn("parse allowed CIDRs", "error", err)
		}
		denied, err := netpolicy.ParsePrefixes(strings.Join(cfg.DeniedCIDRs, ","))
		if err != nil {
			slog.Warn("parse denied CIDRs", "error", err)
		}
		ports := make([]uint16, 0, len(cfg.AllowedPorts))
		for _, port := range cfg.AllowedPorts {
			if port < 1 || port > int(^uint16(0)) {
				slog.Warn("invalid allowed port: must be between 1 and 65535",
					"port", port,
				)
				continue
			}

			ports = append(ports, uint16(port))
		}
		return netpolicy.Policy{AllowPrivate: cfg.AllowPrivate, AllowLoopback: cfg.AllowLoopback, Allow: allowed, Deny: denied, AllowedPorts: ports, DialTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}
	}
}
func (r *Runtime) executionPolicyProvider(fallback domain.ExecutionPolicy) func() domain.ExecutionPolicy {
	return func() domain.ExecutionPolicy {
		snapshot, ok := r.snapshots.Current()
		if !ok {
			return fallback
		}
		policy, err := domain.NewExecutionPolicy(snapshot.Revision.Config.Operations.Enabled, snapshot.Revision.Config.Operations.AllowedPrograms)
		if err != nil {
			return domain.ExecutionPolicy{}
		}
		return policy
	}
}

func wrapCloseError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", operation, err)
}

// ensureOwner creates the configured bootstrap owner when the default workspace
// has none. Without bootstrap credentials it only warns, because every
// self-registered account starts as a read-only member.
func (r *Runtime) ensureOwner(parent context.Context, cfg bootconfig.Config) error {
	if parent == nil {
		return errors.New("owner bootstrap context is required")
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()

	admin := cfg.BootstrapAdmin
	if admin.Password != "" {
		created, err := service.BootstrapOwner(ctx, r.stores.Users, admin.Username, admin.Email, admin.Password)
		if err != nil {
			return fmt.Errorf("bootstrap workspace owner: %w", err)
		}
		if created {
			slog.Info("bootstrap workspace owner created", "username", admin.Username)
		}
		return nil
	}
	owners, err := r.stores.Users.CountWorkspaceOwners(ctx, domain.DefaultWorkspaceID)
	if err != nil {
		return fmt.Errorf("check workspace owners: %w", err)
	}
	if owners == 0 {
		slog.Warn("no workspace owner exists; set MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD to create one")
	}
	return nil
}

// AgentGateway returns the configured gateway, or nil.
func (r *Runtime) AgentGateway() *agentgateway.Gateway { return r.agentGateway }

// operationData returns the Operation data store for the rewrap endpoint.
func operationData(stores *store.Stores) secretapi.OperationDataRewrapper {
	if r, ok := stores.Operations.(secretapi.OperationDataRewrapper); ok {
		return r
	}
	return nil
}

// taskSigner returns the controller's signing key, which signs SSH tasks as it
// signs agent commands (ADR-075 §3). Without an agent gateway in this process
// the key is loaded, or created on first use, here.
func (r *Runtime) taskSigner(ctx context.Context) (crypto.Signer, error) {
	if r.agentGateway != nil {
		return r.agentKeys.Signer(), nil
	}
	if r.taskKeys == nil {
		keys, err := agentkeys.New(r.stores.Agents, r.secrets, componentLogger("agent-keys"))
		if err != nil {
			return nil, err
		}
		if err := keys.Ensure(ctx, r.signingSeed); err != nil {
			return nil, err
		}
		r.taskKeys = keys
		// Follow activations made through another replica.
		watchCtx, cancel := context.WithCancel(context.Background())
		stopConfig := r.configCancel
		r.configCancel = func() { cancel(); stopConfig() }
		r.configWG.Add(1)
		go func() {
			defer r.configWG.Done()
			keys.Run(watchCtx, agentkeys.DefaultRefreshInterval)
		}()
	}
	return r.taskKeys.Signer(), nil
}
