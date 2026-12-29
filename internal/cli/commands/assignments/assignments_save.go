package assignments

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// saveAssignment previews the hosts of spec's rule, asks for the go-ahead and
// calls save with the hash that binds the rule to the preview. With secrets it
// sends the owner's login session.
func saveAssignment(command *cobra.Command, f *cli.Factory, client api.Client, renv shared.RunEnv, spec api.ConfigAssignmentSpec,
	envTotal int, secrets bool, prompt string, save func(api.ConfigurationClient, string) error) error {
	ctx := command.Context()
	if secrets {
		f.RequireOwner()
	}
	_, writer, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	if spec.WaitForHosts {
		set, err := shared.PreviewKnown(ctx, client, spec.Targets)
		if err != nil {
			return err
		}
		if len(set.Hosts) == 0 {
			return saveWaiting(f, renv, spec, set, prompt, func() error { return save(writer, set.TargetsHash) })
		}
	}
	set, err := shared.PreviewRule(ctx, client, spec.Targets)
	if err != nil {
		return err
	}
	if len(set.Hosts) > spec.MaxTargets {
		return clierr.Usagef("this matches %d hosts now, more than --max-targets %d", len(set.Hosts), spec.MaxTargets)
	}

	request := &shared.RunRequest{Rule: spec.Targets, Title: "Assign to", EnvName: renv.Scope.Env, EnvTotal: envTotal}
	protected := shared.ProtectedEnvsOf(f, renv.Index, set.Hosts)
	shared.ShowPreview(f, renv.Scope, request, set, renv.Index, protected)
	shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("  Targets   %s: at most %d hosts", shared.RuleText(spec.Targets), spec.MaxTargets))
	if spec.MaxBatchSize > 0 {
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("  Batch max %d hosts at once", spec.MaxBatchSize))
	}
	if spec.Mode == "enforce" {
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("  Mode      enforce, revision %d: drifted items are applied on their own, at most 3 times each", spec.Revision))
	} else {
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("  Mode      detect, revision %d: no host is changed", spec.Revision))
	}
	if secrets {
		shared.WriteLine(f.Streams.ErrOut, "  Secrets   you accept these exact hosts to receive secret content")
	}
	for _, env := range protected {
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("Your confirmation of env %q is stored with the assignment.", sanitize.Line(env)))
	}
	if f.DryRun() {
		shared.WriteLine(f.Streams.ErrOut, "Dry run: nothing was saved.")

		return nil
	}
	if err := shared.ConfirmRun(f, request, set, protected, prompt); err != nil {
		return err
	}

	return save(writer, set.TargetsHash)
}

// saveWaiting is the part of saveAssignment for a rule that matches no host yet.
func saveWaiting(f *cli.Factory, renv shared.RunEnv, spec api.ConfigAssignmentSpec, set *api.TargetSet, prompt string, save func() error) error {
	env, _, _ := target.CutEnv(spec.Targets.Selector)
	env = cmp.Or(renv.Scope.Env, env)
	if env == "" {
		return clierr.Usagef("no host matches yet; to wait for the first one, say in which env with --env NAME")
	}
	out := f.Streams.ErrOut
	shared.WriteLine(out, fmt.Sprintf("No host matches yet. The assignment waits for the first one in env %q.", sanitize.Line(env)))
	shared.WriteLine(out, fmt.Sprintf("  Targets   %s: at most %d hosts", shared.RuleText(spec.Targets), spec.MaxTargets))
	shared.WriteLine(out, fmt.Sprintf("  Mode      %s, revision %d", sanitize.Line(spec.Mode), spec.Revision))
	var protected []string
	if renv.Index.Guarded(f, env) {
		protected = []string{env}
		shared.WriteLine(out, fmt.Sprintf("Your confirmation of env %q is stored with the assignment.", sanitize.Line(env)))
	}
	if f.DryRun() {
		shared.WriteLine(out, "Dry run: nothing was saved.")

		return nil
	}
	if err := shared.ConfirmRun(f, &shared.RunRequest{Rule: spec.Targets, EnvName: env}, set, protected, prompt); err != nil {
		return err
	}

	return save()
}

