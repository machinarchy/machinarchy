package bootstrap

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/transport/grpc"
)

// agentGRPC serves the agent-facing gRPC service (ADR-059) on its own listener:
// agent streams are long-lived and must not share the API's write timeout.
type agentGRPC struct {
	addr     string
	tls      bool
	server   *grpc.Server
	shutdown time.Duration
}

// newAgentGRPC returns nil when the gateway or the listener is not configured.
func newAgentGRPC(cfg bootconfig.AgentGatewayConfig, gateway *agentgateway.Gateway, shutdown time.Duration, registerer prometheus.Registerer) (*agentGRPC, error) {
	if gateway == nil || cfg.GRPCAddr == "" {
		return nil, nil
	}
	service := grpc.Config{Gateway: gateway, Logger: slog.Default(), RequireClientCert: cfg.GRPCClientCert == bootconfig.ClientCertRequired,
		MaxConnections: cfg.GRPCMaxConnections, MaxConnectionsPerAddress: cfg.GRPCMaxConnectionsPerAddress, Registerer: registerer}
	if !cfg.GRPCPlaintext {
		var files *tls.Certificate
		if cfg.GRPCCertFile != "" {
			certificate, err := tls.LoadX509KeyPair(cfg.GRPCCertFile, cfg.GRPCKeyFile)
			if err != nil {
				return nil, fmt.Errorf("load the agent gRPC TLS certificate: %w", err)
			}
			files = &certificate
		}
		service.TLS = &tls.Config{GetCertificate: gateway.NewServerCertificates(files, registerer).Get, MinVersion: tls.VersionTLS13}
	}
	srv, err := grpc.New(service)
	if err != nil {
		return nil, fmt.Errorf("configure agent gRPC service: %w", err)
	}
	return &agentGRPC{addr: cfg.GRPCAddr, tls: service.TLS != nil, server: srv, shutdown: shutdown}, nil
}

// Start listens and serves until ctx ends, then stops gracefully within the
// shutdown budget.
func (a *agentGRPC) Start(ctx context.Context) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", a.addr)
	if err != nil {
		return fmt.Errorf("listen for agents on %s: %w", a.addr, err)
	}
	if !a.tls {
		slog.Warn("agent gRPC listener has no TLS, because MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT is set (development only)", "addr", a.addr)
	}
	slog.Info("agent gRPC service listening", "addr", a.addr, "tls", a.tls)
	done := make(chan error, 1)
	go func() { done <- a.server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	budget := a.shutdown
	if budget <= 0 {
		budget = 10 * time.Second
	}
	stopped := make(chan struct{})
	go func() { a.server.GracefulStop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(budget):
		a.server.Stop()
	}
	if err := <-done; err != nil {
		slog.Debug("agent gRPC service stopped", "error", err)
	}
	return nil
}
