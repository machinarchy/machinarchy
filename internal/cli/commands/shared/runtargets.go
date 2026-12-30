package shared

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// AllEnvironments is how a screen says that no environment limits the hosts.
const AllEnvironments = "all environments"

// noEnvironment stands for hosts that are not in any environment.
const noEnvironment = "no environment"

// EnvChosen reports whether --env, MACHINARCHY_ENV or `envs use` says which
// environment to work in; "any" is a choice too.
func EnvChosen(f *cli.Factory) bool {
	return strings.TrimSpace(f.Config().Environment()) != ""
}

// RunTargets is where a run goes: the rule, the hosts it reaches now, and how
// many hosts its environment has.
type RunTargets struct {
	Rule     api.TargetRule
	Set      *api.TargetSet
	EnvTotal int
}

// ResolveRunTargets reads --on, --except and --group of `run`. With an
// environment chosen it is the limit. With none chosen, host names are found
// in any environment, and everything else runs in the one environment that
// holds the matches: `default` without a question, another one only when a
// person at a terminal sees it, several only when that person picks. A script
// is refused before anything is sent, and --yes answers none of this.
//
// What is stored (schedules, assignments) does not come here: with nothing
// chosen it keeps `default` in its rule, see TargetRule.
func ResolveRunTargets(command *cobra.Command, f *cli.Factory, client api.Client, renv RunEnv, o *RunOptions) (RunEnv, RunTargets, error) {
	ctx := command.Context()
	if EnvChosen(f) {
		rule, total, err := TargetRule(ctx, client, renv, o.On, o.Except, o.HostGroups)
		if err != nil {
			return renv, RunTargets{}, err
		}
		set, err := PreviewMatched(ctx, client, rule)

		return renv, RunTargets{Rule: rule, Set: set, EnvTotal: total}, err
	}

	renv.Scope.Env, renv.EnvID = "", 0
	plan, err := target.Parse(o.On, o.Except, "", o.HostGroups...)
	if err != nil {
		return renv, RunTargets{}, err
	}
	var hosts []api.Host
	if plan.NeedsHosts() {
		if hosts, err = ListAllHosts(ctx, client, api.HostQuery{}); err != nil {
			return renv, RunTargets{}, fmt.Errorf("list hosts: %w", err)
		}
	}
	rule, err := plan.Rule(hostNames(hosts))
	if err != nil {
		return renv, RunTargets{}, err
	}
	if plan.OnlyNames() {
		set, err := PreviewMatched(ctx, client, rule)
		if err == nil {
			if envs := envCounts(renv.Index, set.Hosts); len(envs) == 1 && envs[0].name != "" {
				renv.Scope.Env = envs[0].name
			}
		}

		return renv, RunTargets{Rule: rule, Set: set}, err
	}

	return narrowToEnv(command, f, client, renv, o, plan, rule, hosts)
}

// narrowToEnv picks the environment of a rule made without one and limits the
// rule to it. hosts are those already read, nil for none.
func narrowToEnv(command *cobra.Command, f *cli.Factory, client api.Client, renv RunEnv, o *RunOptions, plan target.Plan, rule api.TargetRule, hosts []api.Host) (RunEnv, RunTargets, error) {
	ctx := command.Context()
	matches := includedHosts(rule, hosts)
	if len(rule.Include) == 0 {
		set, err := PreviewKnown(ctx, client, rule)
		if err != nil {
			return renv, RunTargets{}, err
		}
		matches = set.Hosts
	}
	envs := envCounts(renv.Index, matches)
	if len(envs) == 0 {
		return renv, RunTargets{}, clierr.Newf(clierr.ExitNotFound, "check the tags and names with: machinarchy hosts",
			"no hosts match %s in any environment", targetText(o))
	}
	picked, err := pickEnv(command, f, o, envs, len(matches))
	if err != nil {
		return renv, RunTargets{}, err
	}

	total := 0
	if picked != nil {
		renv.Scope.Env, renv.EnvID = picked.name, picked.id
		if hosts == nil {
			if hosts, err = ListAllHosts(ctx, client, api.HostQuery{EnvironmentID: picked.id}); err != nil {
				return renv, RunTargets{}, fmt.Errorf("list hosts: %w", err)
			}
		}
		inEnv := map[string]bool{}
		for _, host := range hosts {
			if host.Metadata.EnvironmentID == picked.id {
				inEnv[strings.ToLower(host.Metadata.Name)] = true
			}
		}
		total = len(inEnv)
		if rule, err = plan.Narrow(rule, picked.name, inEnv); err != nil {
			return renv, RunTargets{}, err
		}
	}
	set, err := PreviewMatched(ctx, client, rule)

	return renv, RunTargets{Rule: rule, Set: set, EnvTotal: total}, err
}

