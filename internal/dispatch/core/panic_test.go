package core

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// Every recovered panic of the dispatchers goes through Panic, so the value,
// which can quote a command or its output, stays out of the log here.
func TestPanicLogsNoValue(t *testing.T) {
	var logs bytes.Buffer
	s := &Sink{Logger: slog.New(slog.NewTextHandler(&logs, nil)), Metrics: NewMetrics(nil)}
	func() {
		defer func() { s.Panic("target panicked", recover(), "host_id", "h") }()
		panic("password=hunter2")
	}()
	text := logs.String()
	if strings.Contains(text, "hunter2") || !strings.Contains(text, "panic=string") || !strings.Contains(text, "host_id=h") || !strings.Contains(text, "goroutine") {
		t.Fatalf("log = %s, want the type, the host and the stack", text)
	}
}
