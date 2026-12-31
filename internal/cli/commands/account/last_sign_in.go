package account

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// showPreviousSignIn says on stderr when and from where the account signed in
// before, and how many tries have failed since. The first sign-in and an older
// server give nothing to say. With -q only failed tries are told.
func showPreviousSignIn(command *cobra.Command, f *cli.Factory, previous *api.PreviousSignIn) {
	if previous == nil || previous.At.IsZero() || (previous.FailedTries <= 0 && f.Config().Quiet()) {
		return
	}
	with := sanitize.Line(previous.Client)
	if with == "" {
		with = "an unknown program"
	}
	if previous.ClientIP != "" {
		with += " from " + sanitize.Line(previous.ClientIP)
	}
	message := msg.Get("auth.previous_sign_in")
	tries := ""
	if previous.FailedTries > 0 {
		message = msg.Get("auth.previous_sign_in_failures")
		tries = "1 try to sign in to your account has"
		if previous.FailedTries > 1 {
			tries = fmt.Sprintf("%d tries to sign in to your account have", previous.FailedTries)
		}
	}
	message = message.With(msg.Vars{"when": previous.At.Local().Format("2006-01-02 15:04"), "with": with, "tries": tries})
	out := command.ErrOrStderr() // guidance, not data: stdout stays clean for pipes
	_, _ = fmt.Fprint(out, ui.Render(message, f.StyleFor(out)))
}
