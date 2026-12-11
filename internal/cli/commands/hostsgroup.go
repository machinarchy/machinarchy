package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// The `hosts` command (docs/reference/cli-spec/02-commands.md, section 3.8): list, show,
// tag, move and remove. Adding, trusting and enrolling arrive in later steps.

// Plain readiness values (spec 3.8.1).
const (
	statusReady     = "ready"
	statusKey       = "waiting for key approval"
	statusKeyChange = "key changed"
	statusChecking  = "checking"
	statusNoConnect = "cannot connect"
	statusAttention = "needs attention"
)

// labelLimits mirror the controller's label rules; the CLI may not import the
// controller's packages (ADR-035), so they are copied and checked server-side too.
const (
	maxLabelLength = 63
	maxLabels      = 50
)

var (
	labelKeyPattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._/-]*[A-Za-z0-9])?$`)
	labelValuePattern = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?)?$`)
	reservedLabelKeys = map[string]bool{"id": true, "name": true, "hostname": true, "address": true,
		"status": true, "environment": true, "connection": true}
)

// hostReadiness maps a host's conditions and phase to a plain status and the
// raw reason of its Ready condition.
func hostReadiness(host api.Host) (status, reason string) {
	var ready *api.Condition
	for i := range host.Status.Conditions {
		if host.Status.Conditions[i].Type == "Ready" {
			ready = &host.Status.Conditions[i]
		}
	}
	if ready == nil {
		return statusChecking, ""
	}
	reason = ready.Reason
	switch {
	case ready.Status == "True":
		return statusReady, reason
	case reason == "HostKeyPendingApproval":
		return statusKey, reason
	case reason == "HostKeyChanged":
		return statusKeyChange, reason
	case host.Status.Phase == "Pending" || reason == "NotObserved" || reason == "ProbePending":
		return statusChecking, reason
	case reason == "ConnectionFailed" || reason == "TargetNotAllowed":
		return statusNoConnect, reason
	default:
		return statusAttention, reason
	}
}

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
	registerGroupFlagCompletion(command, f, "group")
	command.AddCommand(newHostsGroupsCommand(f), newHostsRelationshipsCommand(f), newHostsAddCommand(f), newHostsImportCommand(f), newHostsShowCommand(f), newHostsPackagesCommand(f), newHostsDriftCommand(f), newHostsTagCommand(f), newHostsMoveCommand(f), newHostsTrustCommand(f), newHostsCheckCommand(f), newHostsPrepareCommand(f), newHostsEnrollCommand(f), newHostsAgentTokensCommand(f), newHostsRevokeAgentCommand(f), newHostsRemoveCommand(f))
	completeChildren(command, completeHostNames(f), "show", "tag", "move", "trust", "check", "enroll", "revoke-agent", "remove")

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
	if kind := specString(spec, "connectorKind"); kind != "" {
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
	if query.EnvironmentID, err = resolveEnvironment(command.Context(), client, f.Config().Environment()); err != nil {
		return err
	}
	all, err := listAllHosts(command.Context(), client, query)
	if err != nil {
		return fmt.Errorf("list hosts: %w", err)
	}
	hosts := all[:0:0]
	for _, host := range all {
		plain, _ := hostReadiness(host)
		if status == "all" || (status == "ready") == (plain == statusReady) {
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
		return printMessage(command, f, msg.Get("list.no_hosts"))
	}
	facts, err := loadHostFacts(command.Context(), client, hosts)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(hosts))
	for _, host := range hosts {
		plain, _ := hostReadiness(host)
		address := host.Spec.AccessTarget.Endpoint
		if address == "" {
			address = "-"
		}
		rows = append(rows, []string{sanitize.Line(host.Metadata.Name), sanitize.Line(facts.envOf(host)), sanitize.Line(address),
			facts.howOf(host), plain, lastCheck(host), sanitize.Line(formatTags(host.Metadata.Labels))})
	}

	return printer.Table([]string{"NAME", "ENV", "ADDRESS", "HOW", "STATUS", "CHECKED", "TAGS"}, rows)
}

func newHostsShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a host: status, address, access, env, tags, keys, facts and recent runs",
		Example: "  machinarchy hosts show web-01\n  machinarchy hosts show web-01 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			found, err := findHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			host, err := client.GetHost(command.Context(), found.Metadata.ID)
			if err != nil {
				return fmt.Errorf("read host: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(hostDetail{Metadata: host.Metadata, Spec: host.Spec, Status: host.Status, Facts: host.Facts})
			}
			facts, err := loadHostFacts(command.Context(), client, []api.Host{*host})
			if err != nil {
				return err
			}
			runs, runsErr := client.ListOperations(command.Context(), api.OperationQuery{HostID: host.Metadata.ID, Limit: 5})

			_, err = fmt.Fprint(command.OutOrStdout(), renderHost(*host, facts, runs.Items, runsErr))

			return err
		},
	}
}

