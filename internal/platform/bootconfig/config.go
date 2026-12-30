// Package bootconfig provides configuration parsing and validation for the application.
package bootconfig

import (
	"errors"
	"fmt"
	"strings"
	"time"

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
		return errors.New("MACHINARCHY_ENVIRONMENT must be development or production")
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

// Load reads the configuration from environment variables, applies defaults, and validates the configuration values. It returns a Config struct, or Mistakes that name every wrong setting.
func Load() (Config, error) {
	return loadWithGetter(GetEnv, false)
}

// loadWithGetter reads every topic and goes on after a mistake, so that a
// server that cannot start says everything that is wrong at once. servesAPI
// adds what only a process with the API needs.
func loadWithGetter(get getter, servesAPI bool) (Config, error) {
	var cfg Config
	var wrong Mistakes
	// First, because other topics depend on the environment.
	wrong.add(cfg.loadProcess(get))
	wrong.add(cfg.loadListeners(get))
	wrong.add(cfg.loadHTTP(get, servesAPI))
	wrong.add(cfg.loadDatabase(get))
	wrong.add(cfg.loadSignIn(get))
	wrong.add(cfg.loadEncryption(get))
	wrong.add(cfg.loadBootstrapAdmin(get))
	wrong.add(cfg.loadMail(get))
	wrong.add(cfg.loadAnchor(get))
	wrong.add(cfg.loadUpkeep(get))
	wrong.add(cfg.loadSSH(get))
	wrong.add(cfg.loadExecution(get))
	wrong.add(cfg.loadAgentGateway(get))
	if len(wrong) > 0 {
		return Config{}, wrong
	}
	return cfg, nil
}

// loadProcess reads the environment, the log level and what else holds for the
// whole process.
func (c *Config) loadProcess(get getter) error {
	var wrong Mistakes
	c.Environment = Environment(strings.ToLower(get("MACHINARCHY_ENVIRONMENT", string(Production))))
	if err := c.Environment.Validate(); err != nil {
		wrong.add(err)
		// Nothing starts now. Development asks for the least, so no other
		// setting is called wrong because of this one.
		c.Environment = Development
	}
	c.LogLevel = strings.ToLower(get("MACHINARCHY_LOG_LEVEL", "info"))
	c.LogLevelPinned = get("MACHINARCHY_LOG_LEVEL") != ""
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		wrong.add(errors.New("MACHINARCHY_LOG_LEVEL must be debug, info, warn or error"))
	}
	// One budget for stopping every component (AUDIT Q-01). Keep it below the
	// orchestrator's grace period (Docker stop_grace_period, Kubernetes
	// terminationGracePeriodSeconds) so SIGKILL never lands mid-write.
	var err error
	c.ShutdownTimeout, err = durationSetting(get, "MACHINARCHY_SHUTDOWN_TIMEOUT", 25*time.Second, 5*time.Second, 10*time.Minute)
	wrong.add(err)
	// Secure by default (AUDIT S-03): the environment defaults to production
	// (secure cookies, mandatory CORS origins and database TLS) and public
	// self-registration is off everywhere. Every new account joins the shared
	// workspace as a reader, which exposes the whole inventory, so signup must
	// be an explicit decision even in development.
	c.SignupEnabled, err = boolSetting(get, "MACHINARCHY_SIGNUP_ENABLED", false)
	wrong.add(err)
	return wrong.err()
}

// loadUpkeep reads how long things are kept and how often they are looked at
// again.
func (c *Config) loadUpkeep(get getter) error {
	var wrong Mistakes
	var err error
	c.RunOutputRetention, err = loadRunOutputRetention(get)
	wrong.add(err)
	c.RunOutputRetentionSet = strings.TrimSpace(get("MACHINARCHY_RUN_OUTPUT_RETENTION")) != ""
	c.WorkRetention, err = loadWorkRetention(get)
	wrong.add(err)
	c.FactsRefreshInterval, err = loadFactsRefreshInterval(get)
	wrong.add(err)
	c.FactsRefreshSSH, err = loadFactsRefreshSSH(get)
	wrong.add(err)
	c.FactsHistoryRetention, err = loadFactsHistoryRetention(get)
	wrong.add(err)
	c.PackagesRefreshInterval, err = loadPackagesRefreshInterval(get)
	wrong.add(err)
	c.DriftCheckInterval, err = loadDriftCheckInterval(get)
	wrong.add(err)
	return wrong.err()
}

// loadExecution reads what programs may run and which runs wait for approval.
func (c *Config) loadExecution(get getter) error {
	var wrong Mistakes
	enabled, err := boolSetting(get, "MACHINARCHY_EXECUTION_ENABLED", false)
	wrong.add(err)
	c.Execution, err = domain.NewExecutionPolicy(enabled, strings.Split(get("MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS"), ","))
	if err != nil {
		wrong.add(fmt.Errorf("MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS: %w", err))
	}
	c.RunApproval, err = loadRunApproval(get)
	wrong.add(err)
	return wrong.err()
}
