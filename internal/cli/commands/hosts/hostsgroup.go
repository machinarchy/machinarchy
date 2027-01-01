package hosts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// labelLimits mirror the controller's label rules; the CLI may not import the
// controller's packages (ADR-035), so they are copied and checked server-side too.
const (
	maxLabelLength = 63
	maxLabels      = 50
)

// NewHostsCommand lists hosts and manages them one by one.
func NewHostsCommand(f *cli.Factory) *cobra.Command {
	var status, selector, group string
	command := &cobra.Command{
		Use:   "hosts [--status ready|attention|all]",
		Short: "List, show, tag, trust and remove hosts",
		Long: "Lists the machines Machinarchy manages: name, env, address, how it reaches them (ssh or agent), a plain status and tags.\n" +
			"Statuses: ready, waiting for key approval, key changed, checking, cannot connect, needs attention.\n" +
			"Use --env to look at one env.",
		Example: "  machinarchy hosts\n  machinarchy hosts --status attention\n  machinarchy hosts show web-01\n  machinarchy hosts tag web-01 tier=web canary-",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if command.Flags().Changed("group") && !target.GroupRef(group) {
				return clierr.Usagef("--group takes a group name or ID")
			}

			return listHosts(command, f, status, selector, group)
		},
	}
	command.Flags().StringVar(&status, "status", "all", "Show ready, attention (everything not ready) or all hosts")
	command.Flags().StringVarP(&selector, "tagged", "l", "", "Only hosts with these tags, for example tier=web")
	command.Flags().StringVar(&group, "group", "", "Only hosts of this group")
	shared.RegisterGroupFlagCompletion(command, f, "group")
	command.AddCommand(newHostsGroupsCommand(f), newHostsRelationshipsCommand(f), newHostsAddCommand(f), newHostsImportCommand(f), newHostsShowCommand(f), newHostsPackagesCommand(f), newHostsDriftCommand(f), newHostsTagCommand(f), newHostsMoveCommand(f), newHostsTrustCommand(f), newHostsCheckCommand(f), newHostsPrepareCommand(f), newHostsEnrollCommand(f), newHostsAgentTokensCommand(f), newHostsRevokeAgentCommand(f), newHostsJoinTokensCommand(f), newHostsRemoveCommand(f))
	cli.CompleteFlag(command, "status", cli.CompleteFixed("ready", "attention", "all"))
	cli.CompleteFlag(command, "tagged", shared.CompleteTags(f))
	shared.CompleteChildren(command, shared.CompleteHostNames(f, shared.HasKeyToCheck), "trust")
	shared.CompleteChildren(command, shared.CompleteHostNames(f), "show", "tag", "move", "check", "enroll", "revoke-agent", "remove")

	return command
}

// hostFacts caches what a command looks up about environments and access.
type hostFacts struct {
	envs map[int]string
	how  map[string]string
}

func loadHostFacts(ctx context.Context, client api.Client, hosts []api.Host) (*hostFacts, error) {
	facts := &hostFacts{envs: map[int]string{}, how: map[string]string{}}
	environments, err := client.ListEnvironments(ctx)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	for _, environment := range environments {
		facts.envs[environment.ID] = environment.Name
	}
	inventory, ok := client.(api.InventoryClient)
	if !ok {
		return facts, nil
	}
	for _, host := range hosts {
		id := host.Spec.AccessProfileID
		if id == "" {
			continue
		}
		if _, done := facts.how[id]; done {
			continue
		}
		profile, err := inventory.GetAccessProfile(ctx, id)
		if err != nil {
			facts.how[id] = "?"

			continue
		}
		facts.how[id] = connectorWord(profile.Spec)
	}

	return facts, nil
}

func connectorWord(spec map[string]any) string {
	if kind := shared.SpecString(spec, "connectorKind"); kind != "" {
		return kind
	}

	return "?"
}

func (h *hostFacts) howOf(host api.Host) string {
	if how := h.how[host.Spec.AccessProfileID]; how != "" {
		return how
	}

	return "-"
}

func (h *hostFacts) envOf(host api.Host) string {
	if name := h.envs[host.Metadata.EnvironmentID]; name != "" {
		return name
	}

	return "-"
}

func formatTags(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+labels[key])
	}

	return strings.Join(parts, ",")
}

