package config

import (
	"strings"
	"testing"
	"time"
)

// checkValidate runs one table of Validate cases: want is a substring of the
// expected error, "" meaning valid.
func checkValidate(t *testing.T, name string, cases map[string]struct {
	err  error
	want string
}) {
	t.Helper()
	for label, tc := range cases {
		t.Run(name+"/"+label, func(t *testing.T) {
			switch {
			case tc.want == "" && tc.err != nil:
				t.Fatalf("unexpected error: %v", tc.err)
			case tc.want != "" && (tc.err == nil || !strings.Contains(tc.err.Error(), tc.want)):
				t.Fatalf("error = %v, want containing %q", tc.err, tc.want)
			}
		})
	}
}

type result = struct {
	err  error
	want string
}

func TestDatabaseConfigValidate(t *testing.T) {
	sqlite := DatabaseConfig{Engine: SQLite, Path: "x.db", MaxOpenConns: 1, MaxIdleConns: 1}
	pg := func(url string) DatabaseConfig {
		return DatabaseConfig{Engine: Postgres, URL: url, MaxOpenConns: 20, MaxIdleConns: 5}
	}
	badPool := sqlite
	badPool.MaxOpenConns = 2
	idle := pg("postgres://h/db?sslmode=verify-full")
	idle.MaxIdleConns = 21
	noPath := sqlite
	noPath.Path = " "
	checkValidate(t, "database", map[string]result{
		"sqlite ok":            {sqlite.Validate(Production), ""},
		"sqlite pool":          {badPool.Validate(Production), "must equal 1"},
		"sqlite path":          {noPath.Validate(Production), "DATABASE_PATH"},
		"idle above open":      {idle.Validate(Production), "must not exceed"},
		"postgres url missing": {pg("").Validate(Production), "DATABASE_URL"},
		"postgres scheme":      {pg("mysql://h/db").Validate(Production), "valid postgres"},
		"production tls":       {pg("postgres://h/db").Validate(Production), "verify-full"},
		"development no tls":   {pg("postgres://h/db").Validate(Development), ""},
		"unknown engine":       {DatabaseConfig{Engine: "x"}.Validate(Production), "DATABASE_ENGINE"},
	})
	if d := (DatabaseConfig{}).WithDefaults(); d.Engine != SQLite || d.Path != DefaultDatabasePath || d.ConnectTimeout != 5*time.Second || d.MigrationTimeout != 10*time.Minute {
		t.Fatalf("defaults = %+v", d)
	}
}

func TestHTTPConfigValidate(t *testing.T) {
	ok := HTTPConfig{}.WithDefaults()
	with := func(f func(*HTTPConfig)) HTTPConfig { h := ok; f(&h); return h }
	checkValidate(t, "http", map[string]result{
		"defaults":     {ok.Validate(), ""},
		"zero":         {HTTPConfig{}.Validate(), "RATE_LIMIT_RPS"},
		"rps low":      {with(func(h *HTTPConfig) { h.RateLimitRPS = 0.05 }).Validate(), "RATE_LIMIT_RPS"},
		"burst high":   {with(func(h *HTTPConfig) { h.RateLimitBurst = 100001 }).Validate(), "RATE_LIMIT_BURST"},
		"body low":     {with(func(h *HTTPConfig) { h.MaxBodyBytes = 10 }).Validate(), "MAX_BODY_BYTES"},
		"timeout low":  {with(func(h *HTTPConfig) { h.RequestTimeout = time.Millisecond }).Validate(), "REQUEST_TIMEOUT"},
		"timeout high": {with(func(h *HTTPConfig) { h.RequestTimeout = time.Hour }).Validate(), "REQUEST_TIMEOUT"},
	})
}

