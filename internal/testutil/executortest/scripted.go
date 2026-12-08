package executortest

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Result is what a scripted program did.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Program answers attached runs without a host.
type Program interface {
	Execute(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string, argv []string) (Result, error)
}

// Scripted is an executor client whose attached runs are answered by a
// Program. Like the executor, it ends a run at the request's timeout.
type Scripted struct{ Program Program }

// Ensure implements the executor client.
func (Scripted) Ensure(context.Context, *resource.Host, *resource.AccessProfileRevision, string) (bool, error) {
	return false, nil
}

// Exec implements the executor client.
// ExecSecrets ignores the values; a test that checks them wraps Scripted.
func (s Scripted) ExecSecrets(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest, _ []byte) (agentv1.ExecReply, error) {
	return s.Exec(ctx, host, profile, operationID, request)
}

func (s Scripted) Exec(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest) (agentv1.ExecReply, error) {
	var input agentv1.ExecRunInput
	if request.Launch == nil || request.Launch.Detach || json.Unmarshal(request.Launch.Input, &input) != nil {
		return agentv1.ExecReply{}, errors.New("scripted executor: attached runs only")
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(request.Launch.TimeoutSeconds)*time.Second)
	defer cancel()
	result, err := s.Program.Execute(runCtx, host, profile, operationID, input.Argv)
	reply := agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &result.ExitCode,
		Stdout: stream(result.Stdout), Stderr: stream(result.Stderr)}
	switch {
	case ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded):
		reply.TimedOut = true
	case err != nil:
		return agentv1.ExecReply{}, err
	}
	return reply, nil
}

func stream(text string) *agentv1.ExecStream {
	return &agentv1.ExecStream{Size: int64(len(text)), Data: []byte(text)}
}
