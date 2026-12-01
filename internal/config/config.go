// Package config provides configuration parsing and validation for the application.
package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nkeys"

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

// DatabaseEngine represents the type of database engine used (e.g., SQLite, Postgres).
type DatabaseEngine string

// Supported database engines.
const (
	SQLite   DatabaseEngine = "sqlite"   // SQLite is the default database engine for local development and testing.
	Postgres DatabaseEngine = "postgres" // Postgres is the recommended database engine for production deployments, offering better performance and scalability.
)

// Validate checks if the DatabaseEngine value is valid (either SQLite or Postgres).
func (de DatabaseEngine) Validate() error {
	switch de {
	case SQLite, Postgres:
		return nil
	default:
		return fmt.Errorf("MACHINARCHY_DATABASE_ENGINE must be 'sqlite' or 'postgres' (got: %q)", de)
	}
}

// DatabaseConfig holds the configuration for the database connection.
type DatabaseConfig struct {
	Engine          DatabaseEngine
	Path            string
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnectTimeout  time.Duration
	// MigrationTimeout bounds schema migrations at startup. A migration that
	// rewrites a table takes time proportional to the data.
	MigrationTimeout time.Duration
}

// Config holds the overall application configuration, including server settings, database configuration, and other operational parameters.
type Config struct {
	ListenAddr        string
	MetricsListenAddr string // when set, /metrics is served only here, not on ListenAddr
	APIDocsEnabled    bool   // serve /openapi.json and /scalar
	Environment       Environment
	SignupEnabled     bool
	OperatorToken     string
	// SessionTTL is a login session's lifetime (MACHINARCHY_SESSION_TTL).
	SessionTTL time.Duration
	// SessionPreviousKeys are earlier MACHINARCHY_OPERATOR_TOKEN values,
	// accepted only to verify sessions signed before a rotation (S-08).
	SessionPreviousKeys []string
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
	ShutdownTimeout        time.Duration
	Database               DatabaseConfig
	BootstrapAdmin         BootstrapAdminConfig
	// Mail is the optional outgoing mail setup for invitations (ADR-060).
	Mail MailConfig
	// AuditAnchor sends audit head hashes outside the database (ADR-063).
	AuditAnchor AuditAnchorConfig
	// RunOutputRetention clears the stored output of finished runs older than
	// this (ADR-066); 0 keeps it forever.
	RunOutputRetention time.Duration
	// RunApproval says which runs wait for a second owner's approval (ADR-066).
	RunApproval     domain.RunApprovalPolicy
	SSHTargetPolicy netpolicy.Policy
	// SSHHostKeyPolicy is the host-key trust policy for Access Profiles that
	// do not set one: tofu, approve or pinned (AUDIT/10b §2).
	SSHHostKeyPolicy string
	Execution        domain.ExecutionPolicy
	AgentGateway     AgentGatewayConfig
	// HTTP holds the API listener's request handling settings.
	HTTP HTTPConfig
}

// HTTPConfig holds the API listener's request handling settings (AUDIT
// S-10). A zero value means the defaults; the API server requires
// CORSAllowedOrigins in production.
type HTTPConfig struct {
	// CORSAllowedOrigins are the browser origins allowed to call the API
	// (MACHINARCHY_CORS_ALLOWED_ORIGINS).
	CORSAllowedOrigins []string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is
	// believed (MACHINARCHY_TRUSTED_PROXIES). Empty: the peer address is the
	// client.
	TrustedProxies []netip.Prefix
	// RateLimitRPS and RateLimitBurst size each client's token bucket
	// (MACHINARCHY_RATE_LIMIT_RPS, MACHINARCHY_RATE_LIMIT_BURST).
	RateLimitRPS   float64
	RateLimitBurst int
	// MaxBodyBytes caps a request body (MACHINARCHY_HTTP_MAX_BODY_BYTES).
	MaxBodyBytes int64
	// RequestTimeout bounds one /api request (MACHINARCHY_HTTP_REQUEST_TIMEOUT).
	RequestTimeout time.Duration
}

// KMSProviderLocal is the built-in key provider: root keys derived from
// MACHINARCHY_ENCRYPTION_SECRET[_FILE] and the keyring file.
const KMSProviderLocal = "local"

// HTTP defaults.
const (
	DefaultRateLimitRPS       = 20
	DefaultRateLimitBurst     = 30
	DefaultMaxBodyBytes       = 1 << 20
	DefaultHTTPRequestTimeout = 25 * time.Second
	// MaxHTTPRequestTimeout keeps the deadline under the listener's write
	// timeout, which is derived from it.
	MaxHTTPRequestTimeout = 5 * time.Minute
)

// DevelopmentCORSOrigins are allowed outside production when none are set:
// the web console's dev server.
var DevelopmentCORSOrigins = []string{"http://localhost:5173", "http://127.0.0.1:5173"}

// WithDefaults fills unset fields with the defaults.
// StatementTimeout is the database statement limit for this request
// deadline: 5 s less, so the database gives up before the response is
// abandoned, and never below half the deadline (AUDIT Q-20).
func (h HTTPConfig) StatementTimeout() time.Duration {
	deadline := h.WithDefaults().RequestTimeout
	return max(deadline-5*time.Second, deadline/2)
}