func newAssignmentCreateCommand(f *cli.Factory) *cobra.Command {
	var o assignmentFlags
	command := &cobra.Command{
		Use:   "create NAME --configuration NAME (--on TARGET | --group NAME) --max-targets N",
		Short: "Assign a configuration revision to hosts",
		Long: "Shows the hosts that match now and asks before saving. The rule is stored, with the active env as part of it,\n" +
			"and --max-targets bounds it: a larger match is refused, never cut short. The revision is pinned; publishing a\n" +
			"new one moves nothing.",
		Example: "  machinarchy assignments create web-motd --configuration motd --on tier=web --max-targets 10\n" +
			"  machinarchy assignments create db-motd --configuration motd --revision 2 --group db --max-targets 3\n" +
			"  machinarchy assignments create new-motd --configuration motd --on tier=new --max-targets 10 --env staging --wait-for-hosts",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			name := args[0]
			flags := command.Flags()
			switch {
			case !target.GroupRef(name):
				return clierr.Usagef("%q cannot be an assignment name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(name))
			case o.configuration == "":
				return clierr.Usagef("say which configuration with --configuration")
			case !flags.Changed("on") && !flags.Changed("group"):
				return clierr.Usagef("say which hosts with --on or --group")
			case !flags.Changed("max-targets"):
				return clierr.Usagef("--max-targets is required: the most hosts the assignment may match")
			}
			if err := o.check(command); err != nil {
				return err
			}
			ctx := command.Context()
			client, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			if _, err := configurations.ListConfigAssignments(ctx, ""); err != nil {
				return shared.ConfigurationError("reach configurations", err)
			}
			configuration, err := shared.FindConfiguration(ctx, configurations, o.configuration)
			if err != nil {
				return err
			}
			spec := api.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Mode: cmp.Or(o.mode, "detect"), MaxTargets: o.maxTargets, MaxBatchSize: o.maxBatchSize,
				WaitForHosts: o.waitForHosts}
			if spec.Revision, err = o.pinned(ctx, configurations, configuration.ID); err != nil {
				return err
			}
			o.applyLocal(command, &spec)
			if spec.Revision == 0 {
				spec.Revision = configuration.LatestRevision
			}
			secrets, err := secretRevision(ctx, configurations, configuration.ID, spec.Revision)
			if err != nil {
				return err
			}
			renv, err := shared.NewRunEnv(ctx, f, client)
			if err != nil {
				return err
			}
			var envTotal int
			if spec.Targets, envTotal, err = shared.TargetRule(ctx, client, renv, o.on, o.except, o.groups); err != nil {
				return err
			}

			return saveAssignment(command, f, client, renv, spec, envTotal, secrets, "Create it?", func(writer api.ConfigurationClient, hash string) error {
				a, err := writer.CreateConfigAssignment(ctx, name, spec, hash)
				if err != nil {
					return shared.ConfigurationError("create assignment", err)
				}

				return shared.PrintStored(command, f, a, fmt.Sprintf("Created assignment %s of %s revision %d. No host is changed.",
					sanitize.Line(a.Name), sanitize.Line(configuration.Name), a.Revision))
			})
		},
	}
	o.register(command, f)

	return command
}

//nolint:gocognit // predates the limit; split when next reworked
func newAssignmentUpdateCommand(f *cli.Factory) *cobra.Command {
	var o assignmentFlags
	var accept bool
	command := &cobra.Command{
		Use:   "update NAME [flags]",
		Short: "Change an assignment; what you do not name stays as it is",
		Long: "Changes an assignment and makes you its last editor. --on and --group replace all of its hosts, in the\n" +
			"active env. --configuration without --revision pins the latest revision of that configuration. --accept saves it\n" +
			"unchanged, which is how an owner accepts hosts again after they changed. The name cannot change.",
		Example: "  machinarchy assignments update web-motd --revision 3\n" +
			"  machinarchy assignments update web-motd --max-targets 20\n" +
			"  machinarchy assignments update web-motd --accept",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			flags := command.Flags()
			if !accept && !slices.ContainsFunc([]string{"configuration", "revision", "on", "group", "except", "max-targets", "max-batch-size", "local-convergence", "local-interval", "local-window"}, flags.Changed) {
				return clierr.Usagef("say what to change, for example --revision or --on, or --accept")
			}
			if err := o.check(command); err != nil {
				return err
			}
			ctx := command.Context()
			client, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			current, err := findAssignment(ctx, configurations, args[0])
			if err != nil {
				return err
			}
			spec := current.ConfigAssignmentSpec
			spec.WaitForHosts = o.waitForHosts
			if flags.Changed("configuration") {
				configuration, err := shared.FindConfiguration(ctx, configurations, o.configuration)
				if err != nil {
					return err
				}
				spec.ConfigurationID, spec.Revision = configuration.ID, configuration.LatestRevision
			}
			if flags.Changed("revision") {
				if spec.Revision, err = o.pinned(ctx, configurations, spec.ConfigurationID); err != nil {
					return err
				}
			}
			if flags.Changed("max-targets") {
				spec.MaxTargets = o.maxTargets
			}
			if flags.Changed("max-batch-size") {
				spec.MaxBatchSize = o.maxBatchSize
			}
			if flags.Changed("mode") {
				spec.Mode = o.mode
			}
			o.applyLocal(command, &spec)
			// Replacing secret content needs the owner as much as adding it.
			secrets, err := secretRevision(ctx, configurations, spec.ConfigurationID, spec.Revision)
			if err != nil {
				return err
			}
			replaced, err := secretRevision(ctx, configurations, current.ConfigurationID, current.Revision)
			if err != nil {
				return err
			}
			renv, err := shared.NewRunEnv(ctx, f, client)
			if err != nil {
				return err
			}
			var envTotal int
			if flags.Changed("on") || flags.Changed("group") {
				if spec.Targets, envTotal, err = shared.TargetRule(ctx, client, renv, o.on, o.except, o.groups); err != nil {
					return err
				}
			} else {
				// A stored rule is not narrowed by the env of this command.
				renv.Scope.Env, renv.EnvID = "", 0
			}

			return saveAssignment(command, f, client, renv, spec, envTotal, secrets || replaced, "Save it?", func(writer api.ConfigurationClient, hash string) error {
				a, err := writer.UpdateConfigAssignment(ctx, current.ID, current.ResourceVersion, spec, hash)
				if err != nil {
					return shared.ConfigurationError("update assignment", err)
				}

				return shared.PrintStored(command, f, a, fmt.Sprintf("Updated assignment %s, revision %d. No host is changed.",
					sanitize.Line(a.Name), a.Revision))
			})
		},
	}
	o.register(command, f)
	command.Flags().BoolVar(&accept, "accept", false, "Save it unchanged, accepting the hosts shown again")

	return command
}