// envCount is how many of the matches one environment holds.
type envCount struct {
	id, hosts int
	// name is "" for hosts in no environment this caller can name.
	name string
}

func (e envCount) label() string {
	if e.name == "" {
		return noEnvironment
	}

	return sanitize.Line(e.name)
}

func (e envCount) option() string { return fmt.Sprintf("%s (%s)", e.label(), Plural(e.hosts, "host")) }

// flag is the --env value that reaches these hosts.
func (e envCount) flag() string {
	if e.name == "" {
		return target.AnyEnv
	}

	return e.name
}

// envCounts counts hosts by environment, in the order of the names, those
// without one last.
func envCounts(index EnvIndex, hosts []api.Host) []envCount {
	var counts []envCount
	for _, host := range hosts {
		name := index.nameOf(host.Metadata.EnvironmentID)
		i := slices.IndexFunc(counts, func(c envCount) bool { return c.name == name })
		if i < 0 {
			i = len(counts)
			counts = append(counts, envCount{id: host.Metadata.EnvironmentID, name: name})
		}
		counts[i].hosts++
	}
	slices.SortFunc(counts, func(a, b envCount) int {
		if (a.name == "") != (b.name == "") {
			return strings.Compare(b.name, a.name)
		}

		return strings.Compare(a.name, b.name)
	})

	return counts
}

func countsText(envs []envCount) string {
	parts := make([]string, len(envs))
	for i, env := range envs {
		parts[i] = fmt.Sprintf("%s %d", env.label(), env.hosts)
	}

	return Summarize(parts, 10)
}

// pickEnv decides which environment a run without a chosen one works in; nil
// is all of them.
func pickEnv(command *cobra.Command, f *cli.Factory, o *RunOptions, envs []envCount, total int) (*envCount, error) {
	what, asks := targetText(o), f.Prompter().Interactive
	refuse := func(format string, args ...any) error {
		return clierr.Detailed(clierr.ExitUsage, fmt.Errorf(format, args...),
			"no environment is chosen, and nothing can be asked. Nothing ran.", commandWithEnv(command, envs[0].flag()))
	}
	if len(envs) == 1 {
		env := &envs[0]
		switch {
		case strings.EqualFold(env.name, DefaultEnvName):
			return env, nil
		case !asks:
			return nil, refuse("%s matches no host in %s, only in %s.", what, DefaultEnvName, env.option())
		case f.Yes():
			// --yes was given for the run, not for this environment.
			agreed, err := f.Prompter().YesNo(fmt.Sprintf("%s matches only in %s. Use it?", what, env.option()), false)
			if err != nil || !agreed {
				return nil, clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
			}
		}
		if env.name == "" {
			return nil, nil //nolint:nilnil // these hosts are in no environment, so none limits the run
		}

		return env, nil
	}
	if !asks {
		return nil, refuse("%s matches hosts in several environments: %s.", what, countsText(envs))
	}

	var options []string
	var named []*envCount
	for i := range envs {
		if envs[i].name != "" {
			named = append(named, &envs[i])
			options = append(options, envs[i].option())
		}
	}
	options = append(options, fmt.Sprintf("all of them (%s)", Plural(total, "host")))
	n, err := f.Prompter().Choice(fmt.Sprintf("%s matches hosts in several environments. Run where?", what), options, -1)
	if err != nil {
		return nil, clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
	}
	if n == len(named) {
		return nil, nil //nolint:nilnil // the person chose every environment
	}

	return named[n], nil
}

// targetText names what a run was aimed at, as it was typed.
func targetText(o *RunOptions) string {
	var parts []string
	for _, name := range o.HostGroups {
		parts = append(parts, "--group "+sanitize.Line(name))
	}
	if on := strings.TrimSpace(o.On); on != "" {
		parts = append(parts, sanitize.Line(on))
	}

	return strings.Join(parts, " ")
}