func (h HTTPConfig) WithDefaults() HTTPConfig {
	if h.RateLimitRPS == 0 {
		h.RateLimitRPS = DefaultRateLimitRPS
	}
	if h.RateLimitBurst == 0 {
		h.RateLimitBurst = DefaultRateLimitBurst
	}
	if h.MaxBodyBytes == 0 {
		h.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if h.RequestTimeout == 0 {
		h.RequestTimeout = DefaultHTTPRequestTimeout
	}
	return h
}

// BrokerEngine selects the controller-internal message broker behind the
// agent gateway (ADR-059), like DatabaseEngine selects the store.
type BrokerEngine string

// Broker engines.
const (
	BrokerNATS     BrokerEngine = "nats"
	BrokerMemory   BrokerEngine = "memory"
	BrokerRabbitMQ BrokerEngine = "rabbitmq"
)

// BrokerConfig is MACHINARCHY_BROKER_*. An empty Engine means no broker and
// therefore no agent gateway.
type BrokerConfig struct {
	Engine   BrokerEngine
	NATS     NATSConfig
	RabbitMQ RabbitMQConfig
}

// NATSConfig is MACHINARCHY_BROKER_NATS_*.
type NATSConfig struct {
	URL             string
	CredentialsFile string
	CAFile          string
	CertFile        string
	KeyFile         string
	// Account and AccountSigningKey enable per-agent NATS user JWTs (operator
	// mode, AUDIT M-10). Required in production.
	Account           string
	AccountSigningKey []byte // nkey seed (SA...)
}

// RabbitMQConfig is MACHINARCHY_BROKER_RABBITMQ_*.
type RabbitMQConfig struct {
	URL    string
	CAFile string
}

// AgentGatewayConfig enables the controller side of the agent protocol. The
// gateway is off unless a broker engine is set.
type AgentGatewayConfig struct {
	Broker BrokerConfig
	// SigningKeySeed is imported into the Secret Store once, then unused
	// (MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE, optional).
	SigningKeySeed  []byte
	EnrollmentToken string
	LeaseTTL        time.Duration
	Heartbeat       time.Duration
	// AgentJWTTTL is the per-agent broker credential lifetime (NATS only).
	AgentJWTTTL time.Duration
	// GRPCAddr is the listen address of the agent-facing gRPC service
	// (MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR, ADR-059). Empty: not served.
	// GRPCCertFile and GRPCKeyFile terminate TLS on it; production requires
	// them.
	GRPCAddr     string
	GRPCCertFile string
	GRPCKeyFile  string
}

// Enabled reports whether the gateway is configured.
func (c AgentGatewayConfig) Enabled() bool { return c.Broker.Engine != "" }

// BootstrapAdminConfig describes the optional first owner account. The account is
// only created when the default workspace has no owner, so leaving the password
// configured after the first start is harmless but unnecessary.
type BootstrapAdminConfig struct {
	Username string
	Email    string
	Password string
}

// MailConfig is the optional SMTP setup used to email member invitations. Mail
// is on only when Host is set. The password comes from a 0600 file (or the
// environment, like the bootstrap password) and is never read back by the API.
type MailConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	// TLS is "starttls" (default), "tls" (implicit TLS) or "none" (loopback only).
	TLS string
	// PublicURL is the address of this server that invitees are told to use.
	PublicURL string
}

// Enabled reports whether mail delivery is configured.
func (m MailConfig) Enabled() bool { return m.Host != "" }

// Load reads the configuration from environment variables, applies defaults, and validates the configuration values. It returns a Config struct or an error if validation fails.
func Load() (Config, error) {
	return load()
}

// LoadWithOptions loads immutable bootstrap settings with precedence flags,
// environment, file, then defaults. Secret values are never accepted from
// flags or the configuration file.
type LoadOptions struct {
	FilePath string
	Flags    map[string]string
}

func LoadWithOptions(options LoadOptions) (Config, error) {
	fileValues, err := readBootstrapFile(options.FilePath)
	if err != nil {
		return Config{}, err
	}
	return loadWithGetter(optionGetter(options, fileValues))
}

// readBootstrapFile reads the JSON bootstrap file (an empty path is no file).
func readBootstrapFile(path string) (map[string]string, error) {
	fileValues := map[string]string{}
	if path == "" {
		return fileValues, nil
	}
	f, err := os.Open(path) // #nosec G304 -- the operator names their own bootstrap file
	if err != nil {
		return nil, errors.New("unable to open bootstrap configuration file")
	}
	defer func() { _ = f.Close() }() // read-only: a close error cannot lose data
	dec := json.NewDecoder(io.LimitReader(f, 1<<20))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&fileValues); err != nil {
		return nil, errors.New("bootstrap configuration file must be a JSON object of string values")
	}
	for key := range fileValues {
		u := strings.ToUpper(key)
		if strings.Contains(u, "_SECRET") || strings.Contains(u, "_PASSWORD") || strings.Contains(u, "_TOKEN") {
			return nil, fmt.Errorf("bootstrap file must refer to secret files instead of containing %s values", key)
		}
	}
	return fileValues, nil
}

// optionGetter resolves a setting: command-line flag, then environment, then
// the bootstrap file, then the default.
func optionGetter(options LoadOptions, fileValues map[string]string) func(string, ...string) string {
	return func(key string, defaults ...string) string {
		if v, ok := options.Flags[key]; ok && strings.TrimSpace(v) != "" {
			return v
		}
		if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
			return v
		}
		if v, ok := fileValues[key]; ok && strings.TrimSpace(v) != "" {
			return v
		}
		if len(defaults) > 0 {
			return defaults[0]
		}
		return ""
	}
}

// ListenAddr returns the address the server started with these arguments
// would listen on, resolved like the full configuration (flag, environment,
// bootstrap file, default) but without validating or requiring anything else.
// The health check uses it so that it probes the port the process really uses
// (AUDIT F14-02).
func ListenAddr(args []string) (string, error) {
	options, err := parseCommandLine(args)
	if err != nil {
		return "", err
	}
	fileValues, err := readBootstrapFile(options.FilePath)
	if err != nil {
		return "", err
	}
	return optionGetter(options, fileValues)("MACHINARCHY_LISTEN_ADDR", ":8080"), nil
}

// LoadCommandLine supports non-secret startup flags and a JSON bootstrap file.
func LoadCommandLine(args []string) (Config, error) {
	options, err := parseCommandLine(args)
	if err != nil {
		return Config{}, err
	}
	return LoadWithOptions(options)
}

