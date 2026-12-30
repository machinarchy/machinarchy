// Package bootconfig provides configuration parsing and validation for the application.
package bootconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/slots"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// Environment represents the execution environment (e.g., development, production).
type Environment string

// Supported execution environments.
const (
	Development Environment = "development"
	Production  Environment = "production"
)

// Validate checks if the Environment value is valid (either Development or Production).
func (e Environment) Validate() error {
	switch e {
	case Development, Production:
		return nil
	default:
		return fmt.Errorf("MACHINARCHY_ENVIRONMENT must be 'development' or 'production' (got: %q)", e)
	}
}

// Config holds the overall application configuration, including server settings, database configuration, and other operational parameters.
type Config struct {
	ListenAddr        string
	MetricsListenAddr string // address of the metrics listener, MetricsOnAPIPort or empty; read it through MetricsAddr and ServeMetricsOnAPI
	APIDocsEnabled    bool   // serve /openapi.json and /scalar
	PprofEnabled      bool   // serve /debug/pprof/ on MetricsListenAddr only (MACHINARCHY_PPROF_ENABLED)
	Environment       Environment
	SignupEnabled     bool
	// SessionSigningKey signs login sessions (MACHINARCHY_SESSION_SIGNING_KEY,
	// before that MACHINARCHY_OPERATOR_TOKEN).
	SessionSigningKey string
	// SessionTTL is a login session's lifetime (MACHINARCHY_SESSION_TTL).
	SessionTTL time.Duration
	// SessionPreviousKeys are earlier values of SessionSigningKey,
	// accepted only to verify sessions signed before a rotation (S-08).
	SessionPreviousKeys []string
	// OwnerSecondFactorRequired limits an owner without a second factor to
	// setting one up (MACHINARCHY_OWNER_SECOND_FACTOR, ADR-123).
	OwnerSecondFactorRequired bool
	// LoginThrottle limits failed logins (MACHINARCHY_LOGIN_*, AUDIT S-09).
	LoginThrottle domain.LoginThrottlePolicy
	// KMSProvider is the Secret Store's root of trust
	// (MACHINARCHY_KMS_PROVIDER): "local" (built in, the default) for now;
	// external KMS providers are added as optional adapters.
	KMSProvider            string
	EncryptionSecret       string
	EncryptionKeyID        string
	EncryptionPreviousKeys map[string]string
	LogLevel               string
	// LogLevelPinned reports that MACHINARCHY_LOG_LEVEL was set, so this
	// process keeps LogLevel whatever the runtime configuration says.
	LogLevelPinned  bool
	ShutdownTimeout time.Duration
	Database        DatabaseConfig
	BootstrapAdmin  BootstrapAdminConfig
	// Mail is the optional outgoing mail setup for invitations (ADR-060).
	Mail MailConfig
	// AuditAnchor sends audit head hashes outside the database (ADR-063).
	AuditAnchor AuditAnchorConfig
	// RunOutputRetention clears the stored output of finished runs older than
	// this (ADR-066); 0 keeps it forever.
	RunOutputRetention time.Duration
	// RunOutputRetentionSet reports that MACHINARCHY_RUN_OUTPUT_RETENTION was
	// given; without it a new database has a default of its own (ADR-119).
	RunOutputRetentionSet bool
	// WorkRetention deletes finished work after its age (ADR-119).
	WorkRetention WorkRetentionConfig
	// FactsRefreshInterval keeps the facts of agent Hosts no older than this;
	// 0 turns the refresh off.
	FactsRefreshInterval time.Duration
	// FactsRefreshSSH also refreshes SSH Hosts at that interval.
	FactsRefreshSSH bool
	// FactsHistoryRetention prunes fact history entries older than this; zero
	// keeps them up to the bound per Host.
	FactsHistoryRetention time.Duration
	// PackagesRefreshInterval keeps the package inventory of agent Hosts no
	// older than this; 0 turns the refresh off.
	PackagesRefreshInterval time.Duration
	// DriftCheckInterval is how often config assignments in detect mode are
	// observed again; 0 turns the checks off.
	DriftCheckInterval time.Duration
	// RunApproval says which runs wait for a second owner's approval (ADR-066).
	RunApproval     domain.RunApprovalPolicy
	SSHTargetPolicy netpolicy.Policy
	// SSHHostKeyPolicy is the host-key trust policy for Access Profiles that
	// do not set one: tofu, approve or pinned (AUDIT/10b §2).
	SSHHostKeyPolicy string
	Execution        domain.ExecutionPolicy
	// ExecutorDir holds the pinned executor builds uploaded to SSH Hosts
	// (MACHINARCHY_EXECUTOR_DIR, ADR-075 §2); empty turns the upload off.
	ExecutorDir string
	// HostProbeSlots bounds concurrent Host checks in one Control Manager;
	// zero takes the default.
	HostProbeSlots int
	AgentGateway   AgentGatewayConfig
	// HTTP holds the API listener's request handling settings.
	HTTP HTTPConfig
}

