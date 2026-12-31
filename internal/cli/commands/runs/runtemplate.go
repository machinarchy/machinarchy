package runs

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// executeTemplate is `run --template NAME`: read the revision, resolve the
// hosts, show them with the command, confirm, submit, then wait (ADR-106).
func executeTemplate(command *cobra.Command, f *cli.Factory, o *shared.RunOptions, pos, program []string) error {
	ctx := command.Context()
	flags := command.Flags()
	named := flags.Changed("on") || flags.Changed("group")
	if err := checkTemplateArgs(command, o, pos, program); err != nil {
		return err
	}
	values, err := shared.TemplateValues(o.Params)
	if err != nil {
		return err
	}

	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return err
	}
	templates, err := shared.RunTemplates(client)
	if err != nil {
		return err
	}
	template, revision, err := shared.ReadRunTemplate(ctx, templates, o.Template, o.TemplateRevision)
	if err != nil {
		return err
	}
	spec := revision.Spec
	argv, err := shared.TemplateArgv(spec, values)
	if err != nil {
		return err
	}
	seconds := spec.TimeoutSeconds
	if o.TimeoutSet {
		seconds = o.TimeoutSeconds
	}
	detached := o.Detach || seconds > shared.MaxAttachedTimeout
	if detached && flags.Changed("wait-timeout") {
		return clierr.Usagef("a detached run is not watched, so --wait-timeout does not apply")
	}

	renv, err := shared.NewRunEnv(ctx, f, client)
	if err != nil {
		return err
	}
	var to shared.RunTargets
	if named {
		renv, to, err = shared.ResolveRunTargets(command, f, client, renv, o)
	} else {
		// Without a chosen env the preview must not claim that one limits the run.
		renv.Scope.Env = ""
		if to.Rule, err = defaultTargets(f, template.Name, spec.Targets); err == nil {
			to.Set, err = shared.PreviewMatched(ctx, client, to.Rule)
		}
	}
	if err != nil {
		return err
	}
	set := to.Set

	concurrency := o.ConcurrencyFor(detached, len(set.Hosts), spec.Concurrency)
	run := &api.RunSpec{Argv: argv, TimeoutSeconds: seconds, Detach: detached, Concurrency: concurrency}
	if o.Retry > 0 {
		run.Retry = &api.RetrySpec{MaxAttempts: o.Retry, BackoffSeconds: o.RetryBackoffSeconds}
	}
	request := &shared.RunRequest{Rule: to.Rule, Title: "Run on", EnvName: renv.Scope.Env, EnvTotal: to.EnvTotal, IdempotencyKey: o.IdempotencyKey, Reason: o.Reason, AskApproval: o.AskApproval,
		Run: run, Note: fmt.Sprintf("(template %s, revision %d)", sanitize.Line(template.Name), revision.Number),
		Template: &api.TemplateRun{Ref: template.ID, Revision: revision.Number, Values: values, Detach: detached}}
	if o.TimeoutSet {
		request.Template.TimeoutSeconds = seconds
	}

	return shared.RunPrepared(command, f, client, renv, request, set, *o)
}

// checkTemplateArgs refuses what cannot go with --template.
func checkTemplateArgs(command *cobra.Command, o *shared.RunOptions, pos, program []string) error {
	flags := command.Flags()
	switch {
	case len(pos) > 0 || len(program) > 0 || flags.Changed("do") || flags.Changed("input-json"):
		return clierr.Newf(clierr.ExitUsage, "give the template's parameters with --param KEY=VALUE",
			"--template takes no program, arguments or capability")
	case flags.Changed("except") && !flags.Changed("on") && !flags.Changed("group"):
		return clierr.Usagef("--except needs --on or --group")
	case flags.Changed("wait-timeout") && flags.Changed("detach"):
		return clierr.Usagef("--wait-timeout needs a run that is watched; --detach returns at once")
	case flags.Changed("on") && strings.TrimSpace(o.On) == "":
		return clierr.Usagef("--on needs a target")
	}

	return nil
}

// defaultTargets is the template's own target, used as saved.
func defaultTargets(f *cli.Factory, name string, saved *api.TargetRule) (api.TargetRule, error) {
	var none api.TargetRule
	if saved == nil {
		return none, clierr.Newf(clierr.ExitUsage, "for example: machinarchy run --template "+sanitize.Line(name)+" --on tier=web",
			"this template has no default target; say where to run it with --on")
	}
	// A chosen env must not be passed over.
	env := strings.TrimSpace(f.Config().Environment())
	if env != "" && !strings.EqualFold(env, target.AnyEnv) {
		return none, clierr.Newf(clierr.ExitUsage, "add --on to stay in the env, or --env any to use the template's target",
			"the env does not limit a template's default target; add --on")
	}

	return *saved, nil
}