// parseCommandLine reads the startup flags into load options.
func parseCommandLine(args []string) (LoadOptions, error) {
	flags := map[string]string{}
	file := ""
	allowed := map[string]string{
		"--listen-addr":    "MACHINARCHY_LISTEN_ADDR",
		"--environment":    "MACHINARCHY_ENVIRONMENT",
		"--log-level":      "MACHINARCHY_LOG_LEVEL",
		"--signup-enabled": "MACHINARCHY_SIGNUP_ENABLED",
		"--session-ttl":    "MACHINARCHY_SESSION_TTL",

		"--login-free-failures":   "MACHINARCHY_LOGIN_FREE_FAILURES",
		"--login-max-backoff":     "MACHINARCHY_LOGIN_MAX_BACKOFF",
		"--login-ip-max-failures": "MACHINARCHY_LOGIN_IP_MAX_FAILURES",
		"--login-failure-window":  "MACHINARCHY_LOGIN_FAILURE_WINDOW",

		"--cors-allowed-origins": "MACHINARCHY_CORS_ALLOWED_ORIGINS",
		"--trusted-proxies":      "MACHINARCHY_TRUSTED_PROXIES",
		"--rate-limit-rps":       "MACHINARCHY_RATE_LIMIT_RPS",
		"--rate-limit-burst":     "MACHINARCHY_RATE_LIMIT_BURST",
		"--http-max-body-bytes":  "MACHINARCHY_HTTP_MAX_BODY_BYTES",
		"--http-request-timeout": "MACHINARCHY_HTTP_REQUEST_TIMEOUT",

		"--metrics-listen-addr": "MACHINARCHY_METRICS_LISTEN_ADDR",
		"--api-docs-enabled":    "MACHINARCHY_API_DOCS_ENABLED",

		"--database-engine":            "MACHINARCHY_DATABASE_ENGINE",
		"--database-path":              "MACHINARCHY_DATABASE_PATH",
		"--database-url":               "MACHINARCHY_DATABASE_URL",
		"--database-max-open-conns":    "MACHINARCHY_DATABASE_MAX_OPEN_CONNS",
		"--database-max-idle-conns":    "MACHINARCHY_DATABASE_MAX_IDLE_CONNS",
		"--database-conn-max-lifetime": "MACHINARCHY_DATABASE_CONN_MAX_LIFETIME",
		"--database-connect-timeout":   "MACHINARCHY_DATABASE_CONNECT_TIMEOUT",
		"--database-migration-timeout": "MACHINARCHY_DATABASE_MIGRATION_TIMEOUT",

		"--kms-provider":            "MACHINARCHY_KMS_PROVIDER",
		"--encryption-key-id":       "MACHINARCHY_ENCRYPTION_KEY_ID",      // #nosec G101 -- key identifier, not key material
		"--encryption-secret-file":  "MACHINARCHY_ENCRYPTION_SECRET_FILE", // #nosec G101 -- configuration setting, not secret material
		"--encryption-keyring-file": "MACHINARCHY_ENCRYPTION_KEYRING_FILE",

		"--ssh-allow-private":          "MACHINARCHY_SSH_ALLOW_PRIVATE",
		"--ssh-allow-loopback":         "MACHINARCHY_SSH_ALLOW_LOOPBACK",
		"--ssh-allowed-cidrs":          "MACHINARCHY_SSH_ALLOWED_CIDRS",
		"--ssh-denied-cidrs":           "MACHINARCHY_SSH_DENIED_CIDRS",
		"--ssh-host-key-policy":        "MACHINARCHY_SSH_HOST_KEY_POLICY",
		"--execution-enabled":          "MACHINARCHY_EXECUTION_ENABLED",
		"--execution-allowed-programs": "MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS",
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]

		if arg == "--config" {
			if len(args) == 0 {
				return LoadOptions{}, errors.New("--config requires a file path")
			}

			file = args[0]
			args = args[1:]
			continue
		}

		if strings.HasPrefix(arg, "--config=") {
			file = strings.TrimPrefix(arg, "--config=")
			continue
		}

		name, value, has := strings.Cut(arg, "=")
		envKey, ok := allowed[name]
		if !ok {
			return LoadOptions{}, fmt.Errorf("unknown startup flag %q", name)
		}

		if !has {
			if len(args) == 0 {
				return LoadOptions{}, fmt.Errorf("%s requires a value", name)
			}

			value = args[0]
			args = args[1:]
		}

		flags[envKey] = value
	}
	return LoadOptions{FilePath: file, Flags: flags}, nil
}

func load() (Config, error) {
	return loadWithGetter(GetEnv)
}

