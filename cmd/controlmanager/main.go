// Package main is the entry point for the controlmanager application.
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

func main() {
	if healthcheck.Requested(os.Args[1:]) {
		os.Exit(healthcheck.Run(os.Args[1:], os.Stderr))
	}
	// JSON from the first line; the configured level applies once it is loaded.
	bootstrap.ConfigureLogging("info")
	if err := run(); err != nil {
		slog.Error("control manager stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := bootconfig.LoadCommandLine(os.Args[1:])
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	return bootstrap.RunControlManager(signalCtx, cfg)
}