func TestBrokerConfigValidate(t *testing.T) {
	nats := func(url, ca string) BrokerConfig {
		return BrokerConfig{Engine: BrokerNATS, NATS: NATSConfig{URL: url, CAFile: ca}}
	}
	rabbit := func(url string) BrokerConfig {
		return BrokerConfig{Engine: BrokerRabbitMQ, RabbitMQ: RabbitMQConfig{URL: url}}
	}
	halfPair := nats("tls://n:4222", "")
	halfPair.NATS.CertFile = "c.pem"
	checkValidate(t, "broker", map[string]result{
		"none":                 {BrokerConfig{}.Validate(Production), ""},
		"memory development":   {BrokerConfig{Engine: BrokerMemory}.Validate(Development), ""},
		"memory production":    {BrokerConfig{Engine: BrokerMemory}.Validate(Production), "development and tests only"},
		"unknown":              {BrokerConfig{Engine: "kafka"}.Validate(Development), "must be 'nats'"},
		"nats tls":             {nats("tls://n:4222", "").Validate(Production), ""},
		"nats plain with ca":   {nats("nats://n:4222", "ca.pem").Validate(Production), ""},
		"nats plain in prod":   {nats("nats://n:4222", "").Validate(Production), "production requires TLS"},
		"nats plain in dev":    {nats("nats://n:4222", "").Validate(Development), ""},
		"nats scheme":          {nats("http://n", "").Validate(Development), "nats:// or tls://"},
		"nats credentials":     {nats("nats://u:p@n:4222", "").Validate(Development), "must not embed"},
		"nats half cert pair":  {halfPair.Validate(Development), "set together"},
		"rabbit amqps":         {rabbit("amqps://r:5671").Validate(Production), ""},
		"rabbit plain in prod": {rabbit("amqp://r:5672").Validate(Production), "production requires TLS"},
		"rabbit credentials":   {rabbit("amqps://u:p@r").Validate(Development), "must not embed"},
		"rabbit scheme":        {rabbit("http://r").Validate(Development), "amqp:// or amqps://"},
	})
}

func TestAgentGatewayConfigValidate(t *testing.T) {
	base := func() AgentGatewayConfig {
		return AgentGatewayConfig{Broker: BrokerConfig{Engine: BrokerMemory}}.WithDefaults()
	}
	with := func(f func(*AgentGatewayConfig)) AgentGatewayConfig { c := base(); f(&c); return c }
	natsProd := func(f func(*AgentGatewayConfig)) AgentGatewayConfig {
		c := base()
		c.Broker = BrokerConfig{Engine: BrokerNATS, NATS: NATSConfig{URL: "tls://n:4222", Account: "A", AccountSigningKey: []byte("seed")}}
		c.AgentJWTTTL = time.Hour
		f(&c)
		return c
	}
	token := strings.Repeat("t", 32)
	checkValidate(t, "gateway", map[string]result{
		"disabled":             {AgentGatewayConfig{}.Validate(Production), ""},
		"defaults":             {base().Validate(Development), ""},
		"broker error":         {AgentGatewayConfig{Broker: BrokerConfig{Engine: BrokerMemory}}.Validate(Production), "development and tests only"},
		"heartbeat too short":  {with(func(c *AgentGatewayConfig) { c.Heartbeat = time.Second }).Validate(Development), "HEARTBEAT"},
		"heartbeat above half": {with(func(c *AgentGatewayConfig) { c.Heartbeat = 40 * time.Second }).Validate(Development), "HEARTBEAT"},
		"shared token dev":     {with(func(c *AgentGatewayConfig) { c.EnrollmentToken = token }).Validate(Development), ""},
		"shared token prod": {natsProd(func(c *AgentGatewayConfig) {
			c.EnrollmentToken = token
			c.GRPCAddr = ":1"
			c.GRPCCertFile = "c"
			c.GRPCKeyFile = "k"
		}).Validate(Production), "development only"},
		"short token":             {with(func(c *AgentGatewayConfig) { c.EnrollmentToken = "short" }).Validate(Development), "32 to 256"},
		"token whitespace":        {with(func(c *AgentGatewayConfig) { c.EnrollmentToken = token[:31] + " " }).Validate(Development), "32 to 256"},
		"nats without issuer":     {natsProd(func(c *AgentGatewayConfig) { c.Broker.NATS.AccountSigningKey = nil }).Validate(Production), "per-agent NATS credentials"},
		"nats without issuer dev": {natsProd(func(c *AgentGatewayConfig) { c.Broker.NATS.AccountSigningKey = nil }).Validate(Development), ""},
		"jwt ttl short":           {natsProd(func(c *AgentGatewayConfig) { c.AgentJWTTTL = time.Minute }).Validate(Development), "AGENT_JWT_TTL"},
		"jwt ttl vs heartbeat": {natsProd(func(c *AgentGatewayConfig) {
			c.AgentJWTTTL = 5 * time.Minute
			c.Heartbeat = 3 * time.Minute
			c.LeaseTTL = 10 * time.Minute
		}).Validate(Development), "AGENT_JWT_TTL"},
		"grpc without tls prod":            {natsProd(func(c *AgentGatewayConfig) { c.GRPCAddr = ":8443" }).Validate(Production), "TLS on the agent gRPC"},
		"grpc half pair":                   {with(func(c *AgentGatewayConfig) { c.GRPCAddr = ":8443"; c.GRPCCertFile = "c" }).Validate(Development), "set together"},
		"client cert required without TLS": {with(func(c *AgentGatewayConfig) { c.GRPCAddr = ":8443"; c.GRPCClientCert = ClientCertRequired }).Validate(Development), "_CLIENT_CERT=required needs"},
		"unknown client cert mode":         {with(func(c *AgentGatewayConfig) { c.GRPCClientCert = "never" }).Validate(Development), "optional or required"},
		"grpc cert without addr":           {with(func(c *AgentGatewayConfig) { c.GRPCCertFile = "c"; c.GRPCKeyFile = "k" }).Validate(Development), "needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"},
		"grpc bad addr":                    {with(func(c *AgentGatewayConfig) { c.GRPCAddr = "nope" }).Validate(Development), "host:port"},
	})
}