// KMSProviderLocal is the built-in key provider: root keys derived from
// MACHINARCHY_ENCRYPTION_SECRET[_FILE] and the keyring file.
const KMSProviderLocal = "local"

// Load reads the configuration from environment variables, applies defaults, and validates the configuration values. It returns a Config struct or an error if validation fails.
func Load() (Config, error) {
	return load()
}

func load() (Config, error) {
	return loadWithGetter(GetEnv)
}

//nolint:gocognit // predates the limit; split when next reworked
func loadWithGetter(get func(string, ...string) string) (Config, error) {
	cfg := Config{
		ListenAddr:  get("MACHINARCHY_LISTEN_ADDR", ":8080"),
		Environment: Environment(strings.ToLower(get("MACHINARCHY_ENVIRONMENT", string(Production)))),
		LogLevel:    strings.ToLower(get("MACHINARCHY_LOG_LEVEL", "info")),
	}
	cfg.LogLevelPinned = get("MACHINARCHY_LOG_LEVEL") != ""

	// Structural Domain Validation
	if err := cfg.Environment.Validate(); err != nil {
		return Config{}, err
	}

	// One budget for stopping every component (AUDIT Q-01). Keep it below the
	// orchestrator's grace period (Docker stop_grace_period, Kubernetes
	// terminationGracePeriodSeconds) so SIGKILL never lands mid-write.
	shutdownTimeout, err := parseDurationBounds(get("MACHINARCHY_SHUTDOWN_TIMEOUT", "25s"), "MACHINARCHY_SHUTDOWN_TIMEOUT", false)
	if err != nil {
		return Config{}, err
	}
	if shutdownTimeout < 5*time.Second || shutdownTimeout > 10*time.Minute {
		return Config{}, errors.New("MACHINARCHY_SHUTDOWN_TIMEOUT must be between 5s and 10m")
	}
	cfg.ShutdownTimeout = shutdownTimeout

	// Secure by default (AUDIT S-03): the environment defaults to production
	// (secure cookies, mandatory CORS origins and database TLS) and public
	// self-registration is off everywhere. Every new account joins the shared
	// workspace as a reader, which exposes the whole inventory, so signup must
	// be an explicit decision even in development.
	signupEnabled, err := strconv.ParseBool(get("MACHINARCHY_SIGNUP_ENABLED", "false"))
	if err != nil {
		return Config{}, errors.New("MACHINARCHY_SIGNUP_ENABLED must be true or false")
	}
	cfg.SignupEnabled = signupEnabled

	if cfg.Database, err = loadDatabaseTarget(get); err != nil {
		return Config{}, err
	}
	if err := cfg.Database.Engine.Validate(); err != nil {
		return Config{}, err
	}

	if err := validateListenAddr(cfg.ListenAddr); err != nil {
		return Config{}, err
	}

	// Operational endpoints on the public listener (AUDIT S-17). The API
	// reference loads a third-party script and the spec maps every route, so
	// both are off in production unless enabled. In production the API port
	// serves no metrics either, unless MACHINARCHY_METRICS_LISTEN_ADDR says so.
	apiDocsDefault := "false"
	if cfg.Environment == Development {
		apiDocsDefault = "true"
	}
	apiDocsEnabled, err := strconv.ParseBool(get("MACHINARCHY_API_DOCS_ENABLED", apiDocsDefault))
	if err != nil {
		return Config{}, errors.New("MACHINARCHY_API_DOCS_ENABLED must be true or false")
	}
	cfg.APIDocsEnabled = apiDocsEnabled
	cfg.MetricsListenAddr = get("MACHINARCHY_METRICS_LISTEN_ADDR", "")
	if address := cfg.MetricsAddr(); address != "" {
		if err := validateMetricsListenAddr(address, cfg.ListenAddr); err != nil {
			return Config{}, err
		}
	}
	pprofEnabled, err := strconv.ParseBool(get("MACHINARCHY_PPROF_ENABLED", "false"))
	if err != nil {
		return Config{}, errors.New("MACHINARCHY_PPROF_ENABLED must be true or false")
	}
	if pprofEnabled && cfg.MetricsAddr() == "" {
		return Config{}, errors.New("MACHINARCHY_PPROF_ENABLED requires MACHINARCHY_METRICS_LISTEN_ADDR with an address of its own: profiling is never served on the API listener")
	}
	cfg.PprofEnabled = pprofEnabled

	httpConfig, err := loadHTTP(get)
	if err != nil {
		return Config{}, err
	}
	if err := httpConfig.Validate(); err != nil {
		return Config{}, err
	}
	cfg.HTTP = httpConfig

	// Configuration loading returns errors to the caller; it must never exit the
	// process or silently substitute a predictable signing/encryption secret.
	if cfg.SessionSigningKey, cfg.SessionPreviousKeys, err = loadSessionKeys(get); err != nil {
		return Config{}, err
	}
	sessionTTL, err := parseDurationBounds(get("MACHINARCHY_SESSION_TTL", "24h"), "MACHINARCHY_SESSION_TTL", false)
	if err != nil {
		return Config{}, err
	}
	if sessionTTL < 5*time.Minute || sessionTTL > 7*24*time.Hour {
		return Config{}, errors.New("MACHINARCHY_SESSION_TTL must be between 5m and 168h")
	}
	cfg.SessionTTL = sessionTTL
	if cfg.OwnerSecondFactorRequired, err = loadOwnerSecondFactorRequired(get); err != nil {
		return Config{}, err
	}
	throttle := domain.DefaultLoginThrottlePolicy()
	if throttle.FreeFailures, err = strconv.Atoi(get("MACHINARCHY_LOGIN_FREE_FAILURES", strconv.Itoa(throttle.FreeFailures))); err != nil {
		return Config{}, errors.New("MACHINARCHY_LOGIN_FREE_FAILURES must be a number")
	}
	if throttle.IPMaxFailures, err = strconv.Atoi(get("MACHINARCHY_LOGIN_IP_MAX_FAILURES", strconv.Itoa(throttle.IPMaxFailures))); err != nil {
		return Config{}, errors.New("MACHINARCHY_LOGIN_IP_MAX_FAILURES must be a number")
	}
	if throttle.AccountMaxFailures, err = strconv.Atoi(get("MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES", strconv.Itoa(throttle.AccountMaxFailures))); err != nil {
		return Config{}, errors.New("MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES must be a number")
	}
	if throttle.MaxDelay, err = parseDurationBounds(get("MACHINARCHY_LOGIN_MAX_BACKOFF", throttle.MaxDelay.String()), "MACHINARCHY_LOGIN_MAX_BACKOFF", false); err != nil {
		return Config{}, err
	}
	if throttle.Window, err = parseDurationBounds(get("MACHINARCHY_LOGIN_FAILURE_WINDOW", throttle.Window.String()), "MACHINARCHY_LOGIN_FAILURE_WINDOW", false); err != nil {
		return Config{}, err
	}
	if err := throttle.Validate(); err != nil {
		return Config{}, fmt.Errorf("MACHINARCHY_LOGIN_*: free failures 1-100, max backoff 1s-24h, network failures 1-10000, account failures free failures-100000, window 1m-24h: %w", err)
	}
	cfg.LoginThrottle = throttle
	cfg.KMSProvider = strings.ToLower(strings.TrimSpace(get("MACHINARCHY_KMS_PROVIDER", KMSProviderLocal)))
	if cfg.KMSProvider != KMSProviderLocal {
		return Config{}, fmt.Errorf("MACHINARCHY_KMS_PROVIDER=%q is not available in this build; use %q (the built-in provider)", cfg.KMSProvider, KMSProviderLocal)
	}
	cfg.EncryptionSecret = GetEnv("MACHINARCHY_ENCRYPTION_SECRET")
	if keyFile := strings.TrimSpace(get("MACHINARCHY_ENCRYPTION_SECRET_FILE")); keyFile != "" {
		data, err := readSecretFile(keyFile, "MACHINARCHY_ENCRYPTION_SECRET_FILE")
		if err != nil {
			return Config{}, err
		}
		fileKey := strings.TrimSpace(string(data))
		if cfg.EncryptionSecret != "" && cfg.EncryptionSecret != fileKey {
			return Config{}, errors.New("MACHINARCHY_ENCRYPTION_SECRET and MACHINARCHY_ENCRYPTION_SECRET_FILE have different values; keep one")
		}
		cfg.EncryptionSecret = fileKey
	}
	cfg.EncryptionKeyID = strings.TrimSpace(get("MACHINARCHY_ENCRYPTION_KEY_ID", "bootstrap-v1"))
	// Stored key IDs are "local:<id>" in a 128-character column, and ":"
	// separates a provider from its key (Phase 16).
	if cfg.EncryptionKeyID == "" || len(cfg.EncryptionKeyID) > 128-len("local:") || strings.ContainsAny(cfg.EncryptionKeyID, " \t\r\n:") {
		return Config{}, errors.New("MACHINARCHY_ENCRYPTION_KEY_ID must be a non-empty identifier of at most 122 characters without whitespace or ':'")
	}
	cfg.EncryptionPreviousKeys = map[string]string{}
	if ringFile := strings.TrimSpace(get("MACHINARCHY_ENCRYPTION_KEYRING_FILE")); ringFile != "" {
		raw, err := readSecretFile(ringFile, "MACHINARCHY_ENCRYPTION_KEYRING_FILE")
		if err != nil {
			return Config{}, err
		}
		if err = json.Unmarshal(raw, &cfg.EncryptionPreviousKeys); err != nil {
			return Config{}, errors.New("encryption keyring file must contain a JSON object of key identifiers and values")
		}
		for id, key := range cfg.EncryptionPreviousKeys {
			if id == "" || id == cfg.EncryptionKeyID || len(id) > 128 || len([]byte(key)) < 32 || strings.ContainsAny(id+key, " \t\r\n") {
				return Config{}, errors.New("encryption keyring contains an invalid previous key entry")
			}
		}
	}
	if cfg.EncryptionSecret == "" {
		return Config{}, errors.New("MACHINARCHY_ENCRYPTION_SECRET or MACHINARCHY_ENCRYPTION_SECRET_FILE is required and must be managed independently of the JWT signing secret")
	}
	if len([]byte(cfg.EncryptionSecret)) < 32 || strings.ContainsAny(cfg.EncryptionSecret, " \t\r\n") {
		return Config{}, errors.New("MACHINARCHY_ENCRYPTION_SECRET must be at least 32 bytes with no whitespace")
	}

	if cfg.BootstrapAdmin, err = loadBootstrapAdmin(get); err != nil {
		return Config{}, err
	}
	if err := cfg.BootstrapAdmin.Validate(); err != nil {
		return Config{}, err
	}

	mail, err := loadMail(get)
	if err != nil {
		return Config{}, err
	}
	if err := mail.Validate(); err != nil {
		return Config{}, err
	}
	cfg.Mail = mail

	anchor, err := loadAuditAnchor(get)
	if err != nil {
		return Config{}, err
	}
	anchor = anchor.WithDefaults()
	if err := anchor.Validate(cfg.Environment); err != nil {
		return Config{}, err
	}
	cfg.AuditAnchor = anchor

	retention, err := loadRunOutputRetention(get)
	if err != nil {
		return Config{}, err
	}
	cfg.RunOutputRetention = retention
	cfg.RunOutputRetentionSet = strings.TrimSpace(get("MACHINARCHY_RUN_OUTPUT_RETENTION")) != ""
	if cfg.WorkRetention, err = loadWorkRetention(get); err != nil {
		return Config{}, err
	}

	factsRefresh, err := loadFactsRefreshInterval(get)
	if err != nil {
		return Config{}, err
	}
	cfg.FactsRefreshInterval = factsRefresh
	if cfg.FactsRefreshSSH, err = loadFactsRefreshSSH(get); err != nil {
		return Config{}, err
	}

	if cfg.FactsHistoryRetention, err = loadFactsHistoryRetention(get); err != nil {
		return Config{}, err
	}

	if cfg.PackagesRefreshInterval, err = loadPackagesRefreshInterval(get); err != nil {
		return Config{}, err
	}

	if cfg.DriftCheckInterval, err = loadDriftCheckInterval(get); err != nil {
		return Config{}, err
	}

	approval, err := loadRunApproval(get)
	if err != nil {
		return Config{}, err
	}
	cfg.RunApproval = approval

	targetPolicy, err := loadSSHTargetPolicy(get)
	if err != nil {
		return Config{}, err
	}
	// ADR-099: production states where Hosts may be reached. 0.0.0.0/0,::/0 means
	// every public address is intended.
	if cfg.Environment == Production && len(targetPolicy.Allow) == 0 {
		return Config{}, errors.New("MACHINARCHY_SSH_ALLOWED_CIDRS is required in production: list the networks Hosts may be reached on (0.0.0.0/0 and ::/0 for every public address)")
	}
	cfg.SSHTargetPolicy = targetPolicy
	// Development pins the keys seen on first contact; production waits for
	// an owner to approve them. ca needs per-profile keys, so it is not a
	// deployment default.
	hostKeyDefault := "approve"
	if cfg.Environment == Development {
		hostKeyDefault = "tofu"
	}
	cfg.SSHHostKeyPolicy = strings.ToLower(get("MACHINARCHY_SSH_HOST_KEY_POLICY", hostKeyDefault))
	switch cfg.SSHHostKeyPolicy {
	case "tofu", "approve", "pinned":
	default:
		return Config{}, errors.New("MACHINARCHY_SSH_HOST_KEY_POLICY must be tofu, approve or pinned")
	}

	probeSlots, err := strconv.Atoi(get("MACHINARCHY_HOST_PROBE_SLOTS", strconv.Itoa(slots.DefaultProbe)))
	if err != nil || slots.Check(slots.Probe, probeSlots) != nil {
		return Config{}, fmt.Errorf("MACHINARCHY_HOST_PROBE_SLOTS must be a number from 1 to %d", slots.Max)
	}
	cfg.HostProbeSlots = probeSlots
	cfg.ExecutorDir = strings.TrimSpace(get("MACHINARCHY_EXECUTOR_DIR", ""))
	if cfg.ExecutorDir != "" && !filepath.IsAbs(cfg.ExecutorDir) {
		return Config{}, errors.New("MACHINARCHY_EXECUTOR_DIR must be an absolute path")
	}

	executionEnabled, err := strconv.ParseBool(get("MACHINARCHY_EXECUTION_ENABLED", "false"))
	if err != nil {
		return Config{}, errors.New("MACHINARCHY_EXECUTION_ENABLED must be true or false")
	}
	execution, err := domain.NewExecutionPolicy(executionEnabled,
		strings.Split(get("MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS"), ","))
	if err != nil {
		return Config{}, fmt.Errorf("MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS: %w", err)
	}
	cfg.Execution = execution

	if cfg.AgentGateway, err = loadAgentGateway(get); err != nil {
		return Config{}, err
	}
	cfg.AgentGateway = cfg.AgentGateway.WithDefaults().WithClientCertDefault(cfg.Environment)
	if err := cfg.AgentGateway.Validate(cfg.Environment); err != nil {
		return Config{}, err
	}
	// The public URL names the address for agents also where no mail is set up.
	cfg.AgentGateway = cfg.AgentGateway.WithURLFrom(get("MACHINARCHY_PUBLIC_URL"))

	// Log System Levels Check
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, errors.New("MACHINARCHY_LOG_LEVEL must be debug, info, warn, or error")
	}

	// Connect Downstream Storage Optimization Filters
	if cfg.Database, err = cfg.Database.loadTuning(get); err != nil {
		return Config{}, err
	}
	if err := cfg.Database.Validate(cfg.Environment); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