func listHosts(command *cobra.Command, f *cli.Factory, status, selector, group string) error {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "ready" && status != "attention" && status != "all" {
		return clierr.Usagef("--status must be ready, attention or all")
	}
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return err
	}
	query := api.HostQuery{Selector: selector, Group: group}
	if group != "" {
		// Read the group first: a server without groups ignores the filter and
		// would list every host, while it answers this read with 404.
		groups, err := asGroupClient(client)
		if err != nil {
			return err
		}
		if _, err := findGroup(command.Context(), groups, group); err != nil {
			return err
		}
	}
	if query.EnvironmentID, err = shared.ScopeEnvironment(command.Context(), client, f.Config().Environment()); err != nil {
		return err
	}
	all, err := shared.ListAllHosts(command.Context(), client, query)
	if err != nil {
		return fmt.Errorf("list hosts: %w", err)
	}
	hosts := all[:0:0]
	for _, host := range all {
		plain, _ := shared.HostReadiness(host)
		if status == "all" || (status == "ready") == (plain == shared.StatusReady) {
			hosts = append(hosts, host)
		}
	}

	if printer.Format() != output.FormatTable || f.Config().Quiet() {
		if f.Config().Quiet() && printer.Format() == output.FormatTable {
			names := make([]string, 0, len(hosts))
			for _, host := range hosts {
				names = append(names, host.Metadata.Name)
			}

			return printer.IDs(names)
		}

		return printer.Document(hosts)
	}
	if len(hosts) == 0 {
		return shared.PrintMessage(command, f, msg.Get("list.no_hosts"))
	}
	facts, err := loadHostFacts(command.Context(), client, hosts)
	if err != nil {
		return err
	}

	return printHostTable(command, f, client, printer, facts, hosts)
}

// printHostTable prints the hosts. The agent has a column only when one of
// them is reached through an agent, and the way to update one that is behind
// goes to standard error.
func printHostTable(command *cobra.Command, f *cli.Factory, client api.Client, printer *output.Printer, facts *hostFacts, hosts []api.Host) error {
	agents := loadAgents(command.Context(), client, facts, hosts)
	headers := []string{"NAME", "ENV", "ADDRESS", "HOW", "STATUS", "CHECKED", "TAGS"}
	if agents.asked {
		headers = append(headers, "AGENT")
	}
	rows := make([][]string, 0, len(hosts))
	for _, host := range hosts {
		plain, _ := shared.HostReadiness(host)
		address := host.Spec.AccessTarget.Endpoint
		if address == "" {
			address = "-"
		}
		row := []string{sanitize.Line(host.Metadata.Name), sanitize.Line(facts.envOf(host)), sanitize.Line(address),
			facts.howOf(host), plain, lastCheck(host), sanitize.Line(formatTags(host.Metadata.Labels))}
		if agents.asked {
			row = append(row, agents.text(host.Metadata.ID))
		}
		rows = append(rows, row)
	}
	err := printer.Table(headers, rows)
	if err != nil {
		return err
	}
	if tag := agents.updateTag(hosts); tag != "" {
		_, err = fmt.Fprintf(command.ErrOrStderr(), "\nTo update an agent, run this on its machine:\n%s\n", updateCommand(command.Context(), f, client, tag))
	}

	return err
}

// envGuarded reports whether an env needs its name confirmed: the server holds
// it as protected (enforced for every client) or this computer guards it.
func envGuarded(f *cli.Factory, environment api.Environment) bool {
	return environment.ServerProtected() || f.Config().LocalProtected(environment.Name)
}

// hostEnvName returns the name of the host's env and whether it is guarded.
func hostEnvName(ctx context.Context, f *cli.Factory, client api.Client, host api.Host) (string, bool, error) {
	if host.Metadata.EnvironmentID == 0 {
		return "", false, nil
	}
	environments, err := client.ListEnvironments(ctx)
	if err != nil {
		return "", false, fmt.Errorf("list environments: %w", err)
	}
	for _, environment := range environments {
		if environment.ID == host.Metadata.EnvironmentID {
			return environment.Name, envGuarded(f, environment), nil
		}
	}

	return "", false, nil
}

