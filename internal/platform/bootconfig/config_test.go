package bootconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// setCommonEnv provisions the baseline test environment variables cleanly using a loop.
func setCommonEnv(t *testing.T) {
	t.Helper()
	envs := map[string]string{
		"MACHINARCHY_LISTEN_ADDR":                    "",
		"MACHINARCHY_ENVIRONMENT":                    "development",
		"MACHINARCHY_SIGNUP_ENABLED":                 "",
		"MACHINARCHY_API_DOCS_ENABLED":               "",
		"MACHINARCHY_METRICS_LISTEN_ADDR":            "",
		"MACHINARCHY_PPROF_ENABLED":                  "",
		"MACHINARCHY_SSH_HOST_KEY_POLICY":            "",
		"MACHINARCHY_SSH_ALLOWED_CIDRS":              "10.0.0.0/8", // production requires CIDRs (ADR-099)
		"MACHINARCHY_DATABASE_ENGINE":                "sqlite",
		"MACHINARCHY_DATABASE_PATH":                  "",
		"MACHINARCHY_DATABASE_URL":                   "",
		"MACHINARCHY_DATABASE_MAX_OPEN_CONNS":        "",
		"MACHINARCHY_DATABASE_MAX_IDLE_CONNS":        "",
		"MACHINARCHY_DATABASE_CONN_MAX_LIFETIME":     "",
		"MACHINARCHY_DATABASE_CONNECT_TIMEOUT":       "",
		"MACHINARCHY_DATABASE_MIGRATION_TIMEOUT":     "",
		"MACHINARCHY_SESSION_TTL":                    "",
		"MACHINARCHY_OWNER_SECOND_FACTOR":            "",
		"MACHINARCHY_SESSION_PREVIOUS_KEYS":          "",
		"MACHINARCHY_LOGIN_FREE_FAILURES":            "",
		"MACHINARCHY_LOGIN_MAX_BACKOFF":              "",
		"MACHINARCHY_LOGIN_IP_MAX_FAILURES":          "",
		"MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES":     "",
		"MACHINARCHY_LOGIN_FAILURE_WINDOW":           "",
		"MACHINARCHY_CORS_ALLOWED_ORIGINS":           "",
		"CORS_ALLOWED_ORIGINS":                       "",
		"MACHINARCHY_TRUSTED_PROXIES":                "",
		"MACHINARCHY_RATE_LIMIT_RPS":                 "",
		"MACHINARCHY_RATE_LIMIT_BURST":               "",
		"MACHINARCHY_HTTP_MAX_BODY_BYTES":            "",
		"MACHINARCHY_HTTP_REQUEST_TIMEOUT":           "",
		"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE": "",
		"MACHINARCHY_KMS_PROVIDER":                   "",
		"MACHINARCHY_OPERATOR_TOKEN":                 "0123456789abcdef0123456789abcdef",
		"MACHINARCHY_ENCRYPTION_SECRET":              "abcdef0123456789abcdef0123456789",
		"MACHINARCHY_LOG_LEVEL":                      "",
		"MACHINARCHY_SESSION_SIGNING_KEY":            "",
		"MACHINARCHY_SESSION_SIGNING_KEY_FILE":       "",
		"MACHINARCHY_SESSION_PREVIOUS_KEYS_FILE":     "",
		"MACHINARCHY_DATABASE_URL_FILE":              "",
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD":       "",
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD_FILE":  "",
	}

	for key, value := range envs {
		t.Setenv(key, value)
	}
}

func TestEncryptionKeyMustBeIndependentAndFileProtected(t *testing.T) {
	setCommonEnv(t)
	t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", "")
	t.Setenv("MACHINARCHY_ENCRYPTION_SECRET_FILE", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "independently") {
		t.Fatalf("missing external encryption key err=%v", err)
	}
	path := filepath.Join(t.TempDir(), "root.key")
	if err := os.WriteFile(path, []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MACHINARCHY_ENCRYPTION_SECRET_FILE", path)
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSignupDefaults(t *testing.T) {
	t.Run("disabled in development", func(t *testing.T) {
		setCommonEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.SignupEnabled {
			t.Fatal("signup must be opt-in in every environment (AUDIT S-03)")
		}
	})

	t.Run("environment defaults to production", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_ENVIRONMENT", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Environment != Production || cfg.SignupEnabled {
			t.Fatalf("unset environment gave %q (signup=%v), want production with signup disabled", cfg.Environment, cfg.SignupEnabled)
		}
	})

	t.Run("disabled in production", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_ENVIRONMENT", "production")
		t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", "abcdef0123456789abcdef0123456789")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.SignupEnabled {
			t.Fatal("signup should default to disabled in production")
		}
	})

	t.Run("explicit override", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_ENVIRONMENT", "production")
		t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", "abcdef0123456789abcdef0123456789")
		t.Setenv("MACHINARCHY_SIGNUP_ENABLED", "true")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if !cfg.SignupEnabled {
			t.Fatal("explicit signup setting was ignored")
		}
	})

	t.Run("reject invalid value", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SIGNUP_ENABLED", "sometimes")
		if _, err := Load(); err == nil {
			t.Fatal("expected an invalid signup setting to be rejected")
		}
	})
}