// hostDetail is the -o document of `hosts show`. Unlike a listed host it
// always has facts, null when none are stored.
type hostDetail struct {
	Metadata api.HostMetadata `json:"metadata" yaml:"metadata"`
	Spec     api.HostSpec     `json:"spec" yaml:"spec"`
	Status   api.HostStatus   `json:"status" yaml:"status"`
	Facts    *api.HostFacts   `json:"facts" yaml:"facts"`
}

// renderFacts writes the facts a host reported, which are untrusted text.
func renderFacts(line func(label, value string), facts *api.HostFacts) {
	if facts == nil {
		line("Facts", "none reported")
		return
	}
	line("Facts", "collected "+facts.CollectedAt.Local().Format("2006-01-02 15:04"))
	system := strings.TrimSpace(facts.OSName + " " + facts.OSVersion)
	if system == "" {
		system = facts.OSPlatform
	} else {
		system += " (" + facts.OSPlatform + ")"
	}
	line("OS", sanitize.Line(system))
	line("Kernel", valueOrDash(sanitize.Line(facts.Kernel)))
	line("Architecture", sanitize.Line(facts.Architecture))
	line("CPUs", fmt.Sprintf("%d", facts.LogicalCPUs))
	line("Memory", formatCapacity(facts.Memory))
	line("Root disk", formatCapacity(facts.RootFS))
	if len(facts.Disks) == 0 {
		line("Disks", "not reported")
	}
	for _, d := range facts.Disks {
		kind := strings.TrimSpace(d.Filesystem + " " + d.Device)
		line("Disk", sanitize.Line(d.Mount)+": "+formatCapacity(&api.HostCapacity{TotalBytes: d.TotalBytes, AvailableBytes: d.AvailableBytes})+
			" ("+valueOrDash(sanitize.Line(kind))+")")
	}
	if len(facts.Interfaces) == 0 {
		line("Interfaces", "not reported")
	}
	for _, i := range facts.Interfaces {
		state := "down"
		if i.Up {
			state = "up"
		}
		text := sanitize.Line(i.Name) + ": " + state
		if i.MAC != "" {
			text += ", " + sanitize.Line(i.MAC)
		}
		if len(i.Addresses) > 0 {
			text += ", " + sanitize.Line(strings.Join(i.Addresses, " "))
		}
		line("Interface", text)
	}
	for _, key := range slices.Sorted(maps.Keys(facts.Custom)) {
		line("Custom fact", sanitize.Line(key)+"="+sanitize.Line(facts.Custom[key]))
	}
	if facts.CustomTruncated {
		line("Custom facts", "incomplete: the host left some input out")
	}
}

func formatCapacity(c *api.HostCapacity) string {
	if c == nil {
		return "not reported"
	}

	return formatBytes(c.AvailableBytes) + " free of " + formatBytes(c.TotalBytes)
}

// formatBytes writes a size with a binary unit, one decimal above 1 KiB.
func formatBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	value, unit := float64(n)/1024, 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}

	return fmt.Sprintf("%.1f %s", value, units[unit])
}

// renderHost shows the separate things a person needs to tell apart.
func renderHost(host api.Host, facts *hostFacts, runs []api.OperationSummary, runsErr error) string {
	var b strings.Builder
	plain, reason := hostReadiness(host)
	line := func(label, value string) { fmt.Fprintf(&b, "%-14s %s\n", label+":", value) }

	line("Name", sanitize.Line(host.Metadata.Name))
	statusText := plain
	if reason != "" && plain != statusReady {
		statusText += " (" + sanitize.Line(reason) + ")"
	}
	line("Status", statusText)
	line("Last check", lastCheck(host))
	line("Env", sanitize.Line(facts.envOf(host)))
	address := host.Spec.AccessTarget.Endpoint
	if address == "" {
		address = "-"
	}
	line("Address", sanitize.Line(address))
	line("How", facts.howOf(host))
	line("Tags", valueOrDash(sanitize.Line(formatTags(host.Metadata.Labels))))
	for _, condition := range host.Status.Conditions {
		text := condition.Status
		if condition.Reason != "" {
			text += " (" + sanitize.Line(condition.Reason) + ")"
		}
		if condition.Message != "" {
			text += ": " + sanitize.Line(condition.Message)
		}
		line(sanitize.Line(condition.Type), text)
	}
	trusted := make(map[string]bool, len(host.Spec.AccessTarget.Trust))
	for _, fingerprint := range host.Spec.AccessTarget.Trust {
		trusted[fingerprint] = true
	}
	if len(host.Status.ObservedHostKeys) == 0 {
		line("Host keys", "none observed yet")
	}
	for _, key := range host.Status.ObservedHostKeys {
		mark := "not trusted"
		if trusted[key.Fingerprint] {
			mark = "trusted"
		}
		line("Host key", fmt.Sprintf("%s %s (%s)", sanitize.Line(key.Algorithm), sanitize.Line(key.Fingerprint), mark))
	}
	renderFacts(line, host.Facts)
	switch {
	case runsErr != nil:
		line("Recent runs", "could not be read")
	case len(runs) == 0:
		line("Recent runs", "none")
	default:
		for _, run := range runs {
			line("Run", fmt.Sprintf("%s %s", sanitize.Line(run.ID), sanitize.Line(run.State)))
		}
	}

	return b.String()
}