func validateTags(set map[string]string, remove []string) error {
	for key, value := range set {
		switch {
		case len(key) > maxLabelLength || !shared.LabelKeyPattern.MatchString(key):
			return clierr.Usagef("tag key %q must be 1-%d letters, digits, '.', '_', '-' or '/', starting and ending with a letter or digit", sanitize.Line(key), maxLabelLength)
		case shared.ReservedLabelKeys[strings.ToLower(key)]:
			return clierr.Usagef("tag key %q is reserved; choose another name", key)
		case len(value) > maxLabelLength || !shared.LabelValuePattern.MatchString(value):
			return clierr.Usagef("the value of tag %q must be at most %d letters, digits, '.', '_' or '-', starting and ending with a letter or digit", key, maxLabelLength)
		}
	}
	for _, key := range remove {
		if _, clash := set[key]; clash {
			return clierr.Usagef("tag %q is both set and removed", key)
		}
	}

	return nil
}

func newHostsTagCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "tag NAME KEY=VALUE... KEY-...",
		Short:   "Set tags with KEY=VALUE and remove them with KEY-",
		Example: "  machinarchy hosts tag web-01 tier=web canary-",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			set, remove, err := parseLabels(args[1:])
			if err != nil {
				return err
			}
			if err := validateTags(set, remove); err != nil {
				return err
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			host, err := shared.FindHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			labels, err := setHostTags(command.Context(), f, client, host, set, remove)
			if err != nil {
				return err
			}
			tags := shared.ValueOrDash(sanitize.Line(formatTags(labels)))

			return shared.PrintMessage(command, f, msg.Get("host.tagged").With(msg.Vars{"host": sanitize.Line(host.Metadata.Name), "tags": tags}))
		},
	}
}

// tagAttempts bounds how often a tag change is applied to a newer host.
const tagAttempts = 5

// setHostTags applies the change to the host's tags and returns the result.
// The revision also moves when the server records a check of the host, which a
// new host gets at once, so after a conflict the change is applied again to the
// host as it is now. It touches only the named tags, so it undoes nothing else.
func setHostTags(ctx context.Context, f *cli.Factory, client api.Client, host api.Host,
	set map[string]string, remove []string) (map[string]string, error) {
	confirmed := false
	for attempt := 1; ; attempt++ {
		labels := maps.Clone(host.Metadata.Labels)
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, set)
		for _, key := range remove {
			delete(labels, key)
		}
		if len(labels) > maxLabels {
			return nil, clierr.Usagef("a host may have at most %d tags", maxLabels)
		}
		if !confirmed {
			env, protected, err := hostEnvName(ctx, f, client, host)
			if err != nil {
				return nil, err
			}
			if err := shared.ConfirmProtectedEnv(f, env, protected); err != nil {
				return nil, err
			}
		}
		_, err := client.SetHostLabels(ctx, host.Metadata.ID, host.Metadata.Revision, labels)
		if err == nil {
			return labels, nil
		}
		failed := staleHost(fmt.Errorf("tag host: %w", err))
		var apiErr *api.Error
		if attempt == tagAttempts || !errors.As(err, &apiErr) || apiErr.ExitCode() != clierr.ExitConflict {
			return nil, failed
		}
		current, getErr := client.GetHost(ctx, host.Metadata.ID)
		// An unchanged revision means the conflict is about something else.
		if getErr != nil || current.Metadata.Revision == host.Metadata.Revision {
			return nil, failed
		}
		// A host that moved to another env needs that env confirmed.
		confirmed = current.Metadata.EnvironmentID == host.Metadata.EnvironmentID
		host = *current
	}
}

// staleHost explains a revision conflict, which means somebody changed the host.
func staleHost(err error) error {
	var apiErr *api.Error
	// A missing confirmation is a conflict too, and says so itself: nothing
	// about the host changed.
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitConflict && apiErr.Fields["code"] != "protected_environment_confirmation_required" {
		return clierr.Detailed(clierr.ExitFailure, errors.New("the host changed while you were working on it"),
			"someone or something else changed it first, so nothing was changed", "run the same command again")
	}

	return err
}