func TestLoadOperatorTokenValidation(t *testing.T) {
	tests := []struct {
		name  string
		token string
	}{
		{"weak token size", "short"},
		{"empty string value", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCommonEnv(t)
			t.Setenv("MACHINARCHY_OPERATOR_TOKEN", tt.token)

			if _, err := Load(); err == nil {
				t.Fatalf("expected token value %q to be rejected", tt.token)
			}
		})
	}
}

func TestLoadValidationRules(t *testing.T) {
	t.Run("rejects SQLite multi-connection pool", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_DATABASE_MAX_OPEN_CONNS", "2")
		if _, err := Load(); err == nil {
			t.Fatal("expected SQLite multi-connection pool to be rejected")
		}
	})

	t.Run("rejects unknown environment names", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_ENVIRONMENT", "prod")
		if _, err := Load(); err == nil {
			t.Fatal("expected unknown environment to be rejected")
		}
	})

	t.Run("rejects invalid listen address string structures", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_LISTEN_ADDR", "localhost:not-a-port")
		if _, err := Load(); err == nil {
			t.Fatal("expected invalid listen address to be rejected")
		}
	})

	t.Run("rejects zero-value idle configurations for SQLite", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_DATABASE_MAX_IDLE_CONNS", "0")
		if _, err := Load(); err == nil {
			t.Fatal("expected SQLite idle connection setting to be rejected")
		}
	})
}

func TestLoadExecutionPolicy(t *testing.T) {
	t.Run("enabled with an explicit program list", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_EXECUTION_ENABLED", "true")
		t.Setenv("MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS", "uptime, /usr/bin/df -h {path}, systemctl is-active {unit}")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Execution.Check([]string{"uptime"}) != nil || cfg.Execution.Check([]string{"/usr/bin/df", "-h", "/"}) != nil || cfg.Execution.Check([]string{"systemctl", "is-active", "nginx"}) != nil ||
			cfg.Execution.Check([]string{"systemctl", "stop", "sshd"}) == nil || cfg.Execution.Check([]string{"uptime", "-p"}) == nil || cfg.Execution.Check([]string{"rm"}) == nil {
			t.Errorf("unexpected policy: %+v", cfg.Execution)
		}
	})

	t.Run("allowing every program must be explicit", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_EXECUTION_ENABLED", "true")
		t.Setenv("MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS", "*")
		cfg, err := Load()
		if err != nil || !cfg.Execution.AllowAny {
			t.Fatalf("Load() = %+v, %v", cfg.Execution, err)
		}
	})
}

// TestLoadShutdownTimeout covers AUDIT Q-01: one shutdown budget, defaulting
// below Kubernetes' 30 s grace period and bounded to sane values.
func TestLoadShutdownTimeout(t *testing.T) {
	setCommonEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ShutdownTimeout != 25*time.Second {
		t.Fatalf("default ShutdownTimeout = %s, want 25s", cfg.ShutdownTimeout)
	}
	t.Setenv("MACHINARCHY_SHUTDOWN_TIMEOUT", "40s")
	if cfg, err = Load(); err != nil || cfg.ShutdownTimeout != 40*time.Second {
		t.Fatalf("Load() = %s, %v; want 40s", cfg.ShutdownTimeout, err)
	}
	for _, bad := range []string{"1s", "0s", "-5s", "11m", "soon"} {
		t.Setenv("MACHINARCHY_SHUTDOWN_TIMEOUT", bad)
		if _, err := Load(); err == nil {
			t.Fatalf("MACHINARCHY_SHUTDOWN_TIMEOUT=%q accepted", bad)
		}
	}
}

func TestLoadSSHHostKeyPolicy(t *testing.T) {
	for name, tc := range map[string]struct {
		env     map[string]string
		want    string
		wantErr bool
	}{
		"development pins on first use": {map[string]string{}, "tofu", false},
		"production needs approval":     {map[string]string{"MACHINARCHY_ENVIRONMENT": "production"}, "approve", false},
		"explicit pinned":               {map[string]string{"MACHINARCHY_SSH_HOST_KEY_POLICY": "Pinned"}, "pinned", false},
		"ca is per profile only":        {map[string]string{"MACHINARCHY_SSH_HOST_KEY_POLICY": "ca"}, "", true},
		"unknown":                       {map[string]string{"MACHINARCHY_SSH_HOST_KEY_POLICY": "always"}, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			cfg, err := Load()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && cfg.SSHHostKeyPolicy != tc.want {
				t.Fatalf("policy = %q, want %q", cfg.SSHHostKeyPolicy, tc.want)
			}
		})
	}
}

