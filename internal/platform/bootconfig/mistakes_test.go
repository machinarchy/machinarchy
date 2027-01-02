package bootconfig

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// mistakeLines sets env on top of the common settings and returns the lines of
// the refusal.
func mistakeLines(t *testing.T, env map[string]string) []string {
	t.Helper()
	setCommonEnv(t)
	for key, value := range env {
		t.Setenv(key, value)
	}
	_, err := Load()
	if err == nil {
		return nil
	}
	return strings.Split(err.Error(), "\n")
}

func TestEveryWrongSettingIsNamedAtOnce(t *testing.T) {
	got := mistakeLines(t, map[string]string{
		"MACHINARCHY_LOG_LEVEL":               "loud",
		"MACHINARCHY_DATABASE_MAX_OPEN_CONNS": "many",
		"MACHINARCHY_SESSION_TTL":             "1y",
	})
	slices.Sort(got)
	want := []string{
		"MACHINARCHY_DATABASE_MAX_OPEN_CONNS must be a whole number, 1 or more",
		"MACHINARCHY_LOG_LEVEL must be debug, info, warn or error",
		"MACHINARCHY_SESSION_TTL must be a duration from 5m to 168h, written like 90s, 30m or 24h",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	setCommonEnv(t)
	t.Setenv("MACHINARCHY_LOG_LEVEL", "loud")
	t.Setenv("MACHINARCHY_SESSION_TTL", "1y")
	var mistakes Mistakes
	if _, err := Load(); !errors.As(err, &mistakes) || len(mistakes) != 2 {
		t.Fatalf("Load() = %v, want two Mistakes", err)
	}
}

// Every topic goes on after its first mistake, and one wrong setting is one
// line that begins with its name.
func TestAllTopicsAreRead(t *testing.T) {
	wrong := map[string]string{
		"MACHINARCHY_ENVIRONMENT":                                    "prod",
		"MACHINARCHY_LOG_LEVEL":                                      "loud",
		"MACHINARCHY_SHUTDOWN_TIMEOUT":                               "1s",
		"MACHINARCHY_SIGNUP_ENABLED":                                 "maybe",
		"MACHINARCHY_LISTEN_ADDR":                                    "8080",
		"MACHINARCHY_API_DOCS_ENABLED":                               "maybe",
		"MACHINARCHY_METRICS_LISTEN_ADDR":                            "9090",
		"MACHINARCHY_PPROF_ENABLED":                                  "maybe",
		"MACHINARCHY_CORS_ALLOWED_ORIGINS":                           "m.example.test",
		"MACHINARCHY_TRUSTED_PROXIES":                                "0.0.0.0/0",
		"MACHINARCHY_RATE_LIMIT_RPS":                                 "fast",
		"MACHINARCHY_RATE_LIMIT_BURST":                               "0",
		"MACHINARCHY_HTTP_MAX_BODY_BYTES":                            "1MB",
		"MACHINARCHY_HTTP_REQUEST_TIMEOUT":                           "1h",
		"MACHINARCHY_SESSION_TTL":                                    "soon",
		"MACHINARCHY_SESSION_PREVIOUS_KEYS":                          "short",
		"MACHINARCHY_OWNER_SECOND_FACTOR":                            "yes",
		"MACHINARCHY_LOGIN_FREE_FAILURES":                            "0",
		"MACHINARCHY_LOGIN_IP_MAX_FAILURES":                          "many",
		"MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES":                     "100001",
		"MACHINARCHY_LOGIN_MAX_BACKOFF":                              "48h",
		"MACHINARCHY_LOGIN_FAILURE_WINDOW":                           "10s",
		"MACHINARCHY_KMS_PROVIDER":                                   "vault",
		"MACHINARCHY_ENCRYPTION_KEY_ID":                              "prod:2026",
		"MACHINARCHY_ENCRYPTION_SECRET":                              "short",
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD":                       "short",
		"MACHINARCHY_BOOTSTRAP_ADMIN_USERNAME":                       "a b",
		"MACHINARCHY_SMTP_HOST":                                      "smtp.example.test",
		"MACHINARCHY_SMTP_PORT":                                      "mail",
		"MACHINARCHY_SMTP_TLS":                                       "ssl",
		"MACHINARCHY_SMTP_FROM":                                      "nobody",
		"MACHINARCHY_PUBLIC_URL":                                     "ftp://x",
		"MACHINARCHY_AUDIT_ANCHOR_SINK":                              "file",
		"MACHINARCHY_AUDIT_ANCHOR_FILE":                              "anchors",
		"MACHINARCHY_AUDIT_ANCHOR_INTERVAL":                          "1s",
		"MACHINARCHY_RUN_OUTPUT_RETENTION":                           "1h",
		"MACHINARCHY_QUIET_CHECK_RETENTION":                          "1h",
		"MACHINARCHY_RUN_RETENTION":                                  "1h",
		"MACHINARCHY_CHANGE_RETENTION":                               "never",
		"MACHINARCHY_FACTS_REFRESH_INTERVAL":                         "1m",
		"MACHINARCHY_FACTS_REFRESH_SSH":                              "maybe",
		"MACHINARCHY_FACTS_HISTORY_RETENTION":                        "1h",
		"MACHINARCHY_PACKAGES_REFRESH_INTERVAL":                      "1h",
		"MACHINARCHY_DRIFT_CHECK_INTERVAL":                           "1s",
		"MACHINARCHY_RUN_APPROVAL_MIN_TARGETS":                       "201",
		"MACHINARCHY_RUN_APPROVAL_PROGRAMS":                          "rm *",
		"MACHINARCHY_RUN_APPROVAL_TTL":                               "1s",
		"MACHINARCHY_RUN_REQUESTS_ENABLED":                           "maybe",
		"MACHINARCHY_SSH_ALLOW_PRIVATE":                              "maybe",
		"MACHINARCHY_SSH_ALLOW_LOOPBACK":                             "maybe",
		"MACHINARCHY_SSH_ALLOWED_CIDRS":                              "10.0.0.0/99",
		"MACHINARCHY_SSH_DENIED_CIDRS":                               "all",
		"MACHINARCHY_SSH_ALLOWED_PORTS":                              "0",
		"MACHINARCHY_SSH_HOST_KEY_POLICY":                            "always",
		"MACHINARCHY_HOST_PROBE_SLOTS":                               "129",
		"MACHINARCHY_EXECUTOR_DIR":                                   "executors",
		"MACHINARCHY_EXECUTION_ENABLED":                              "maybe",
		"MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS":                     "-rm",
		"MACHINARCHY_AGENT_GATEWAY_ENABLED":                          "true",
		"MACHINARCHY_BROKER_ENGINE":                                  "kafka",
		"MACHINARCHY_AGENT_GATEWAY_LEASE_TTL":                        "long",
		"MACHINARCHY_AGENT_GATEWAY_HEARTBEAT":                        "often",
		"MACHINARCHY_AGENT_GATEWAY_URL":                              "m.example.test",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR":                        "9443",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT":                   "maybe",
		"MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT":                      "never",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE":                   "cert.pem",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS":             "0",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS_PER_ADDRESS": "x",
		"MACHINARCHY_DATABASE_ENGINE":                                "mysql",
		"MACHINARCHY_DATABASE_MAX_OPEN_CONNS":                        "0",
		"MACHINARCHY_DATABASE_MAX_IDLE_CONNS":                        "-1",
		"MACHINARCHY_DATABASE_CONN_MAX_LIFETIME":                     "-1s",
		"MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME":                    "x",
		"MACHINARCHY_DATABASE_CONNECT_TIMEOUT":                       "0",
		"MACHINARCHY_DATABASE_MIGRATION_TIMEOUT":                     "x",
	}
	named := map[string]int{}
	for _, line := range mistakeLines(t, wrong) {
		name, _, _ := strings.Cut(strings.ReplaceAll(line, ":", " "), " ")
		named[name]++
		if _, ok := wrong[name]; !ok {
			t.Errorf("a line that names no wrong setting first: %q", line)
		}
	}
	for name := range wrong {
		// The sink itself is right here; only its file and interval are wrong.
		if want := 1; name != "MACHINARCHY_AUDIT_ANCHOR_SINK" && name != "MACHINARCHY_SMTP_HOST" && name != "MACHINARCHY_AGENT_GATEWAY_ENABLED" && named[name] != want {
			t.Errorf("%s is named by %d lines, want %d", name, named[name], want)
		}
	}
}

// A mistake is not repeated by the settings that depend on it.
func TestOneMistakeIsOneLine(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	pg := func(more map[string]string) map[string]string {
		env := map[string]string{"MACHINARCHY_DATABASE_ENGINE": "postgres", "MACHINARCHY_DATABASE_URL": "postgres://db.example.test/app"}
		for key, value := range more {
			env[key] = value
		}
		return env
	}
	production := func(more map[string]string) map[string]string {
		env := map[string]string{"MACHINARCHY_ENVIRONMENT": "production"}
		for key, value := range more {
			env[key] = value
		}
		return env
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		want string // how the line begins
	}{
		"environment":          {map[string]string{"MACHINARCHY_ENVIRONMENT": "prod", "MACHINARCHY_SSH_ALLOWED_CIDRS": "", "MACHINARCHY_AUDIT_ANCHOR_SINK": "http", "MACHINARCHY_AUDIT_ANCHOR_URL": "http://x"}, "MACHINARCHY_ENVIRONMENT "},
		"signing key file":     {map[string]string{"MACHINARCHY_OPERATOR_TOKEN": "", "MACHINARCHY_SESSION_SIGNING_KEY_FILE": missing}, "MACHINARCHY_SESSION_SIGNING_KEY_FILE "},
		"encryption file":      {map[string]string{"MACHINARCHY_ENCRYPTION_SECRET": "", "MACHINARCHY_ENCRYPTION_SECRET_FILE": missing}, "MACHINARCHY_ENCRYPTION_SECRET_FILE "},
		"database URL file":    {pg(map[string]string{"MACHINARCHY_DATABASE_URL": "", "MACHINARCHY_DATABASE_URL_FILE": missing}), "MACHINARCHY_DATABASE_URL_FILE "},
		"database pool":        {pg(map[string]string{"MACHINARCHY_DATABASE_MAX_OPEN_CONNS": "x", "MACHINARCHY_DATABASE_MAX_IDLE_CONNS": "50"}), "MACHINARCHY_DATABASE_MAX_OPEN_CONNS "},
		"SSH ranges":           {production(map[string]string{"MACHINARCHY_SSH_ALLOWED_CIDRS": "x"}), "MACHINARCHY_SSH_ALLOWED_CIDRS"},
		"mail password file":   {map[string]string{"MACHINARCHY_SMTP_HOST": "smtp.example.test", "MACHINARCHY_SMTP_FROM": "a@example.test", "MACHINARCHY_PUBLIC_URL": "https://m.example.test", "MACHINARCHY_SMTP_USERNAME": "u", "MACHINARCHY_SMTP_PASSWORD_FILE": missing}, "MACHINARCHY_SMTP_PASSWORD_FILE "},
		"lease":                {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENABLED": "true", "MACHINARCHY_AGENT_GATEWAY_LEASE_TTL": "x", "MACHINARCHY_AGENT_GATEWAY_HEARTBEAT": "50s"}, "MACHINARCHY_AGENT_GATEWAY_LEASE_TTL "},
		"renamed broker value": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENABLED": "true", "MACHINARCHY_BROKER_ENGINE": "nats", "MACHINARCHY_AGENT_GATEWAY_NATS_URL": "nats://x:4222"}, "MACHINARCHY_AGENT_GATEWAY_NATS_URL "},
		"plain agent port":     {production(map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENABLED": "true", "MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":9443", "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT": "true"}), "production requires TLS"},
	} {
		t.Run(name, func(t *testing.T) {
			got := mistakeLines(t, tc.env)
			if len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
				t.Fatalf("lines = %q, want one that begins with %q", got, tc.want)
			}
		})
	}
}