//nolint:gocognit // predates the limit; split when next reworked
func newHostsMoveCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "move NAME --env ENV",
		Short: "Move a host to another env",
		Long: "Moves a host to another env. Every host is in exactly one env; the host keeps its name, tags and access.\n" +
			"A locally protected source or target env needs its name typed (or --confirm-env in a script).",
		Example: "  machinarchy hosts move web-01 --env staging",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			target := strings.TrimSpace(f.Config().Environment())
			if target == "" {
				return clierr.Detailed(clierr.ExitUsage, errors.New("say which env to move the host to"), "", "machinarchy hosts move "+args[0]+" --env NAME")
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
			if err != nil {
				return fmt.Errorf("list hosts: %w", err)
			}
			host, err := shared.PickHost(hosts, args[0])
			if err != nil {
				return err
			}
			targetID, err := shared.ResolveEnvironment(command.Context(), client, target)
			if err != nil {
				return err
			}
			name := sanitize.Line(host.Metadata.Name)
			if host.Metadata.EnvironmentID == targetID {
				_, err = fmt.Fprintf(command.OutOrStdout(), "%s is already in %s; nothing was changed.\n", name, sanitize.Line(target))
				return err
			}
			source, sourceProtected, err := hostEnvName(command.Context(), f, client, host)
			if err != nil {
				return err
			}
			if sourceProtected {
				if err = shared.ConfirmProtectedEnv(f, source, true); err != nil {
					return err
				}
			}
			targetName, targetGuarded, err := envIDGuarded(command.Context(), f, client, targetID)
			if err != nil {
				return err
			}
			if targetGuarded {
				if err = shared.ConfirmProtectedEnv(f, targetName, true); err != nil {
					return err
				}
			}
			if err = client.MoveHost(command.Context(), host.Metadata.ID, host.Metadata.Revision, host.Metadata.Generation, host.Spec, targetID); err != nil {
				var apiErr *api.Error
				if errors.As(err, &apiErr) && apiErr.Status == 409 {
					return clierr.Detailed(clierr.ExitConflict, fmt.Errorf("the host %s changed meanwhile", name),
						"nothing was changed", "machinarchy hosts move "+host.Metadata.Name+" --env "+target)
				}
				return fmt.Errorf("move host: %w", err)
			}
			moved, err := client.GetHost(command.Context(), host.Metadata.ID)
			if err != nil {
				return fmt.Errorf("read the host after the move: %w", err)
			}
			if moved.Metadata.EnvironmentID != targetID {
				return clierr.Detailed(clierr.ExitFailure, errors.New("this server cannot move hosts between envs"),
					fmt.Sprintf("host %q is still in its old env; the server ignored the request (it predates envs on hosts)", name),
					"update the server")
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "Moved %s to %s.\n", name, sanitize.Line(target))
			return err
		},
	}
}

func newHostsRemoveCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "remove NAME",
		Short: "Remove a host from the inventory (nothing else)",
		Long: "Removes the host from Machinarchy's inventory and nothing else: an installed agent keeps running and keeps its\n" +
			"identity, the access entry and its credentials stay, and the machine is not touched. You confirm by typing the\n" +
			"host's name (in a script: --confirm NAME); --yes is not enough. A host in a protected env also needs the env's name.\n" +
			"The server refuses while a run targets the host.",
		Example: "  machinarchy hosts remove web-01\n  machinarchy hosts remove web-01 --confirm web-01",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			host, err := shared.FindHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			env, protected, err := hostEnvName(command.Context(), f, client, host)
			if err != nil {
				return err
			}
			// What happens comes before the first question, which is about the env.
			name := sanitize.Line(host.Metadata.Name)
			shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("%s  Remove host %s (%s) from the inventory. The machine itself is not touched.",
				shared.ContextLine(f, env), name, shared.ValueOrDash(sanitize.Line(host.Spec.AccessTarget.Endpoint))))
			if err := shared.ConfirmProtectedEnv(f, env, protected); err != nil {
				return err
			}
			if err := f.ConfirmTyped(fmt.Sprintf("Remove host %q?", name), host.Metadata.Name); err != nil {
				return err
			}
			if err := client.DeleteHost(command.Context(), host.Metadata.ID, host.Metadata.Revision); err != nil {
				return fmt.Errorf("remove host: %w", err)
			}

			return shared.PrintMessage(command, f, msg.Get("host.removed").With(msg.Vars{"host": name}))
		},
	}
}

// envIDGuarded returns the name of the env with this ID and whether it needs
// its name confirmed.
func envIDGuarded(ctx context.Context, f *cli.Factory, client api.Client, id int) (string, bool, error) {
	environments, err := client.ListEnvironments(ctx)
	if err != nil {
		return "", false, fmt.Errorf("list environments: %w", err)
	}
	for _, environment := range environments {
		if environment.ID == id {
			return environment.Name, envGuarded(f, environment), nil
		}
	}

	return "", false, nil
}
