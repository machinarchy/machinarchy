package bootconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// LoadWithOptions loads immutable bootstrap settings with precedence flags,
// environment, file, then defaults. Secret values are never accepted from
// flags or the configuration file.
type LoadOptions struct {
	FilePath string
	Flags    map[string]string
}

func LoadWithOptions(options LoadOptions) (Config, error) {
	return loadWithOptions(options, false)
}

func loadWithOptions(options LoadOptions, servesAPI bool) (Config, error) {
	fileValues, err := readBootstrapFile(options.FilePath)
	if err != nil {
		return Config{}, err
	}
	return loadWithGetter(optionGetter(options, fileValues), servesAPI)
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
		if strings.HasSuffix(u, "_FILE") {
			continue // names a file; the secret is not in here
		}
		if u == sessionKeySetting || u == previousKeysSetting || strings.Contains(u, "_SECRET") || strings.Contains(u, "_PASSWORD") || strings.Contains(u, "_TOKEN") {
			return nil, fmt.Errorf("bootstrap file must refer to secret files instead of containing %s values", key)
		}
	}
	return fileValues, nil
}

// optionGetter resolves a setting: command-line flag, then environment, then
// the bootstrap file, then the default.
func optionGetter(options LoadOptions, fileValues map[string]string) getter {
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

		"--owner-second-factor": "MACHINARCHY_OWNER_SECOND_FACTOR",

		// Paths only: the secrets themselves are never flags.
		"--session-signing-key-file":      sessionKeySetting + "_FILE",
		"--session-previous-keys-file":    previousKeysSetting + "_FILE",
		"--database-url-file":             "MACHINARCHY_DATABASE_URL_FILE",
		"--bootstrap-admin-password-file": "MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD_FILE", // #nosec G101 -- configuration setting, not secret material

		"--login-free-failures":   "MACHINARCHY_LOGIN_FREE_FAILURES",
		"--login-max-backoff":     "MACHINARCHY_LOGIN_MAX_BACKOFF",
		"--login-ip-max-failures": "MACHINARCHY_LOGIN_IP_MAX_FAILURES",
		"--login-failure-window":  "MACHINARCHY_LOGIN_FAILURE_WINDOW",

		"--login-account-max-failures": "MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES",

		"--cors-allowed-origins": "MACHINARCHY_CORS_ALLOWED_ORIGINS",
		"--trusted-proxies":      "MACHINARCHY_TRUSTED_PROXIES",
		"--rate-limit-rps":       "MACHINARCHY_RATE_LIMIT_RPS",
		"--rate-limit-burst":     "MACHINARCHY_RATE_LIMIT_BURST",
		"--http-max-body-bytes":  "MACHINARCHY_HTTP_MAX_BODY_BYTES",
		"--http-request-timeout": "MACHINARCHY_HTTP_REQUEST_TIMEOUT",

		"--metrics-listen-addr": "MACHINARCHY_METRICS_LISTEN_ADDR",
		"--api-docs-enabled":    "MACHINARCHY_API_DOCS_ENABLED",
		"--pprof-enabled":       "MACHINARCHY_PPROF_ENABLED",

		"--database-engine":             "MACHINARCHY_DATABASE_ENGINE",
		"--database-path":               "MACHINARCHY_DATABASE_PATH",
		"--database-url":                "MACHINARCHY_DATABASE_URL",
		"--database-max-open-conns":     "MACHINARCHY_DATABASE_MAX_OPEN_CONNS",
		"--database-max-idle-conns":     "MACHINARCHY_DATABASE_MAX_IDLE_CONNS",
		"--database-conn-max-lifetime":  "MACHINARCHY_DATABASE_CONN_MAX_LIFETIME",
		"--database-conn-max-idle-time": "MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME",
		"--database-connect-timeout":    "MACHINARCHY_DATABASE_CONNECT_TIMEOUT",
		"--database-migration-timeout":  "MACHINARCHY_DATABASE_MIGRATION_TIMEOUT",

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