func loadWithGetter(get func(string, ...string) string) (Config, error) {
	cfg := Config{
		ListenAddr:    get("MACHINARCHY_LISTEN_ADDR", ":8080"),
		Environment:   Environment(strings.ToLower(get("MACHINARCHY_ENVIRONMENT", string(Production)))),
		OperatorToken: get("MACHINARCHY_OPERATOR_TOKEN"),
		LogLevel:      strings.ToLower(get("MACHINARCHY_LOG_LEVEL", "info")),
		Database: DatabaseConfig{
			Engine:           DatabaseEngine(strings.ToLower(get("MACHINARCHY_DATABASE_ENGINE", string(SQLite)))),
			Path:             get("MACHINARCHY_DATABASE_PATH", "./data/machinarchy.db"),
			URL:              get("MACHINARCHY_DATABASE_URL", ""),
			ConnectTimeout:   5 * time.Second,
			MigrationTimeout: 10 * time.Minute,
		},
	}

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

	if err := cfg.Database.Engine.Validate(); err != nil {
		return Config{}, err
	}

	if err := validateListenAddr(cfg.ListenAddr); err != nil {
		return Config{}, err
	}

	// Operational endpoints on the public listener (AUDIT S-17). The API
	// reference loads a third-party script and the spec maps every route, so
	// both are off in production unless enabled. Metrics can move to their own
	// listener so the API port exposes nothing unauthenticated but health.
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
	if cfg.MetricsListenAddr != "" {
		if err := validateMetricsListenAddr(cfg.MetricsListenAddr, cfg.ListenAddr); err != nil {
			return Config{}, err
		}
	}

	httpConfig, err := loadHTTP(get)
	if err != nil {
		return Config{}, err
	}
	cfg.HTTP = httpConfig

	// Configuration loading returns errors to the caller; it must never exit the
	// process or silently substitute a predictable signing/encryption secret.
	if cfg.OperatorToken == "" {
		return Config{}, errors.New("MACHINARCHY_OPERATOR_TOKEN is required")
	}
	if len(cfg.OperatorToken) < 32 || strings.ContainsAny(cfg.OperatorToken, " \t\r\n") {
		return Config{}, errors.New("MACHINARCHY_OPERATOR_TOKEN must be at least 32 characters with no whitespace")
	}
	sessionTTL, err := parseDurationBounds(get("MACHINARCHY_SESSION_TTL", "24h"), "MACHINARCHY_SESSION_TTL", false)
	if err != nil {
		return Config{}, err
	}
	if sessionTTL < 5*time.Minute || sessionTTL > 7*24*time.Hour {
		return Config{}, errors.New("MACHINARCHY_SESSION_TTL must be between 5m and 168h")
	}
	cfg.SessionTTL = sessionTTL
	throttle := domain.DefaultLoginThrottlePolicy()
	if throttle.FreeFailures, err = strconv.Atoi(get("MACHINARCHY_LOGIN_FREE_FAILURES", strconv.Itoa(throttle.FreeFailures))); err != nil {
		return Config{}, errors.New("MACHINARCHY_LOGIN_FREE_FAILURES must be a number")
	}
	if throttle.IPMaxFailures, err = strconv.Atoi(get("MACHINARCHY_LOGIN_IP_MAX_FAILURES", strconv.Itoa(throttle.IPMaxFailures))); err != nil {
		return Config{}, errors.New("MACHINARCHY_LOGIN_IP_MAX_FAILURES must be a number")
	}
	if throttle.MaxDelay, err = parseDurationBounds(get("MACHINARCHY_LOGIN_MAX_BACKOFF", throttle.MaxDelay.String()), "MACHINARCHY_LOGIN_MAX_BACKOFF", false); err != nil {
		return Config{}, err
	}
	if throttle.Window, err = parseDurationBounds(get("MACHINARCHY_LOGIN_FAILURE_WINDOW", throttle.Window.String()), "MACHINARCHY_LOGIN_FAILURE_WINDOW", false); err != nil {
		return Config{}, err
	}
	if err := throttle.Validate(); err != nil {
		return Config{}, fmt.Errorf("MACHINARCHY_LOGIN_*: free failures 1-100, max backoff 1s-24h, network failures 1-10000, window 1m-24h: %w", err)
	}
	cfg.LoginThrottle = throttle
	for _, previous := range strings.Split(GetEnv("MACHINARCHY_SESSION_PREVIOUS_KEYS"), ",") {
		if previous = strings.TrimSpace(previous); previous == "" {
			continue
		}
		if len(previous) < 32 || strings.ContainsAny(previous, " \t\r\n") {
			return Config{}, errors.New("MACHINARCHY_SESSION_PREVIOUS_KEYS entries must be at least 32 characters with no whitespace")
		}
		if previous == cfg.OperatorToken {
			continue
		}
		cfg.SessionPreviousKeys = append(cfg.SessionPreviousKeys, previous)
	}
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
			return Config{}, errors.New("encryption secret environment value and key file disagree")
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

	cfg.BootstrapAdmin = BootstrapAdminConfig{
		Username: strings.ToLower(get("MACHINARCHY_BOOTSTRAP_ADMIN_USERNAME", "admin")),
		Email:    strings.ToLower(get("MACHINARCHY_BOOTSTRAP_ADMIN_EMAIL")),
		Password: GetEnv("MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD"),
	}
	if cfg.BootstrapAdmin.Password != "" {
		if n := len([]byte(cfg.BootstrapAdmin.Password)); n < 12 || n > 72 {
			return Config{}, errors.New("MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD must be between 12 and 72 bytes")
		}
		if strings.ContainsAny(cfg.BootstrapAdmin.Username, " \t\r\n") {
			return Config{}, errors.New("MACHINARCHY_BOOTSTRAP_ADMIN_USERNAME must not contain whitespace")
		}
	}

	mail, err := loadMail(get)
	if err != nil {
		return Config{}, err
	}
	cfg.Mail = mail

	anchor, err := loadAuditAnchor(get, cfg.Environment)
	if err != nil {
		return Config{}, err
	}
	cfg.AuditAnchor = anchor

	retention, err := loadRunOutputRetention(get)
	if err != nil {
		return Config{}, err
	}
	cfg.RunOutputRetention = retention

	approval, err := loadRunApproval(get)
	if err != nil {
		return Config{}, err
	}
	cfg.RunApproval = approval

	targetPolicy, err := loadSSHTargetPolicy(get)
	if err != nil {
		return Config{}, err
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

	if cfg.AgentGateway, err = loadAgentGateway(get, cfg.Environment); err != nil {
		return Config{}, err
	}

	// Log System Levels Check
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, errors.New("MACHINARCHY_LOG_LEVEL must be debug, info, warn, or error")
	}

	// Connect Downstream Storage Optimization Filters
	if err := cfg.loadDatabaseTuning(get); err != nil {
		return Config{}, err
	}
	if err := cfg.validateDatabase(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// loadSSHTargetPolicy reads the destination policy applied to every SSH dial.
// Destination access is deny-by-default. Operators explicitly enable private
// ranges or configure permitted CIDRs for the deployment.
func loadSSHTargetPolicy(get func(string, ...string) string) (netpolicy.Policy, error) {
	allowPrivate, err := strconv.ParseBool(get("MACHINARCHY_SSH_ALLOW_PRIVATE", "false"))
	if err != nil {
		return netpolicy.Policy{}, errors.New("MACHINARCHY_SSH_ALLOW_PRIVATE must be true or false")
	}
	allowLoopback, err := strconv.ParseBool(get("MACHINARCHY_SSH_ALLOW_LOOPBACK", "false"))
	if err != nil {
		return netpolicy.Policy{}, errors.New("MACHINARCHY_SSH_ALLOW_LOOPBACK must be true or false")
	}
	allow, err := netpolicy.ParsePrefixes(get("MACHINARCHY_SSH_ALLOWED_CIDRS"))
	if err != nil {
		return netpolicy.Policy{}, fmt.Errorf("MACHINARCHY_SSH_ALLOWED_CIDRS: %w", err)
	}
	deny, err := netpolicy.ParsePrefixes(get("MACHINARCHY_SSH_DENIED_CIDRS"))
	if err != nil {
		return netpolicy.Policy{}, fmt.Errorf("MACHINARCHY_SSH_DENIED_CIDRS: %w", err)
	}
	ports, err := parseAllowedPorts(get("MACHINARCHY_SSH_ALLOWED_PORTS"))
	if err != nil {
		return netpolicy.Policy{}, fmt.Errorf("MACHINARCHY_SSH_ALLOWED_PORTS: %w", err)
	}
	return netpolicy.Policy{AllowPrivate: allowPrivate, AllowLoopback: allowLoopback, Allow: allow, Deny: deny, AllowedPorts: ports}, nil
}

func parseAllowedPorts(value string) ([]uint16, error) {
	var ports []uint16
	seen := make(map[uint16]struct{})
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		port, err := strconv.Atoi(item)
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("ports must be integers from 1 through 65535")
		}
		parsed := uint16(port)
		if _, exists := seen[parsed]; exists {
			return nil, errors.New("ports must be unique")
		}
		seen[parsed] = struct{}{}
		ports = append(ports, parsed)
	}
	return ports, nil
}

