// Package main is the entry point for the monolith: the API and the Control Manager in one process.
package main

import (
	"context"
	"fmt"
	"io"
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
	if len(os.Args) > 1 && os.Args[1] == bootstrap.ResetSecondFactorCommand {
		os.Exit(bootstrap.RunResetSecondFactor(context.Background(), "machinarchy-monolith", os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "check-config" {
		os.Exit(checkConfig(os.Args[2:], os.Stdout, os.Stderr))
	}
	// JSON from the first line; the configured level applies once it is loaded.
	bootstrap.ConfigureLogging("info")
	if err := run(); err != nil {
		slog.Error("Machinarchy monolith stopped", "error", err)
		os.Exit(1)
	}
}

// checkConfig says whether the server would start with these settings, and
// returns the exit code. It takes the flags of the server.
func checkConfig(args []string, stdout, stderr io.Writer) int {
	if err := bootconfig.CheckCommandLine(args); err != nil {
		_, _ = fmt.Fprintln(stderr, "The settings are not valid:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "The settings are valid.")
	return 0
}

func run() error {
	cfg, err := bootconfig.LoadCommandLine(os.Args[1:])
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	return bootstrap.RunMonolith(signalCtx, cfg)
}