func TestLoadExecutorDir(t *testing.T) {
	for value, wantErr := range map[string]bool{"": false, "/usr/local/lib/machinarchy/executors": false, "executors": true} {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_EXECUTOR_DIR", value)
		cfg, err := Load()
		if (err != nil) != wantErr || (err == nil && cfg.ExecutorDir != value) {
			t.Errorf("Load(%q) = %q, %v", value, cfg.ExecutorDir, err)
		}
	}
}

func TestLoadSessionAndLoginSettings(t *testing.T) {
	setCommonEnv(t)
	cfg, err := Load()
	if err != nil || cfg.SessionTTL != 24*time.Hour || cfg.LoginThrottle != domain.DefaultLoginThrottlePolicy() || len(cfg.SessionPreviousKeys) != 0 {
		t.Fatalf("defaults: %v %+v %v, %v", cfg.SessionTTL, cfg.LoginThrottle, cfg.SessionPreviousKeys, err)
	}
	t.Setenv("MACHINARCHY_SESSION_TTL", "8h")
	t.Setenv("MACHINARCHY_SESSION_PREVIOUS_KEYS", " previous-key-0123456789abcdef0123456789 , ,0123456789abcdef0123456789abcdef")
	t.Setenv("MACHINARCHY_LOGIN_FREE_FAILURES", "10")
	t.Setenv("MACHINARCHY_LOGIN_MAX_BACKOFF", "1h")
	t.Setenv("MACHINARCHY_LOGIN_IP_MAX_FAILURES", "100")
	t.Setenv("MACHINARCHY_LOGIN_FAILURE_WINDOW", "30m")
	t.Setenv("MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES", "500")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	// The current token is dropped from the previous keys.
	if cfg.SessionTTL != 8*time.Hour || len(cfg.SessionPreviousKeys) != 1 || cfg.SessionPreviousKeys[0] != "previous-key-0123456789abcdef0123456789" {
		t.Fatalf("session settings: %v %v", cfg.SessionTTL, cfg.SessionPreviousKeys)
	}
	if p := cfg.LoginThrottle; p.FreeFailures != 10 || p.MaxDelay != time.Hour || p.IPMaxFailures != 100 || p.AccountMaxFailures != 500 || p.Window != 30*time.Minute {
		t.Fatalf("login throttle = %+v", p)
	}
	for key, bad := range map[string]string{
		"MACHINARCHY_SESSION_TTL":           "1m",
		"MACHINARCHY_OWNER_SECOND_FACTOR":   "yes",
		"MACHINARCHY_SESSION_PREVIOUS_KEYS": "short",
		"MACHINARCHY_LOGIN_FREE_FAILURES":   "0",
		"MACHINARCHY_LOGIN_MAX_BACKOFF":     "48h",
		"MACHINARCHY_LOGIN_FAILURE_WINDOW":  "10s",
	} {
		setCommonEnv(t)
		t.Setenv(key, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s=%s accepted", key, bad)
		}
	}
}

// Phase 16: the built-in provider is the default and, for now, the only one.
func TestKMSProvider(t *testing.T) {
	setCommonEnv(t)
	if cfg, err := Load(); err != nil || cfg.KMSProvider != KMSProviderLocal {
		t.Fatalf("default = %q, %v", cfg.KMSProvider, err)
	}
	t.Setenv("MACHINARCHY_KMS_PROVIDER", "Local")
	if cfg, err := Load(); err != nil || cfg.KMSProvider != KMSProviderLocal {
		t.Fatalf("explicit local = %q, %v", cfg.KMSProvider, err)
	}
	t.Setenv("MACHINARCHY_KMS_PROVIDER", "vault")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("an unavailable provider: %v", err)
	}
	// Key IDs are stored as "local:<id>" (VARCHAR(128) on PostgreSQL).
	setCommonEnv(t)
	for _, bad := range []string{strings.Repeat("k", 123), "prod:2026"} {
		t.Setenv("MACHINARCHY_ENCRYPTION_KEY_ID", bad)
		if _, err := Load(); err == nil {
			t.Errorf("key ID %q accepted", bad)
		}
	}
	t.Setenv("MACHINARCHY_ENCRYPTION_KEY_ID", strings.Repeat("k", 122))
	if _, err := Load(); err != nil {
		t.Errorf("a 122-character key ID: %v", err)
	}
}