// GetEnv retrieves the value of the environment variable named by the key. If the variable is present in the environment, its value is returned. Otherwise, it returns the provided default value if specified, or an empty string if no default is given.
func GetEnv(key string, defaultVal ...string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	if len(defaultVal) > 0 {
		return defaultVal[0]
	}
	return ""
}

func (c *Config) loadDatabaseTuning(get func(string, ...string) string) error {
	defaultOpen, defaultIdle := 1, 1
	lifetimeDefault := "0s" // SQLite default blocks connection drops to keep memory spaces isolated

	if c.Database.Engine == Postgres {
		defaultOpen, defaultIdle = 20, 5
		lifetimeDefault = "30m"
	}

	maxOpen, err := parseNumericBounds(get("MACHINARCHY_DATABASE_MAX_OPEN_CONNS", strconv.Itoa(defaultOpen)), "MACHINARCHY_DATABASE_MAX_OPEN_CONNS", 1, false)
	if err != nil {
		return err
	}

	maxIdle, err := parseNumericBounds(get("MACHINARCHY_DATABASE_MAX_IDLE_CONNS", strconv.Itoa(defaultIdle)), "MACHINARCHY_DATABASE_MAX_IDLE_CONNS", 0, true)
	if err != nil {
		return err
	}

	lifetime, err := parseDurationBounds(get("MACHINARCHY_DATABASE_CONN_MAX_LIFETIME", lifetimeDefault), "MACHINARCHY_DATABASE_CONN_MAX_LIFETIME", true)
	if err != nil {
		return err
	}

	connectTimeout, err := parseDurationBounds(get("MACHINARCHY_DATABASE_CONNECT_TIMEOUT", c.Database.ConnectTimeout.String()), "MACHINARCHY_DATABASE_CONNECT_TIMEOUT", false)
	if err != nil {
		return err
	}
	migrationTimeout, err := parseDurationBounds(get("MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", c.Database.MigrationTimeout.String()), "MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", false)
	if err != nil {
		return err
	}
	c.Database.MigrationTimeout = migrationTimeout

	// Business rule constraint evaluation
	if maxIdle > maxOpen {
		return errors.New("MACHINARCHY_DATABASE_MAX_IDLE_CONNS must not exceed MACHINARCHY_DATABASE_MAX_OPEN_CONNS")
	}

	if c.Database.Engine == SQLite && (maxOpen != 1 || maxIdle != 1) {
		return errors.New("sqlite runtime requirements constraint: MAX_OPEN_CONNS and MAX_IDLE_CONNS must equal 1")
	}

	c.Database.MaxOpenConns = maxOpen
	c.Database.MaxIdleConns = maxIdle
	c.Database.ConnMaxLifetime = lifetime
	c.Database.ConnectTimeout = connectTimeout
	return nil
}

func (c *Config) validateDatabase() error {
	switch c.Database.Engine {
	case SQLite:
		if strings.TrimSpace(c.Database.Path) == "" {
			return errors.New("MACHINARCHY_DATABASE_PATH is required when using sqlite engines")
		}
	case Postgres:
		if strings.TrimSpace(c.Database.URL) == "" {
			return errors.New("MACHINARCHY_DATABASE_URL engine target parameters required when using postgres drivers")
		}
		u, err := url.Parse(c.Database.URL)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
			return errors.New("MACHINARCHY_DATABASE_URL must map out to a valid postgres:// or postgresql:// configuration target")
		}
		if c.Environment == Production && u.Query().Get("sslmode") != "verify-full" {
			return errors.New("MACHINARCHY_DATABASE_URL must set sslmode=verify-full in production")
		}
	default:
		return fmt.Errorf("MACHINARCHY_DATABASE_ENGINE must match values %q or %q", SQLite, Postgres)
	}
	return nil
}

// parseNumericBounds parses a string as an integer and checks if it falls within the specified bounds. It returns the parsed integer or an error if the value is invalid.
func parseNumericBounds(raw, key string, minValue int, allowZero bool) (int, error) {
	val, err := strconv.Atoi(raw)
	if err != nil || val < minValue {
		if allowZero && minValue == 0 {
			return 0, fmt.Errorf("%s must be a non-negative integer configurations constraint error", key)
		}
		return 0, fmt.Errorf("%s must evaluate as a positive integer above threshold parameters", key)
	}
	return val, nil
}

// Consolidated duration parser matching bounds restrictions
func parseDurationBounds(raw, key string, allowZero bool) (time.Duration, error) {
	val, err := time.ParseDuration(raw)
	if err != nil || (!allowZero && val <= 0) || (allowZero && val < 0) {
		label := "positive"
		if allowZero {
			label = "non-negative"
		}
		return 0, fmt.Errorf("%s must resolve into a valid %s duration format matching (e.g. 5s, 30m)", key, label)
	}
	return val, nil
}

