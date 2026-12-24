package grpc

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type panickingStream struct{ grpc.ServerStream }

func (panickingStream) Context() context.Context { return context.Background() }
func (panickingStream) RecvMsg(any) error        { panic("text-from-the-message") }

// Messages of a stream are read in goroutines of their own, which no
// interceptor covers.
func TestAPanicWhileReadingEndsOnlyTheStream(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{cfg: Config{OpenTimeout: 5 * time.Second}, logger: slog.New(slog.NewTextHandler(&logs, nil)), panics: newPanics(nil), reading: newQuota(1, 1)}
	if err := s.commands(panickingStream{}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), "agent call panicked") || strings.Contains(logs.String(), "text-from-the-message") {
		t.Errorf("logs = %s", logs.String())
	}
}
