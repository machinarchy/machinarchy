package templates

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// maskMark is how masked text looks: every byte of it becomes a star. A few
// stars are ordinary shell text, as in "**/*.log".
const maskMark = "***"

// specFromRun reads a run as a template, shows it and asks whether to save it
// as name.
func specFromRun(command *cobra.Command, f *cli.Factory, name, ref string, withHosts bool) (api.RunTemplateSpec, error) {
	var spec api.RunTemplateSpec
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return spec, err
	}
	id, err := shared.ResolveRunID(command.Context(), client, ref)
	if err != nil {
		return spec, err
	}
	op, err := client.GetOperation(command.Context(), id)
	if err != nil {
		return spec, fmt.Errorf("get run: %w", err)
	}
	if err := shared.CheckOperation(op, "GET /api/v1/managed/operations/"+id); err != nil {
		return spec, err
	}
	if spec, err = templateOfRun(op, withHosts); err != nil {
		return spec, err
	}

	document, err := yaml.Marshal(spec)
	if err != nil {
		return spec, err
	}
	say := func(text string) { shared.WriteLine(f.Streams.ErrOut, text) }
	say(fmt.Sprintf("Template %s, from run %s:\n", sanitize.Line(name), shared.ShortRunID(op.ID)))
	say(sanitize.Text(string(document)))
	say("Every argument is saved as it is, and whoever may run commands can read it. Do not save one that holds a secret.")
	if spec.Targets == nil {
		say("No default hosts are saved: name them with --on when you run it, or use --with-hosts here.")
	}
	if op.Spec.Program().Detach {
		say("The run was detached. A template does not keep that: add --detach when you run it.")
	}

	return spec, f.RequireConfirmation(fmt.Sprintf("Save it as template %s?", sanitize.Line(name)))
}

// templateOfRun is the template that runs the program of op again, with every
// argument fixed.
func templateOfRun(op *api.Operation, withHosts bool) (api.RunTemplateSpec, error) {
	var spec api.RunTemplateSpec
	short := shared.ShortRunID(op.ID)
	if from := op.Spec.Template; from != nil {
		name := sanitize.Line(from.Name)

		return spec, clierr.Newf(clierr.ExitUsage, "machinarchy templates show "+name,
			"run %s came from template %s, revision %d; use that one", short, name, from.Revision)
	}
	program := op.Spec.Program()
	if program == nil {
		return spec, clierr.Usagef("run %s did not run a program (%s); only a program can be saved as a template",
			short, sanitize.Line(op.Spec.Task.Name))
	}
	if len(program.Argv) == 0 {
		return spec, clierr.Newf(clierr.ExitAuth, "", "the command of run %s is hidden from you; saving it needs runs:execute", short)
	}
	for i, arg := range program.Argv {
		if strings.Contains(arg, maskMark) {
			// The argument is not repeated: the rest of it may matter too.
			return spec, clierr.Newf(clierr.ExitUsage, "machinarchy templates create NAME --file FILE",
				"part %d of the command of run %s looks masked (%s), so the template would not run the same command", i+1, short, maskMark)
		}
	}

	spec = api.RunTemplateSpec{Program: program.Argv[0], TimeoutSeconds: program.TimeoutSeconds,
		Concurrency: program.Concurrency, Retry: program.Retry}
	for _, arg := range program.Argv[1:] {
		spec.Args = append(spec.Args, api.RunTemplateArg{Value: &arg})
	}
	if withHosts {
		hosts := make([]string, len(op.Status.Targets))
		for i, target := range op.Status.Targets {
			hosts[i] = target.Spec.DisplayName
		}
		if len(hosts) == 0 {
			return spec, clierr.Usagef("run %s has no hosts to save", short)
		}
		spec.Targets = &api.TargetRule{Include: hosts}
	}

	return spec, nil
}