// loadHTTP reads the API listener settings (AUDIT S-10).
func loadHTTP(get func(string, ...string) string) (HTTPConfig, error) {
	var h HTTPConfig
	// CORS_ALLOWED_ORIGINS is the setting's earlier, unprefixed name.
	rawOrigins := get("MACHINARCHY_CORS_ALLOWED_ORIGINS", GetEnv("CORS_ALLOWED_ORIGINS"))
	origins, err := ParseCORSOrigins(rawOrigins)
	if err != nil {
		return HTTPConfig{}, err
	}
	// Production requires origins, but only where the API is served: the
	// API server checks it, so a Control Manager process does not need them.
	h.CORSAllowedOrigins = origins

	for _, raw := range strings.Split(get("MACHINARCHY_TRUSTED_PROXIES", ""), ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			addr, addrErr := netip.ParseAddr(raw)
			if addrErr != nil {
				return HTTPConfig{}, fmt.Errorf("MACHINARCHY_TRUSTED_PROXIES: %q is not an IP address or CIDR", raw)
			}
			prefix = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen())
		}
		if prefix.Bits() == 0 {
			return HTTPConfig{}, fmt.Errorf("MACHINARCHY_TRUSTED_PROXIES: %q trusts every address; list the proxies' own addresses", raw)
		}
		h.TrustedProxies = append(h.TrustedProxies, prefix.Masked())
	}

	rps, err := strconv.ParseFloat(get("MACHINARCHY_RATE_LIMIT_RPS", strconv.Itoa(DefaultRateLimitRPS)), 64)
	if err != nil || rps < 0.1 || rps > 100000 {
		return HTTPConfig{}, errors.New("MACHINARCHY_RATE_LIMIT_RPS must be a number between 0.1 and 100000")
	}
	h.RateLimitRPS = rps
	if h.RateLimitBurst, err = strconv.Atoi(get("MACHINARCHY_RATE_LIMIT_BURST", strconv.Itoa(DefaultRateLimitBurst))); err != nil ||
		h.RateLimitBurst < 1 || h.RateLimitBurst > 100000 {
		return HTTPConfig{}, errors.New("MACHINARCHY_RATE_LIMIT_BURST must be a number between 1 and 100000")
	}
	if h.MaxBodyBytes, err = strconv.ParseInt(get("MACHINARCHY_HTTP_MAX_BODY_BYTES", strconv.Itoa(DefaultMaxBodyBytes)), 10, 64); err != nil ||
		h.MaxBodyBytes < 1024 || h.MaxBodyBytes > 64<<20 {
		return HTTPConfig{}, errors.New("MACHINARCHY_HTTP_MAX_BODY_BYTES must be a number of bytes between 1024 and 67108864")
	}
	if h.RequestTimeout, err = parseDurationBounds(get("MACHINARCHY_HTTP_REQUEST_TIMEOUT", DefaultHTTPRequestTimeout.String()),
		"MACHINARCHY_HTTP_REQUEST_TIMEOUT", false); err != nil {
		return HTTPConfig{}, err
	}
	if h.RequestTimeout < time.Second || h.RequestTimeout > MaxHTTPRequestTimeout {
		return HTTPConfig{}, errors.New("MACHINARCHY_HTTP_REQUEST_TIMEOUT must be between 1s and 5m")
	}
	return h, nil
}

// ParseCORSOrigins parses a comma-separated list of explicit http(s)
// origins; "" gives none.
func ParseCORSOrigins(raw string) ([]string, error) {
	var origins []string
	for _, origin := range strings.Split(raw, ",") {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
			parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("invalid CORS origin %q; provide explicit http:// or https:// origins", origin)
		}
		origins = append(origins, origin)
	}
	return origins, nil
}

func validateListenAddr(address string) error {
	_, rawPort, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("MACHINARCHY_LISTEN_ADDR must map perfectly as a host:port value configuration blueprint (e.g., :8080)")
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("MACHINARCHY_LISTEN_ADDR port configuration out of structural boundaries [1-65535]")
	}
	return nil
}

func validateMetricsListenAddr(address, apiAddress string) error {
	_, rawPort, err := net.SplitHostPort(address)
	port, convErr := strconv.Atoi(rawPort)
	if err != nil || convErr != nil || port < 1 || port > 65535 {
		return errors.New("MACHINARCHY_METRICS_LISTEN_ADDR must be host:port with a port in 1-65535 (e.g. :9090)")
	}
	// apiAddress was validated before this is called.
	if _, apiPort, err := net.SplitHostPort(apiAddress); err == nil && rawPort == apiPort {
		return errors.New("MACHINARCHY_METRICS_LISTEN_ADDR must use a different port from MACHINARCHY_LISTEN_ADDR")
	}
	return nil
}

// readSecretFile reads key material from an operator-provided file, which must
// be a regular file (not a symlink) readable by its owner only (AUDIT X-14).
// loadMail reads MACHINARCHY_SMTP_* and MACHINARCHY_PUBLIC_URL. Nothing is
// required unless MACHINARCHY_SMTP_HOST is set.
func loadMail(get func(string, ...string) string) (MailConfig, error) {
	mail := MailConfig{Host: strings.TrimSpace(get("MACHINARCHY_SMTP_HOST"))}
	if mail.Host == "" {
		return mail, nil
	}
	if strings.ContainsAny(mail.Host, " \t\r\n/@") {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_HOST must be a host name or address")
	}
	mail.TLS = strings.ToLower(get("MACHINARCHY_SMTP_TLS", "starttls"))
	defaultPort := "587"
	switch mail.TLS {
	case "starttls":
	case "tls":
		defaultPort = "465"
	case "none":
		if ip, err := netip.ParseAddr(mail.Host); mail.Host != "localhost" && (err != nil || !ip.IsLoopback()) {
			return MailConfig{}, errors.New("MACHINARCHY_SMTP_TLS=none is allowed only for localhost or a loopback address")
		}
		defaultPort = "25"
	default:
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_TLS must be starttls, tls or none")
	}
	port, err := strconv.Atoi(get("MACHINARCHY_SMTP_PORT", defaultPort))
	if err != nil || port < 1 || port > 65535 {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_PORT must be a port number")
	}
	mail.Port = port
	mail.Username = strings.TrimSpace(get("MACHINARCHY_SMTP_USERNAME"))
	if file := strings.TrimSpace(get("MACHINARCHY_SMTP_PASSWORD_FILE")); file != "" {
		data, err := readSecretFile(file, "MACHINARCHY_SMTP_PASSWORD_FILE")
		if err != nil {
			return MailConfig{}, err
		}
		mail.Password = strings.TrimRight(string(data), "\r\n")
	} else {
		mail.Password = GetEnv("MACHINARCHY_SMTP_PASSWORD")
	}
	if mail.Username != "" && mail.Password == "" {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_PASSWORD_FILE is required with MACHINARCHY_SMTP_USERNAME")
	}
	mail.From = strings.TrimSpace(get("MACHINARCHY_SMTP_FROM"))
	if parsed, err := mail.ParseFrom(); err != nil || parsed == "" {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_FROM must be a plain email address")
	}
	mail.PublicURL = strings.TrimRight(strings.TrimSpace(get("MACHINARCHY_PUBLIC_URL")), "/")
	parsed, err := url.Parse(mail.PublicURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return MailConfig{}, errors.New("MACHINARCHY_PUBLIC_URL must be an http(s) URL without credentials, query or fragment when mail is configured")
	}
	return mail, nil
}

