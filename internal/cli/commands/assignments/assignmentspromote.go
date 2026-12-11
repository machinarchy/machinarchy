package assignments

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newAssignmentPromoteCommand(f *cli.Factory) *cobra.Command {
	var from string
	var waitTimeout time.Duration
	command := &cobra.Command{
		Use:   "promote NAME --from OTHER",
		Short: "Move an assignment to the revision another one pins, and plan it",
		Long: "Pins NAME to the revision that assignment OTHER, of the same configuration, pins now, then shows the plan.\n" +
			"Nothing is applied: apply the plan with `assignments apply`. It asks first, as `assignments update` does,\n" +
			"and is refused while a plan or apply of NAME is unfinished. In enforce mode the server may then apply the\n" +
			"new revision on its own.",
		Example:     "  machinarchy assignments promote prod-motd --from staging-motd",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			if from == "" {
				return clierr.Usagef("say which assignment to promote from with --from")
			}

			return moveAssignment(command, f, args[0], waitTimeout, assignmentMove{from: from})
		},
	}
	command.Flags().StringVar(&from, "from", "", "Assignment whose revision to take")
	command.Flags().DurationVar(&waitTimeout, "wait-timeout", 0, "Stop waiting for the plan after this long (exit 5); it keeps going")

	return command
}

func newAssignmentRollbackCommand(f *cli.Factory) *cobra.Command {
	var to string
	var waitTimeout time.Duration
	command := &cobra.Command{
		Use:   "rollback NAME --to (N | sha256:DIGEST)",
		Short: "Move an assignment back to an earlier revision, and plan it",
		Long: "Pins NAME to an earlier revision, then shows the plan. Nothing is applied: apply the plan with\n" +
			"`assignments apply`. It asks first, as `assignments update` does, and is refused while a plan or apply of\n" +
			"NAME is unfinished. In enforce mode the server may then apply that revision on its own. Items the earlier\n" +
			"revision does not declare stay on the hosts.",
		Example:     "  machinarchy assignments rollback prod-motd --to 2",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			if to == "" {
				return clierr.Usagef("say which revision to go back to with --to")
			}
			number, digest, err := shared.ParseRevision(to)
			if err != nil {
				return clierr.Usagef("--to must be a revision number, or sha256: and all 64 lowercase hexadecimal characters")
			}

			return moveAssignment(command, f, args[0], waitTimeout, assignmentMove{to: number, digest: digest})
		},
	}
	command.Flags().StringVar(&to, "to", "", "Earlier revision: a number or sha256:DIGEST")
	command.Flags().DurationVar(&waitTimeout, "wait-timeout", 0, "Stop waiting for the plan after this long (exit 5); it keeps going")

	return command
}

// assignmentMove is a promotion when from is set, otherwise a rollback to a
// revision number or digest.
type assignmentMove struct {
	from   string
	to     uint64
	digest string
}

func moveAssignment(command *cobra.Command, f *cli.Factory, name string, waitTimeout time.Duration, move assignmentMove) error {
	if waitTimeout < 0 {
		return clierr.Usagef("--wait-timeout cannot be negative")
	}
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	ctx := command.Context()
	client, configurations, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	current, err := findAssignment(ctx, configurations, name)
	if err != nil {
		return err
	}
	spec := current.ConfigAssignmentSpec
	verb, prompt := "roll back", "Roll it back?"
	var source *api.ConfigAssignment
	switch {
	case move.from != "":
		verb, prompt = "promote", "Promote it?"
		if source, err = findAssignment(ctx, configurations, move.from); err != nil {
			return err
		}
		if source.ConfigurationID != current.ConfigurationID {
			return clierr.Usagef("%s uses another configuration than %s", sanitize.Line(source.Name), sanitize.Line(current.Name))
		}
		spec.Revision = source.Revision
	case move.digest != "":
		revision, err := shared.RevisionByDigest(ctx, configurations, current.ConfigurationID, move.digest)
		if err != nil {
			return err
		}
		spec.Revision = revision.Number
	default:
		spec.Revision = move.to
	}
	switch {
	case spec.Revision == current.Revision:
		return clierr.Usagef("%s already pins revision %d", sanitize.Line(current.Name), current.Revision)
	case source == nil && spec.Revision > current.Revision:
		return clierr.Usagef("revision %d is later than the pinned revision %d, so it is not a rollback", spec.Revision, current.Revision)
	}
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
	// A stored rule is not narrowed by the env of this command.
	renv.Scope.Env, renv.EnvID = "", 0

	return saveAssignment(command, f, client, renv, spec, 0, secrets || replaced, prompt, func(writer api.ConfigurationClient, hash string) error {
		var moved *api.ConfigMove
		var err error
		if source != nil {
			// The ID, so that the server reads the assignment that was shown.
			moved, err = writer.PromoteConfigAssignment(ctx, current.ID, current.ResourceVersion, source.ID, hash)
		} else {
			moved, err = writer.RollbackConfigAssignment(ctx, current.ID, current.ResourceVersion, spec.Revision, hash)
		}
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server cannot %s assignments (it may predate promotion)", verb)
		}
		if err != nil {
			return shared.ConfigurationError(verb+" assignment", err)
		}
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("Assignment %s moved from revision %d to %d. No host is changed.",
			sanitize.Line(current.Name), current.Revision, moved.Assignment.Revision))
		// The source may have moved since it was shown.
		if moved.Assignment.Revision != spec.Revision {
			shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("This differs from revision %d shown above: the other assignment changed.", spec.Revision))
		}
		if moved.Plan == nil {
			return clierr.Newf(clierr.ExitFailure, "machinarchy assignments plan "+sanitize.Line(current.Name),
				"the assignment moved, but no plan was created: %s", sanitize.Line(moved.PlanError))
		}

		return followPlan(command, f, printer, client, configurations, moved.Plan, current.Name, true, waitTimeout) //nolint:contextcheck // the context travels in command
	})
}