func TestMailConfigValidate(t *testing.T) {
	ok := MailConfig{Host: "smtp.example.test", From: "noreply@example.test", PublicURL: "https://m.example.test"}.WithDefaults()
	with := func(f func(*MailConfig)) MailConfig { m := ok; f(&m); return m }
	checkValidate(t, "mail", map[string]result{
		"unconfigured":      {MailConfig{}.Validate(), ""},
		"defaults":          {ok.Validate(), ""},
		"host with slash":   {with(func(m *MailConfig) { m.Host = "a/b" }).Validate(), "host name"},
		"tls mode":          {with(func(m *MailConfig) { m.TLS = "ssl" }).Validate(), "starttls, tls or none"},
		"none non-loopback": {with(func(m *MailConfig) { m.TLS = "none" }).Validate(), "loopback"},
		"none loopback":     {with(func(m *MailConfig) { m.TLS = "none"; m.Host = "127.0.0.1" }).Validate(), ""},
		"port":              {with(func(m *MailConfig) { m.Port = 70000 }).Validate(), "port number"},
		"username no pass":  {with(func(m *MailConfig) { m.Username = "u" }).Validate(), "PASSWORD_FILE"},
		"from":              {with(func(m *MailConfig) { m.From = "Name <a@b.c>" }).Validate(), "plain email"},
		"public url":        {with(func(m *MailConfig) { m.PublicURL = "ftp://x" }).Validate(), "PUBLIC_URL"},
		"public url query":  {with(func(m *MailConfig) { m.PublicURL = "https://x/?a=b" }).Validate(), "PUBLIC_URL"},
	})
	if m := (MailConfig{Host: "h", TLS: "tls"}).WithDefaults(); m.Port != 465 {
		t.Fatalf("tls port = %d", m.Port)
	}
}

func TestBootstrapAdminConfigValidate(t *testing.T) {
	checkValidate(t, "bootstrap", map[string]result{
		"no password":    {BootstrapAdminConfig{Username: "a b"}.Validate(), ""},
		"ok":             {BootstrapAdminConfig{Username: "admin", Password: strings.Repeat("p", 12)}.Validate(), ""},
		"short":          {BootstrapAdminConfig{Username: "admin", Password: "short"}.Validate(), "12 and 72"},
		"long":           {BootstrapAdminConfig{Username: "admin", Password: strings.Repeat("p", 73)}.Validate(), "12 and 72"},
		"username space": {BootstrapAdminConfig{Username: "a b", Password: strings.Repeat("p", 12)}.Validate(), "whitespace"},
	})
	if u := (BootstrapAdminConfig{}).WithDefaults().Username; u != "admin" {
		t.Fatalf("username = %q", u)
	}
}
