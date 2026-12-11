package shared

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// checkProtectedConfirmation applies the protected-env rule: --confirm-env,
// when given, must name this env; without a terminal a protected env needs it.
// On a terminal, typing the name (the typed confirmation that follows) answers
// it.
func CheckProtectedConfirmation(f *cli.Factory, env string, protected bool) error {
	given := f.ConfirmEnvs()
	named := slices.Contains(given, env)
	if len(given) > 0 && !named {
		return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("--confirm-env is %q, but this is about %q", strings.Join(given, ","), env), "", "--confirm-env "+env)
	}
	if !protected || named {
		return nil
	}
	if !f.Prompter().Interactive {
		return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("%q is a protected env, and nothing can be asked here", env),
			"changes in a protected env are confirmed with its name; --yes is not enough", "--confirm-env "+env)
	}

	return nil
}

// printMessage writes a catalogue message to stdout in the current style.
func PrintMessage(command *cobra.Command, f *cli.Factory, message msg.Message) error {
	return PrintMessageTo(command.OutOrStdout(), f, message)
}

// printMessageTo renders a catalogue message on w, styled for what w is.
func PrintMessageTo(w io.Writer, f *cli.Factory, message msg.Message) error {
	_, err := fmt.Fprint(w, ui.Render(message, f.StyleFor(w)))

	return err
}
