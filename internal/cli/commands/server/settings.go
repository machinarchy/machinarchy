package server

import (
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const prefix = "MACHINARCHY_"

// Settings that this package treats on their own.
const (
	setOwnerName      = prefix + "BOOTSTRAP_ADMIN_USERNAME"
	setOwnerEmail     = prefix + "BOOTSTRAP_ADMIN_EMAIL"
	setOwnerPassword  = prefix + "BOOTSTRAP_ADMIN_PASSWORD" // #nosec G101 -- a name, not a secret
	setSessionKey     = prefix + "SESSION_SIGNING_KEY"
	setEncryption     = prefix + "ENCRYPTION_SECRET" // #nosec G101 -- a name, not a secret
	setDatabaseEngine = prefix + "DATABASE_ENGINE"
	setDatabaseURL    = prefix + "DATABASE_URL"
	setAgents         = prefix + "AGENT_GATEWAY_ENABLED"
	setAgentAddr      = prefix + "AGENT_GATEWAY_GRPC_ADDR"
	setAgentURL       = prefix + "AGENT_GATEWAY_URL"
	setPublicURL      = prefix + "PUBLIC_URL"
	setAnchorFile     = prefix + "AUDIT_ANCHOR_FILE"
)

// knownSettings are the settings of the server without MACHINARCHY_. A name
// that is not here is refused, because the server would ignore it silently.
// TestKnownSettings compares the list with the server's own.
const knownSettings = `
AGENT_GATEWAY_CLIENT_CERT AGENT_GATEWAY_ENABLED AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE AGENT_GATEWAY_GRPC_ADDR
AGENT_GATEWAY_GRPC_CERT_FILE AGENT_GATEWAY_GRPC_KEY_FILE AGENT_GATEWAY_GRPC_MAX_CONNECTIONS
AGENT_GATEWAY_GRPC_MAX_CONNECTIONS_PER_ADDRESS AGENT_GATEWAY_GRPC_PLAINTEXT AGENT_GATEWAY_HEARTBEAT AGENT_GATEWAY_LEASE_TTL AGENT_GATEWAY_SIGNING_KEY_FILE AGENT_GATEWAY_URL
API_DOCS_ENABLED
AUDIT_ANCHOR_FILE AUDIT_ANCHOR_INTERVAL AUDIT_ANCHOR_REQUIRED AUDIT_ANCHOR_SINK AUDIT_ANCHOR_TOKEN AUDIT_ANCHOR_TOKEN_FILE AUDIT_ANCHOR_URL
BOOTSTRAP_ADMIN_EMAIL BOOTSTRAP_ADMIN_PASSWORD BOOTSTRAP_ADMIN_PASSWORD_FILE BOOTSTRAP_ADMIN_USERNAME
BROKER_ENGINE BROKER_NATS_CA_FILE BROKER_NATS_CERT_FILE BROKER_NATS_CREDENTIALS_FILE BROKER_NATS_KEY_FILE BROKER_NATS_URL
BROKER_RABBITMQ_CA_FILE BROKER_RABBITMQ_URL
CHANGE_RETENTION
CORS_ALLOWED_ORIGINS
DATABASE_CONNECT_TIMEOUT DATABASE_CONN_MAX_IDLE_TIME DATABASE_CONN_MAX_LIFETIME DATABASE_ENGINE DATABASE_MAX_IDLE_CONNS DATABASE_MAX_OPEN_CONNS
DATABASE_MIGRATION_TIMEOUT DATABASE_PATH DATABASE_URL DATABASE_URL_FILE
DRIFT_CHECK_INTERVAL
ENCRYPTION_KEYRING_FILE ENCRYPTION_KEY_ID ENCRYPTION_SECRET ENCRYPTION_SECRET_FILE
ENVIRONMENT EXECUTION_ALLOWED_PROGRAMS EXECUTION_ENABLED EXECUTOR_DIR
FACTS_HISTORY_RETENTION FACTS_REFRESH_INTERVAL FACTS_REFRESH_SSH
HOST_PROBE_SLOTS HTTP_MAX_BODY_BYTES HTTP_REQUEST_TIMEOUT KMS_PROVIDER LISTEN_ADDR LOG_LEVEL
LOGIN_ACCOUNT_MAX_FAILURES LOGIN_FAILURE_WINDOW LOGIN_FREE_FAILURES LOGIN_IP_MAX_FAILURES LOGIN_MAX_BACKOFF
METRICS_LISTEN_ADDR OWNER_SECOND_FACTOR PACKAGES_REFRESH_INTERVAL PPROF_ENABLED PUBLIC_URL QUIET_CHECK_RETENTION RATE_LIMIT_BURST RATE_LIMIT_RPS
RUN_APPROVAL_MIN_TARGETS RUN_APPROVAL_PROGRAMS RUN_APPROVAL_TTL RUN_OUTPUT_RETENTION RUN_REQUESTS_ENABLED RUN_RETENTION
SESSION_PREVIOUS_KEYS SESSION_PREVIOUS_KEYS_FILE SESSION_SIGNING_KEY SESSION_SIGNING_KEY_FILE SESSION_TTL SHUTDOWN_TIMEOUT SIGNUP_ENABLED
SMTP_FROM SMTP_HOST SMTP_PASSWORD SMTP_PASSWORD_FILE SMTP_PORT SMTP_TLS SMTP_USERNAME
SSH_ALLOWED_CIDRS SSH_ALLOWED_PORTS SSH_ALLOW_LOOPBACK SSH_ALLOW_PRIVATE SSH_DENIED_CIDRS SSH_HOST_KEY_POLICY
TRUSTED_PROXIES
`

// otherSettings do not start with MACHINARCHY_.
const otherSettings = "OTEL_EXPORTER_OTLP_ENDPOINT OTEL_TRACES_SAMPLER OTEL_TRACES_SAMPLER_ARG"

// decided are the settings that follow from the way the containers work
// together, and what to use instead.
var decided = map[string]string{
	prefix + "ENVIRONMENT":          "the server is always in production mode",
	prefix + "LISTEN_ADDR":          "use address and port",
	prefix + "CORS_ALLOWED_ORIGINS": "it follows from address",
	prefix + "TRUSTED_PROXIES":      "use https: proxy and proxyAddress",
	prefix + "METRICS_LISTEN_ADDR":  "use metricsPort",
	prefix + "DATABASE_PATH":        "the SQLite file is on the volume machinarchy_data",
	prefix + "EXECUTOR_DIR":         "the image has the executor builds",
}

// secretValues hold a secret, so only NAME_FILE is taken. The database URL has
// a password in it.
var secretValues = map[string]bool{
	setSessionKey: true, setEncryption: true, setOwnerPassword: true, setDatabaseURL: true,
	prefix + "SESSION_PREVIOUS_KEYS": true, prefix + "SMTP_PASSWORD": true, prefix + "AUDIT_ANCHOR_TOKEN": true,
}

func isKnown(name string) bool {
	list := otherSettings
	if short, found := strings.CutPrefix(name, prefix); found {
		name, list = short, knownSettings
	}
	for _, known := range strings.Fields(list) {
		if name == known {
			return true
		}
	}

	return false
}

// namesHostFile reports whether the value is the path of a file on this
// computer, whose content the server gets as a secret.
func namesHostFile(name string) bool {
	return strings.HasSuffix(name, "_FILE") && name != setAnchorFile
}

// checkSetting refuses what the server would ignore or what does not belong in
// a file of settings. The value itself is the server's to judge.
func checkSetting(name, value string) error {
	shown := sanitize.Bounded(sanitize.Line(name), 80)
	switch {
	case !isKnown(name):
		return clierr.Newf(clierr.ExitUsage, "Look at the names: https://github.com/machinarchy/machinarchy/blob/main/docs/operator/settings.md", "%q is not a setting of the server", shown)
	case decided[name] != "":
		return clierr.Usagef("%s cannot be set here: %s", shown, decided[name])
	case secretValues[name]:
		return clierr.Usagef("%s is a secret and must not be in this file; put it in a file of its own and give the path as %s_FILE", shown, shown)
	case namesHostFile(name) && strings.TrimSpace(value) == "":
		return clierr.Usagef("%s has no path; put the secret in a file and give its path", shown)
	case strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return clierr.Usagef("%s has a line break or another control character in its value", shown)
	}

	return nil
}

// secretID turns MACHINARCHY_DATABASE_URL_FILE into database_url, the name of
// the secret in the container.
func secretID(setting string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(setting, prefix), "_FILE"))
}

// secretKey is the name of the secret in .env.
func secretKey(id string) string { return "INSTALL_" + strings.ToUpper(id) }

func inContainer(id string) string { return fmt.Sprintf("/run/secrets/%s", id) }