// A value can hold a secret, also where none belongs, such as an address with
// a password in the wrong setting.
func TestMistakesShowNoSecret(t *testing.T) {
	const secret = "s3cret"
	ring := filepath.Join(t.TempDir(), "ring")
	if err := os.WriteFile(ring, []byte(`{"old":"`+secret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	address := "postgres://app:" + secret + "@db.example.test/app"
	got := mistakeLines(t, map[string]string{
		"MACHINARCHY_ENVIRONMENT":              address,
		"MACHINARCHY_DATABASE_ENGINE":          address,
		"MACHINARCHY_KMS_PROVIDER":             address,
		"MACHINARCHY_BROKER_ENGINE":            address,
		"MACHINARCHY_AGENT_GATEWAY_ENABLED":    "true",
		"MACHINARCHY_CORS_ALLOWED_ORIGINS":     "https://app:" + secret + "@m.example.test",
		"MACHINARCHY_OPERATOR_TOKEN":           secret,
		"MACHINARCHY_SESSION_PREVIOUS_KEYS":    secret + "-old",
		"MACHINARCHY_ENCRYPTION_SECRET":        secret,
		"MACHINARCHY_ENCRYPTION_KEYRING_FILE":  ring,
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD": secret,
	})
	if len(got) != 10 {
		t.Errorf("%d lines, want 10:\n%s", len(got), strings.Join(got, "\n"))
	}
	for _, line := range got {
		if strings.Contains(line, secret) {
			t.Errorf("a line shows the secret: %q", line)
		}
		if !strings.Contains(line, "MACHINARCHY_") {
			t.Errorf("a line names no setting: %q", line)
		}
	}
}

// The servers with an API need the origins too, and say so with the rest.
func TestServerNamesMissingOriginsWithTheRest(t *testing.T) {
	setCommonEnv(t)
	t.Setenv("MACHINARCHY_ENVIRONMENT", "production")
	t.Setenv("MACHINARCHY_LOG_LEVEL", "loud")
	for name, load := range map[string]func() error{
		"start": func() error { _, err := LoadServerCommandLine(nil); return err },
		"check": func() error { return CheckCommandLine(nil) },
	} {
		var mistakes Mistakes
		if err := load(); !errors.As(err, &mistakes) || len(mistakes) != 2 || !strings.Contains(err.Error(), "MACHINARCHY_CORS_ALLOWED_ORIGINS is required in production") {
			t.Errorf("%s: %v, want the origins and the log level", name, err)
		}
	}
	// A Control Manager on its own serves no API.
	t.Setenv("MACHINARCHY_LOG_LEVEL", "")
	if _, err := LoadCommandLine(nil); err != nil {
		t.Errorf("without an API: %v", err)
	}
}
