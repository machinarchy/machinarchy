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
	var rule api.TargetRule
	envName, envTotal := renv.Scope.Env, 0
	if named {
		rule, envTotal, err = namedTargets(command, client, renv, o)
	} else {
		// Without a chosen env the preview must not claim that one limits the run.
		envName = ""
		rule, err = defaultTargets(f, template.Name, spec.Targets)
	}
	if err != nil {
		return err
	}
	set, err := shared.PreviewRule(ctx, client, rule)
	if err != nil {
		return err
	}

	concurrency := o.ConcurrencyFor(detached, len(set.Hosts), spec.Concurrency)
	run := &api.RunSpec{Argv: argv, TimeoutSeconds: seconds, Detach: detached, Concurrency: concurrency}
	if o.Retry > 0 {
		run.Retry = &api.RetrySpec{MaxAttempts: o.Retry, BackoffSeconds: o.RetryBackoffSeconds}
	}
	request := &shared.RunRequest{Rule: rule, Title: "Run on", EnvName: envName, EnvTotal: envTotal, IdempotencyKey: o.IdempotencyKey, Reason: o.Reason,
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

// namedTargets is the rule of --on and --group within the env, and how many
// hosts the env has.
func namedTargets(command *cobra.Command, client api.Client, renv shared.RunEnv, o *shared.RunOptions) (api.TargetRule, int, error) {
	var none api.TargetRule
	plan, err := target.Parse(o.On, o.Except, renv.Scope.Env, o.HostGroups...)
	if err != nil {
		return none, 0, err
	}
	var names []string
	if plan.NeedsHosts() || renv.Scope.Env != "" {
		hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{EnvironmentID: renv.EnvID})
		if err != nil {
			return none, 0, fmt.Errorf("list hosts: %w", err)
		}
		for _, host := range hosts {
			names = append(names, host.Metadata.Name)
		}
	}
	rule, err := plan.Rule(names)

	return rule, len(names), err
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
