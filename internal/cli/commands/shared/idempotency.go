package shared

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// CheckIdempotencyKey refuses an --idempotency-key the server would refuse.
func CheckIdempotencyKey(command *cobra.Command, key string) error {
	if command.Flags().Changed("idempotency-key") && !idempotencyKeyPattern.MatchString(key) {
		return clierr.Usagef("--idempotency-key must be 1 to 128 characters of A-Z a-z 0-9 . _ : -")
	}

	return nil
}

// NewIdempotencyKey names a submit the person gave no key for, so that it can
// be sent again safely when no answer comes.
func NewIdempotencyKey() string { return "cli-" + rand.Text() }

// ReportUnanswered handles the one case where it is not known whether a submit
// created something: no answer at all, a server that broke midway, or an
// interrupt while sending. It prints the message id_interrupted or id_lost,
// which says how to check and how to send again. It returns nil for any other
// error.
func ReportUnanswered(f *cli.Factory, err error, id string, vars msg.Vars) error {
	code := clierr.ExitUnavailable
	switch {
	case errors.Is(err, context.Canceled):
		id, code = id+"_interrupted", clierr.ExitInterrupted
	case isTransportFailure(err) || serverFailedMidway(err):
		id, vars["why"] = id+"_lost", DescribeFailure(err)
	default:
		return nil
	}
	_, _ = fmt.Fprint(f.Streams.ErrOut, "\n"+ui.Render(msg.Get(id).With(vars), f.Style()))

	return clierr.Reported(code)
}

// KeyReused reports a refusal because the key named a different request before.
func KeyReused(err error) bool {
	var apiErr *api.Error

	return errors.As(err, &apiErr) && apiErr.Status == 409 && apiErr.Field("code") == "idempotency_key_reused"
}