// ParseFrom returns the bare sender address, or an error when From is not a
// single plain address.
func (m MailConfig) ParseFrom() (string, error) {
	if strings.ContainsAny(m.From, "\r\n<>\"") {
		return "", errors.New("invalid sender address")
	}
	addr, err := netmail.ParseAddress(m.From)
	if err != nil {
		return "", err
	}
	return addr.Address, nil
}

func readSecretFile(path, setting string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must be a regular file with permissions 0600 or stricter", setting)
	}
	// #nosec G304 -- the path is operator configuration, checked above.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("unable to read the file named by %s", setting)
	}
	return data, nil
}

// removedGatewayNATSKeys are the pre-broker names of the NATS settings. They
// are refused rather than silently ignored, so an upgrade cannot leave the
// gateway running without the credentials the operator thinks it has.
//
// #nosec G101 -- these are environment variable names, not credentials.
var removedGatewayNATSKeys = map[string]string{
	"MACHINARCHY_AGENT_GATEWAY_NATS_URL":                      "MACHINARCHY_BROKER_NATS_URL",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CREDENTIALS_FILE":         "MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CA_FILE":                  "MACHINARCHY_BROKER_NATS_CA_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CERT_FILE":                "MACHINARCHY_BROKER_NATS_CERT_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_KEY_FILE":                 "MACHINARCHY_BROKER_NATS_KEY_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT":                  "MACHINARCHY_BROKER_NATS_ACCOUNT",
	"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT_SIGNING_KEY_FILE": "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE",
}

// loadBroker reads MACHINARCHY_BROKER_*. Production requires TLS to the broker
// and refuses the in-process memory engine.
func loadBroker(get func(string, ...string) string, environment Environment) (BrokerConfig, error) {
	for old, replacement := range removedGatewayNATSKeys {
		if get(old) != "" {
			return BrokerConfig{}, fmt.Errorf("%s was renamed to %s; set MACHINARCHY_BROKER_ENGINE=nats and use the new names", old, replacement)
		}
	}
	cfg := BrokerConfig{Engine: BrokerEngine(strings.ToLower(strings.TrimSpace(get("MACHINARCHY_BROKER_ENGINE"))))}
	switch cfg.Engine {
	case "":
		return cfg, nil
	case BrokerMemory:
		if environment == Production {
			return cfg, errors.New("MACHINARCHY_BROKER_ENGINE=memory is for development and tests only: commands are lost on restart and not shared between controllers")
		}
		return cfg, nil
	case BrokerNATS:
		return cfg, loadNATS(&cfg.NATS, get, environment)
	case BrokerRabbitMQ:
		return cfg, loadRabbitMQ(&cfg.RabbitMQ, get, environment)
	default:
		return cfg, fmt.Errorf("MACHINARCHY_BROKER_ENGINE must be 'nats', 'memory' or 'rabbitmq' (got: %q)", cfg.Engine)
	}
}

func loadRabbitMQ(cfg *RabbitMQConfig, get func(string, ...string) string, environment Environment) error {
	cfg.URL = strings.TrimSpace(get("MACHINARCHY_BROKER_RABBITMQ_URL"))
	parsed, err := url.Parse(cfg.URL)
	if err != nil || (parsed.Scheme != "amqp" && parsed.Scheme != "amqps") || parsed.Host == "" {
		return errors.New("MACHINARCHY_BROKER_RABBITMQ_URL must be an amqp:// or amqps:// URL")
	}
	if parsed.User != nil {
		return errors.New("MACHINARCHY_BROKER_RABBITMQ_URL must not embed credentials")
	}
	cfg.CAFile = strings.TrimSpace(get("MACHINARCHY_BROKER_RABBITMQ_CA_FILE"))
	if environment == Production && parsed.Scheme != "amqps" {
		return errors.New("production requires TLS to RabbitMQ: use an amqps:// URL")
	}
	return nil
}

func loadNATS(cfg *NATSConfig, get func(string, ...string) string, environment Environment) error {
	cfg.URL = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_URL"))
	parsed, err := url.Parse(cfg.URL)
	if err != nil || (parsed.Scheme != "nats" && parsed.Scheme != "tls") || parsed.Host == "" {
		return errors.New("MACHINARCHY_BROKER_NATS_URL must be a nats:// or tls:// URL")
	}
	if parsed.User != nil {
		return errors.New("MACHINARCHY_BROKER_NATS_URL must not embed credentials; use MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE")
	}
	cfg.CredentialsFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE"))
	cfg.CAFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CA_FILE"))
	cfg.CertFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CERT_FILE"))
	cfg.KeyFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_KEY_FILE"))
	if (cfg.CertFile == "") != (cfg.KeyFile == "") {
		return errors.New("MACHINARCHY_BROKER_NATS_CERT_FILE and _KEY_FILE must be set together")
	}
	if environment == Production && parsed.Scheme != "tls" && cfg.CAFile == "" {
		return errors.New("production requires TLS to NATS: use a tls:// URL or set MACHINARCHY_BROKER_NATS_CA_FILE")
	}
	return nil
}

