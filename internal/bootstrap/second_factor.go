package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
)

// ResetSecondFactorCommand is the first argument of the server programs that
// removes a person's second factor instead of starting a server (ADR-123 §2).
const ResetSecondFactorCommand = "reset-second-factor"

const resetTimeout = 2 * time.Minute

// securityMailer is the configured mailer, or nil.
func securityMailer(cfg bootconfig.Config) (domain.SecurityMailer, error) {
	smtp, err := newMailer(cfg)
	if err != nil || smtp == nil { // a nil pointer in the interface is not nil
		return nil, err
	}
	return smtp, nil
}

func secondFactorOption(stores *store.Stores, cfg bootconfig.Config) (service.AuthOption, error) {
	mail, err := securityMailer(cfg)
	if err != nil {
		return nil, err
	}
	return service.WithSecondFactor(stores.SecondFactors, stores.Access, mail), nil
}

// RunResetSecondFactor removes the second factor of the account named by the
// first of args, for an owner who lost the device and the recovery codes when
// nobody else can help. The other args are the flags of the server. It returns
// the exit code. There is no route for it: it needs the database and its keys,
// so whoever can run it controls the server already.
func RunResetSecondFactor(ctx context.Context, program string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || strings.TrimSpace(args[0]) == "" {
		_, _ = fmt.Fprintf(stderr, "Usage: %s %s USERNAME [server flags]\n", program, ResetSecondFactorCommand)
		return 2
	}
	// Only the answer goes to stdout.
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	cfg, err := bootconfig.LoadCommandLine(args[1:])
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "The settings are not valid:", err)
		return 1
	}
	message, err := resetSecondFactor(ctx, cfg, args[0])
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Nothing was changed:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, message)
	return 0
}

func resetSecondFactor(ctx context.Context, cfg bootconfig.Config, username string) (message string, err error) {
	ctx, cancel := context.WithTimeout(ctx, resetTimeout)
	defer cancel()
	mail, err := securityMailer(cfg)
	if err != nil {
		return "", err
	}
	stores, err := openStores(ctx, cfg)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := stores.Close(); closeErr != nil {
			slog.Warn("close the database", "error", closeErr)
		}
	}()
	user, err := service.ResetSecondFactor(ctx, stores.Users, stores.SecondFactors, mail, strings.ToLower(strings.TrimSpace(username)))
	const done = "The second factor of %s is removed and all their sessions are ended. Their password alone signs in now: set up a new second factor after signing in."
	switch {
	case errors.Is(err, domain.ErrUserNotFound):
		return "", fmt.Errorf("there is no member named %q", username)
	case errors.Is(err, domain.ErrNoSecondFactor):
		return fmt.Sprintf("%s has no second factor. Nothing was changed.", user.Username), nil
	case errors.Is(err, service.ErrNoticeNotSent):
		slog.Warn("the mail about it was not sent", "error", err)
	case err != nil:
		return "", err
	}
	return fmt.Sprintf(done, user.Username), nil
}
