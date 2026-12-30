package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
)

// ConfigureLogging installs the common structured JSON logger.
func ConfigureLogging(level string) {
	processLogLevel.Set(parseLogLevel(level))
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout,
		&slog.HandlerOptions{Level: processLogLevel})))
}

var processLogLevel = &slog.LevelVar{}

// componentLogger is the process logger for one part of it: every line carries
// the component. The broker, delivery, gateway and gRPC packages add their own,
// so they get the process logger as it is.
func componentLogger(component string) *slog.Logger {
	return slog.Default().With("component", component)
}

func parseLogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// logLevelApplier applies logging.level of the runtime configuration. When
// pinned, the level set at start stays.
type logLevelApplier struct {
	level  *slog.LevelVar
	pinned bool
}

func (a logLevelApplier) Prepare(_ context.Context, s runtimeconfig.Snapshot) (runtimeconfig.PreparedApply, error) {
	if a.level == nil {
		return runtimeconfig.PreparedApply{}, errors.New("logger level adapter is unavailable")
	}
	if a.pinned {
		return runtimeconfig.PreparedApply{Commit: func() error { return nil }, Rollback: func() {}}, nil
	}
	next := parseLogLevel(s.Revision.Config.Logging.Level)
	previous := a.level.Level()
	return runtimeconfig.PreparedApply{Commit: func() error { a.level.Set(next); return nil }, Rollback: func() { a.level.Set(previous) }}, nil
}
