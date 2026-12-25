package home

import (
	"context"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// readEnvs learns what the suggested run has to say about the environment: the
// one typed for this call, or the names of all when none is chosen. Without an
// answer the suggestion falls back to a host name.
func (doc *homeDocument) readEnvs(ctx context.Context, f *cli.Factory, client api.Client, signedIn profile.Target) {
	if server, _ := f.Config().Server(signedIn.ServerName); !strings.EqualFold(strings.TrimSpace(server.Env), signedIn.Environment) {
		doc.typedEnv = signedIn.Environment
	}
	if shared.EnvChosen(f) {
		return
	}
	doc.envNames = map[int]string{}
	environments, err := client.ListEnvironments(ctx)
	if err != nil {
		return
	}
	for _, environment := range environments {
		doc.envNames[environment.ID] = environment.Name
	}
}

// homeSuggestion is the one next step (03-ux.md section 1): the most urgent
// problem first, then adding a host, then an example run.
func homeSuggestion(doc *homeDocument) string {
	if doc.HostsError != "" {
		return "machinarchy hosts"
	}
	for _, host := range sortedByUrgency(doc.hostList) {
		status, _ := shared.HostReadiness(host)
		name := sanitize.Line(host.Metadata.Name)
		switch status {
		case shared.StatusKeyChange, shared.StatusNoConnect, shared.StatusAttention:
			return "machinarchy hosts show " + name
		case shared.StatusKey:
			return "machinarchy hosts trust " + name
		}
	}
	if len(doc.hostList) == 0 {
		return "machinarchy hosts add"
	}

	return runSuggestion(doc)
}

// runSuggestion is an example run that works as printed, also in a script: on
// the hosts of a tag or on all of them, in one environment.
func runSuggestion(doc *homeDocument) string {
	on, matches := "all", doc.hostList
	if tag := firstTag(doc.hostList); tag != "" {
		key, value, _ := strings.Cut(tag, "=")
		on, matches = tag, nil
		for _, host := range doc.hostList {
			if host.Metadata.Labels[key] == value {
				matches = append(matches, host)
			}
		}
	}
	env, count, ok := doc.typedEnv, len(matches), true
	if doc.envNames != nil {
		env, count, ok = suggestedEnv(doc.envNames, matches)
	}
	// A host name works in every environment. It stands in when the hosts are in
	// none that has a name, or may be more than one run takes.
	if !ok || count > shared.MaxRunTargets || (doc.Hosts != nil && doc.Hosts.Truncated) {
		on, env = shared.CommandText([]string{sanitize.Line(matches[0].Metadata.Name)}), doc.typedEnv
	}
	if env != "" {
		on += " --env " + shared.CommandText([]string{sanitize.Line(env)})
	}

	return "machinarchy run --on " + on + " -- uptime"
}

// suggestedEnv is the environment to name for a run on hosts and how many of
// them it holds: "" when `run` finds them without it, which is when all are in
// "default". It is not ok when none is in an environment with a name.
func suggestedEnv(names map[int]string, hosts []api.Host) (env string, count int, ok bool) {
	counts := map[string]int{}
	for _, host := range hosts {
		counts[names[host.Metadata.EnvironmentID]]++
	}
	if n := counts[shared.DefaultEnvName]; n > 0 {
		if n == len(hosts) {
			return "", n, true
		}

		return shared.DefaultEnvName, n, true
	}
	for name := range counts {
		if name != "" && (env == "" || name < env) {
			env = name
		}
	}

	return env, counts[env], env != ""
}

// firstTag returns the alphabetically first tag (key=value) that is safe to
// show in a command, or "".
func firstTag(hosts []api.Host) string {
	best := ""
	for _, host := range hosts {
		for key, value := range host.Metadata.Labels {
			if shared.ReservedLabelKeys[key] || value == "" || !shared.LabelKeyPattern.MatchString(key) || !shared.LabelValuePattern.MatchString(value) {
				continue
			}
			if tag := key + "=" + value; best == "" || tag < best {
				best = tag
			}
		}
	}

	return best
}