// lastCheck is when the Host was last checked, in local time, or "-".
func lastCheck(host api.Host) string {
	at := host.Status.LastObservedAt
	if at == nil || at.IsZero() {
		return "-"
	}

	return at.Local().Format("2006-01-02 15:04")
}

func valueOrDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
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

// confirmProtectedEnv applies the guard: the env's name is typed on a
// terminal or given with --confirm-env. Nothing is asked for an unprotected
// env. A confirmed env is remembered, so the API client sends it for the
// server to check (a server-held env is refused without it).
func confirmProtectedEnv(f *cli.Factory, env string, protected bool) error {
	if err := checkProtectedConfirmation(f, env, protected); err != nil {
		return err
	}
	if !protected {
		return nil
	}
	if slices.Contains(f.ConfirmEnvs(), env) {
		f.NoteConfirmedEnv(env)
		return nil
	}
	answer, err := f.Prompter().Line(fmt.Sprintf("%q is a protected env. Type its name to continue", sanitize.Line(env)), "")
	if err != nil || strings.TrimSpace(answer) != env {
		return clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
	}
	f.NoteConfirmedEnv(env)

	return nil
}

func validateTags(set map[string]string, remove []string) error {
	for key, value := range set {
		switch {
		case len(key) > maxLabelLength || !labelKeyPattern.MatchString(key):
			return clierr.Usagef("tag key %q must be 1-%d letters, digits, '.', '_', '-' or '/', starting and ending with a letter or digit", sanitize.Line(key), maxLabelLength)
		case reservedLabelKeys[strings.ToLower(key)]:
			return clierr.Usagef("tag key %q is reserved; choose another name", key)
		case len(value) > maxLabelLength || !labelValuePattern.MatchString(value):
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
			host, err := findHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			labels, err := setHostTags(command.Context(), f, client, host, set, remove)
			if err != nil {
				return err
			}
			tags := valueOrDash(sanitize.Line(formatTags(labels)))

			return printMessage(command, f, msg.Get("host.tagged").With(msg.Vars{"host": sanitize.Line(host.Metadata.Name), "tags": tags}))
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
			if err := confirmProtectedEnv(f, env, protected); err != nil {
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
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitConflict {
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
			hosts, err := listAllHosts(command.Context(), client, api.HostQuery{})
			if err != nil {
				return fmt.Errorf("list hosts: %w", err)
			}
			host, err := pickHost(hosts, args[0])
			if err != nil {
				return err
			}
			targetID, err := resolveEnvironment(command.Context(), client, target)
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
				if err = confirmProtectedEnv(f, source, true); err != nil {
					return err
				}
			}
			targetName, targetGuarded, err := envIDGuarded(command.Context(), f, client, targetID)
			if err != nil {
				return err
			}
			if targetGuarded {
				if err = confirmProtectedEnv(f, targetName, true); err != nil {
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
			host, err := findHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			env, protected, err := hostEnvName(command.Context(), f, client, host)
			if err != nil {
				return err
			}
			if err := confirmProtectedEnv(f, env, protected); err != nil {
				return err
			}
			name := sanitize.Line(host.Metadata.Name)
			if err := f.ConfirmTyped(fmt.Sprintf("Remove host %q from the inventory? The machine itself is not touched.", name), host.Metadata.Name); err != nil {
				return err
			}
			if err := client.DeleteHost(command.Context(), host.Metadata.ID, host.Metadata.Revision); err != nil {
				return fmt.Errorf("remove host: %w", err)
			}

			return printMessage(command, f, msg.Get("host.removed").With(msg.Vars{"host": name}))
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