// loadAgentGateway reads MACHINARCHY_AGENT_GATEWAY_* and the broker. All key
// material comes from 0600 files.
func loadAgentGateway(get func(string, ...string) string, environment Environment) (AgentGatewayConfig, error) {
	var cfg AgentGatewayConfig
	var err error
	if cfg.Broker, err = loadBroker(get, environment); err != nil {
		return cfg, err
	}
	if !cfg.Enabled() {
		return cfg, nil
	}
	if err := loadAgentSigner(&cfg, get, environment); err != nil {
		return cfg, err
	}
	// Hosts enrol with owner-issued, single-use tokens (POST
	// /api/v1/agents/enrollment-tokens). A shared token accepted from any host
	// remains for local development only (AUDIT M-4).
	if tokenFile := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE")); tokenFile != "" {
		if environment == Production {
			return cfg, errors.New("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE (a shared token) is for development only; issue per-host tokens with POST /api/v1/agents/enrollment-tokens")
		}
		token, err := readSecretFile(tokenFile, "MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE")
		if err != nil {
			return cfg, err
		}
		cfg.EnrollmentToken = strings.TrimSpace(string(token))
		if len(cfg.EnrollmentToken) < 32 || len(cfg.EnrollmentToken) > 256 || strings.ContainsAny(cfg.EnrollmentToken, " \t\r\n") {
			return cfg, errors.New("the agent enrollment token must be 32 to 256 characters without whitespace")
		}
	}
	if cfg.LeaseTTL, err = parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_LEASE_TTL", "60s"), "MACHINARCHY_AGENT_GATEWAY_LEASE_TTL", false); err != nil {
		return cfg, err
	}
	if cfg.Heartbeat, err = parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_HEARTBEAT", "15s"), "MACHINARCHY_AGENT_GATEWAY_HEARTBEAT", false); err != nil {
		return cfg, err
	}
	if cfg.Heartbeat < 5*time.Second || cfg.Heartbeat*2 > cfg.LeaseTTL {
		return cfg, errors.New("MACHINARCHY_AGENT_GATEWAY_HEARTBEAT must be at least 5s and at most half the lease TTL")
	}
	if cfg.Broker.Engine == BrokerNATS {
		if err := loadAgentNATSIssuer(&cfg, get, environment); err != nil {
			return cfg, err
		}
	}
	if err := loadAgentGRPC(&cfg, get, environment); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// loadAgentGRPC reads the agent-facing gRPC listener settings (ADR-059). TLS is
// never optional in production and a half-configured pair is refused.
func loadAgentGRPC(cfg *AgentGatewayConfig, get func(string, ...string) string, environment Environment) error {
	cfg.GRPCAddr = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"))
	cfg.GRPCCertFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE"))
	cfg.GRPCKeyFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE"))
	if (cfg.GRPCCertFile == "") != (cfg.GRPCKeyFile == "") {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and _KEY_FILE must be set together")
	}
	if cfg.GRPCAddr == "" {
		if cfg.GRPCCertFile != "" {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR")
		}
		return nil
	}
	if _, _, err := net.SplitHostPort(cfg.GRPCAddr); err != nil {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR must be host:port")
	}
	if environment == Production && cfg.GRPCCertFile == "" {
		return errors.New("production requires TLS on the agent gRPC listener: set MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and _KEY_FILE")
	}
	return nil
}

// loadAgentNATSIssuer reads the NATS account settings that let the gateway
// issue each agent its own NATS user JWT. Without them every agent shares the
// bootstrap credential's permissions, so production requires them.
// loadAgentSigner reads the optional signing-key file. The controller
// signing key lives in the Secret Store (Phase 16); the file is imported
// once, at the first start after the upgrade, so enrolled agents keep
// working. Without it a key is generated.
func loadAgentSigner(cfg *AgentGatewayConfig, get func(string, ...string) string, _ Environment) error {
	keyFile := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE"))
	if keyFile == "" {
		return nil
	}
	raw, err := readSecretFile(keyFile, "MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE")
	if err != nil {
		return err
	}
	if cfg.SigningKeySeed, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw))); err != nil || len(cfg.SigningKeySeed) != 32 {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE must hold a base64-encoded 32-byte Ed25519 seed (openssl rand -base64 32)")
	}
	return nil
}

func loadAgentNATSIssuer(cfg *AgentGatewayConfig, get func(string, ...string) string, environment Environment) error {
	cfg.Broker.NATS.Account = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_ACCOUNT"))
	keyFile := strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE"))
	if cfg.Broker.NATS.Account == "" && keyFile == "" {
		if environment == Production {
			return errors.New("production requires per-agent NATS credentials: set MACHINARCHY_BROKER_NATS_ACCOUNT and MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE (see docs/operations.md#agent-gateway)")
		}
		return nil
	}
	if cfg.Broker.NATS.Account == "" || keyFile == "" {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT and _NATS_ACCOUNT_SIGNING_KEY_FILE must be set together")
	}
	if !nkeys.IsValidPublicAccountKey(cfg.Broker.NATS.Account) {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT must be a NATS account public key (starting with A)")
	}
	seed, err := readSecretFile(keyFile, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE")
	if err != nil {
		return err
	}
	seed = []byte(strings.TrimSpace(string(seed)))
	signer, err := nkeys.FromSeed(seed)
	if err != nil {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE must hold an account nkey seed (starting with SA)")
	}
	if public, err := signer.PublicKey(); err != nil || !nkeys.IsValidPublicAccountKey(public) {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE must hold an account nkey seed (starting with SA)")
	}
	signer.Wipe()
	cfg.Broker.NATS.AccountSigningKey = seed
	if cfg.AgentJWTTTL, err = parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL", "1h"), "MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL", false); err != nil {
		return err
	}
	if cfg.AgentJWTTTL < 5*time.Minute || cfg.AgentJWTTTL > 24*time.Hour || cfg.AgentJWTTTL < 2*cfg.Heartbeat {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL must be between 5m and 24h and at least twice the heartbeat")
	}
	return nil
}
