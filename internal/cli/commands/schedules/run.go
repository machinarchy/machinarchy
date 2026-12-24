package schedules

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// newScheduleRunCommand starts a schedule's command now. It is an ordinary run
// by the person who asks: nothing is sent to the schedules API, so the
// timetable, the next time and what came of the last one stay.
func newScheduleRunCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "run NAME",
		Short: "Run a schedule's command now, without waiting for its time",
		Long: "Runs what the schedule runs, on the hosts it would reach now, to try it. It is an ordinary run by you: your\n" +
			"permissions, the preview, protected environments and approval apply as in 'machinarchy run'. The schedule\n" +
			"does not change.",
		Example:     "  machinarchy schedules run backup\n  machinarchy --dry-run schedules run backup",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			return runSchedule(command, f, args[0])
		},
	}
}

func runSchedule(command *cobra.Command, f *cli.Factory, ref string) error {
	ctx := command.Context()
	client, schedules, err := scheduleClient(command, f)
	if err != nil {
		return err
	}
	s, err := findSchedule(ctx, schedules, ref)
	if err != nil {
		return err
	}
	renv, err := shared.NewRunEnv(ctx, f, client)
	if err != nil {
		return err
	}
	request, options, err := scheduleRequest(ctx, client, *s)
	if err != nil {
		return err
	}
	set, err := shared.PreviewRule(ctx, client, request.Rule)
	if err != nil {
		return err
	}
	if limit := s.Spec.MaxTargets; s.Spec.Targets != nil && len(set.Hosts) > limit {
		return clierr.Newf(clierr.ExitConflict, "machinarchy schedules update "+sanitize.Line(s.Name)+" --max-targets N",
			"the schedule's rule now reaches %d hosts and it allows %d. Nothing ran", len(set.Hosts), limit)
	}
	// A chosen env must not be passed over.
	if env := strings.TrimSpace(f.Config().Environment()); env != "" && !strings.EqualFold(env, target.AnyEnv) {
		if slices.ContainsFunc(set.Hosts, func(h api.Host) bool { return h.Metadata.EnvironmentID != renv.EnvID }) {
			return clierr.Newf(clierr.ExitUsage, "add --env any to run it on the schedule's hosts",
				"this schedule reaches hosts outside env %q. Nothing ran", sanitize.Line(env))
		}
		request.EnvName = renv.Scope.Env
	}
	if !s.Enabled {
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("Note: schedule %s is %s. This runs its command once, as you; the schedule stays as it is.",
			sanitize.Line(s.Name), scheduleState(*s)))
	}

	return shared.RunPrepared(command, f, client, renv, request, set, options)
}

// scheduleRequest is the run a schedule describes. Hosts it keeps by ID are
// named as they are called now; one that is gone stops the run.
func scheduleRequest(ctx context.Context, client api.Client, s api.Schedule) (*shared.RunRequest, shared.RunOptions, error) {
	request := &shared.RunRequest{Title: "Run on", Note: "(schedule " + sanitize.Line(s.Name) + ")"}
	var options shared.RunOptions
	if run := s.Spec.Program(); run != nil {
		if len(run.Argv) == 0 {
			return nil, options, clierr.Newf(clierr.ExitAuth, "", "your role cannot run commands, so the server hides what this schedule runs")
		}
		request.Run, options.Detach = run, run.Detach
	} else {
		request.Do = s.Spec.Capability()
	}

	if s.Spec.Targets != nil {
		request.Rule = *s.Spec.Targets

		return request, options, nil
	}
	hosts, err := shared.ListAllHosts(ctx, client, api.HostQuery{})
	if err != nil {
		return nil, options, fmt.Errorf("list hosts: %w", err)
	}
	for _, id := range s.Spec.HostIDs {
		at := slices.IndexFunc(hosts, func(h api.Host) bool { return h.Metadata.ID == id })
		if at < 0 {
			return nil, options, clierr.Newf(clierr.ExitNotFound, "machinarchy schedules show "+sanitize.Line(s.Name),
				"a host of this schedule no longer exists. Nothing ran")
		}
		request.Rule.Include = append(request.Rule.Include, hosts[at].Metadata.Name)
	}

	return request, options, nil
}
