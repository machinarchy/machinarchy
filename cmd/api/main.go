// Package main is the entry point for the api application.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/machinarchy/machinarchy/internal/bootstrap"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/platform/healthcheck"
)

// @title           Machinarchy API
// @version         1.0
// @description     HTTP API for managing Machinarchy environments, SSH hosts, and operations.
// @termsOfService  https://github.com/machinarchy/machinarchy
// @BasePath        /
// @securityDefinitions.apikey BearerAuth
// @in              header
// @name            Authorization
// @description     Supply a JWT as `Bearer <token>`. The API also accepts the session cookie (__Host-auth_token in production, auth_token in development and on a server that only its own computer can open).
func main() {
	if healthcheck.Requested(os.Args[1:]) {
		os.Exit(healthcheck.Run(os.Args[1:], os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == bootstrap.ResetSecondFactorCommand {
		os.Exit(bootstrap.RunResetSecondFactor(context.Background(), "machinarchy-api", os.Args[2:], os.Stdout, os.Stderr))
	}
	// JSON from the first line; the configured level applies once it is loaded.
	bootstrap.ConfigureLogging("info")
	if err := run(); err != nil {
		slog.Error("API server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := bootconfig.LoadCommandLine(os.Args[1:])
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return bootstrap.RunAPI(ctx, cfg)
}