// commandWithEnv is the command that was typed, with --env added.
func commandWithEnv(command *cobra.Command, env string) string {
	words := strings.Fields(command.CommandPath())
	add := func(flag *pflag.Flag) {
		if flag.Name == "env" {
			return
		}
		name := "--" + flag.Name
		if list, ok := flag.Value.(pflag.SliceValue); ok {
			for _, value := range list.GetSlice() {
				words = append(words, name, value)
			}

			return
		}
		switch value := flag.Value.String(); {
		case flag.NoOptDefVal == "":
			words = append(words, name, value)
		case value == flag.NoOptDefVal:
			words = append(words, name)
		default:
			words = append(words, name+"="+value)
		}
	}
	own := command.LocalNonPersistentFlags()
	own.VisitAll(func(flag *pflag.Flag) {
		if flag.Changed {
			add(flag)
		}
	})
	words = append(words, "--env", env)
	command.Flags().Visit(func(flag *pflag.Flag) {
		if own.Lookup(flag.Name) == nil {
			add(flag)
		}
	})
	args, dash := command.Flags().Args(), command.ArgsLenAtDash()
	if dash >= 0 {
		args = append(append(slices.Clone(args[:dash]), "--"), args[dash:]...)
	}

	return CommandText(append(words, args...))
}

func hostNames(hosts []api.Host) []string {
	names := make([]string, len(hosts))
	for i, host := range hosts {
		names[i] = host.Metadata.Name
	}

	return names
}

// includedHosts are the hosts a rule of names reaches. The CLI works them out
// itself: a pattern can match more names than one request may hold.
func includedHosts(rule api.TargetRule, hosts []api.Host) []api.Host {
	names := func(list []string, host api.Host) bool {
		return slices.ContainsFunc(list, func(name string) bool { return strings.EqualFold(name, host.Metadata.Name) })
	}
	var found []api.Host
	for _, host := range hosts {
		if names(rule.Include, host) && !names(rule.Exclude, host) {
			found = append(found, host)
		}
	}

	return found
}

// noHostsMatch says that a rule reaches no host, which environment was
// searched and, when the caller may see them, where the matches are.
func noHostsMatch(ctx context.Context, client api.Client, rule api.TargetRule) error {
	plain := CheckTargetCount(0)
	env, rest, ok := target.CutEnv(rule.Selector)
	if !ok {
		return plain
	}
	wider := rule
	wider.Selector, wider.All = rest, rest == "" && len(rule.Groups) == 0
	nowhere := clierr.Newf(clierr.ExitNotFound, "check the tags and names with: machinarchy hosts", "no hosts match in environment %q", sanitize.Line(env))
	set, err := client.PreviewTargets(ctx, wider)
	if err != nil || len(set.Hosts) == 0 {
		return nowhere
	}
	index, err := loadEnvIndex(ctx, client)
	if err != nil {
		return nowhere
	}
	envs := envCounts(index, set.Hosts)

	return clierr.Newf(clierr.ExitNotFound, "choose the environment, for example: --env "+shellQuote(envs[0].flag()),
		"no hosts match in environment %q; they are in: %s", sanitize.Line(env), countsText(envs))
}

// notInEnv adds to an error about names or patterns outside the environment
// where the matching hosts are.
func notInEnv(ctx context.Context, client api.Client, renv RunEnv, plan target.Plan, cause error) error {
	var coded *clierr.Error
	if plan.Env == "" || !errors.As(cause, &coded) || coded.Code != clierr.ExitNotFound {
		return cause
	}
	hosts, err := ListAllHosts(ctx, client, api.HostQuery{})
	if err != nil {
		return cause
	}
	var found []api.Host
	for _, host := range hosts {
		if host.Metadata.EnvironmentID != renv.EnvID && slices.ContainsFunc(plan.Names, func(name string) bool { return target.Glob(name, host.Metadata.Name) }) {
			found = append(found, host)
		}
	}
	if len(found) == 0 {
		return cause
	}
	envs := envCounts(renv.Index, found)

	return clierr.Newf(clierr.ExitNotFound, "choose the environment, for example: --env "+shellQuote(envs[0].flag()),
		"%s; matching hosts are in: %s", coded.Error(), countsText(envs))
}
