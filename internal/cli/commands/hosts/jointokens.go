package hosts

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	minJoinLifetime = time.Minute
	maxJoinLifetime = 90 * 24 * time.Hour
	maxJoinHosts    = 200
	minForgetAfter  = time.Hour
	maxForgetAfter  = 90 * 24 * time.Hour
)

//go:embed join.sh.tmpl
var joinScriptText string

var joinScript = template.Must(template.New("join.sh").Parse(joinScriptText))

// agentConnector is the connector kind of an access entry for agents.
const agentConnector = "agent"

// joinIssue is what `hosts join-tokens create` prints with -o json|yaml.
type joinIssue struct {
	api.IssuedJoinToken `yaml:",inline"`
	// Script is "" for a token of an agent entry.
	Script string `json:"script,omitempty" yaml:"script,omitempty"`
}

// renderJoinScript is the start script of a server that joins with issued.
func renderJoinScript(serverURL string, issued *api.IssuedJoinToken) (string, error) {
	// Every value is one word of a POSIX shell, whatever it holds: the script
	// runs as root on the new server.
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }
	var b strings.Builder
	err := joinScript.Execute(&b, map[string]string{
		"Name": sanitize.Line(issued.Name), "URL": quote(serverURL), "Token": quote(issued.Token),
		"Login": quote(issued.Username), "PublicKey": quote(strings.TrimSpace(issued.PublicKey)),
	})
	if err != nil {
		return "", fmt.Errorf("write the start script: %w", err)
	}

	return b.String(), nil
}

// parseDays reads "7d" or a duration such as 36h.
func parseDays(value string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 16)

		return time.Duration(n) * 24 * time.Hour, err
	}

	return time.ParseDuration(value)
}

// boundedDays is parseDays for a flag with limits.
func boundedDays(flag, value, limits string, from, to time.Duration) (int64, error) {
	duration, err := parseDays(value)
	if err != nil || duration < from || duration > to {
		return 0, clierr.Usagef("%s must be between %s, such as 12h or 7d", flag, limits)
	}

	return int64(duration.Seconds()), nil
}

// joinServerURL checks the address the new server will call.
func joinServerURL(raw string) (string, *url.URL, error) {
	raw = strings.TrimRight(raw, "/")
	u, err := url.Parse(raw)
	if err != nil || !agentURLShape.MatchString(raw) || u.Host == "" || u.User != nil {
		return "", nil, clierr.Usagef("--url must be https://HOST[:PORT] (http only for development), got %q", sanitize.Line(raw))
	}

	return raw, u, nil
}

// addressNotes warns about an address a new server cannot use, or not safely.
func addressNotes(u *url.URL) []string {
	ip := net.ParseIP(u.Hostname())
	if strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && (ip.IsLoopback() || ip.IsUnspecified())) {
		return []string{fmt.Sprintf("Warning: a new server cannot reach %s; give the address it can reach with --url.", sanitize.Line(u.String()))}
	}
	if u.Scheme == "http" {
		return []string{"Warning: with http the token crosses the network in clear text; use an https address."}
	}

	return nil
}

// reachNotes says what the servers will get and which limits they can go past.
func reachNotes(reaches []api.JoinReach, more int) []string {
	if len(reaches) == 0 {
		return []string{"No assignment or schedule picks these servers by their tags or group."}
	}
	notes := []string{"These servers will get:"}
	var warnings []string
	for _, reach := range reaches {
		name := reach.Kind + " " + sanitize.Line(reach.Name)
		notes = append(notes, fmt.Sprintf("  %s (%d of %d hosts now)", name, reach.Hosts, reach.MaxTargets))
		if reach.Hosts+more > reach.MaxTargets {
			warnings = append(warnings, fmt.Sprintf("Warning: %s allows %d hosts; %d now and %d more go over that. Raise its limit first.",
				name, reach.MaxTargets, reach.Hosts, more))
		}
	}
	notes = append(notes, "Rules that pick by name or facts are not listed.")

	return append(notes, warnings...)
}

func joinTokenClient(command *cobra.Command, f *cli.Factory) (api.Client, api.JoinTokenClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, nil, err
	}
	tokens, ok := client.(api.JoinTokenClient)
	if !ok {
		return nil, nil, errors.New("API client does not support join tokens")
	}

	return client, tokens, nil
}

func newHostsJoinTokensCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:     "join-tokens",
		Short:   "Tokens with which new servers add themselves as hosts (owner)",
		Long:    "Lists the join tokens, never their secrets. A new server that runs the start script of a token adds itself as a host,\nso nobody types its address. HOSTS is how many of the servers that may join are hosts now.",
		Example: "  machinarchy hosts join-tokens\n  machinarchy hosts join-tokens create web --access deploy --max 20 --tag tier=web",
		Args:    cobra.NoArgs,
		RunE:    func(command *cobra.Command, _ []string) error { return listJoinTokens(command, f) },
	}
	command.AddCommand(newJoinTokenCreateCommand(f), newJoinTokenRevokeCommand(f))

	return command
}

func listJoinTokens(command *cobra.Command, f *cli.Factory) error {
	client, tokens, err := joinTokenClient(command, f)
	if err != nil {
		return err
	}
	listed, err := tokens.ListJoinTokens(command.Context())
	if err != nil {
		return fmt.Errorf("list join tokens: %w", err)
	}
	environmentID, err := shared.ScopeEnvironment(command.Context(), client, f.Config().Environment())
	if err != nil {
		return err
	}
	if environmentID != 0 {
		listed = slices.DeleteFunc(listed, func(t api.JoinToken) bool { return t.EnvironmentID != environmentID })
	}
	environments, err := client.ListEnvironments(command.Context())
	if err != nil {
		return fmt.Errorf("list environments: %w", err)
	}
	envNames := map[int]string{}
	for _, environment := range environments {
		envNames[environment.ID] = environment.Name
	}
	profiles, err := shared.Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
		return client.ListAccessProfiles(command.Context(), cursor)
	})
	if err != nil {
		return fmt.Errorf("list access entries: %w", err)
	}
	accessNames := map[string]string{}
	for _, profile := range profiles {
		accessNames[profile.ID] = profile.Name
	}
	rows := make([][]string, 0, len(listed))
	ids := make([]string, 0, len(listed))
	for _, t := range listed {
		ids = append(ids, t.ID)
		access := accessNames[t.AccessProfileID]
		if access == "" {
			access = t.AccessProfileID
		}
		tags := make([]string, 0, len(t.Labels))
		for key, value := range t.Labels {
			tags = append(tags, key+"="+value)
		}
		slices.Sort(tags)
		rows = append(rows, []string{sanitize.Line(t.Name), shared.OrDash(sanitize.Line(envNames[t.EnvironmentID])),
			shared.OrDash(sanitize.Line(strings.Join(tags, ","))), sanitize.Line(access),
			fmt.Sprintf("%d of %d", t.Hosts, t.MaxHosts), shared.LocalTime(t.ExpiresAt), joinTokenState(t, f.Now())})
	}

	return shared.PrintList(command, f, listed, ids, []string{"NAME", "ENV", "TAGS", "ACCESS", "HOSTS", "ENDS", "STATE"}, rows)
}

func joinTokenState(t api.JoinToken, now time.Time) string {
	if t.RevokedAt != nil {
		return "revoked"
	}
	var states []string
	if !now.Before(t.ExpiresAt) {
		states = append(states, "ended")
	}
	for _, warning := range t.Warnings {
		switch warning {
		case "ends-soon":
			states = append(states, "ends soon")
		case "refused":
			states = append(states, fmt.Sprintf("refused %d", t.Refused))
		default:
			states = append(states, sanitize.Line(warning))
		}
	}
	if len(states) == 0 {
		return "active"
	}

	return strings.Join(states, ", ")
}

type joinCreateOptions struct {
	access, expires, url string
	forgetAfter          string
	tags                 []string
	max                  int
}

// input checks the flags and turns them into the request, without sending
// anything.
func (o joinCreateOptions) input(name string) (api.JoinTokenInput, error) {
	input := api.JoinTokenInput{Name: strings.TrimSpace(name), MaxHosts: o.max}
	if strings.TrimSpace(o.access) == "" {
		return input, clierr.Usagef("--access names the access entry of these servers: an SSH key entry, or one for agents")
	}
	if o.max < 1 || o.max > maxJoinHosts {
		return input, clierr.Usagef("--max is how many servers may join, from 1 to %d", maxJoinHosts)
	}
	var err error
	if o.expires != "" {
		if input.TTLSeconds, err = boundedDays("--expires", o.expires, "1m and 90d", minJoinLifetime, maxJoinLifetime); err != nil {
			return input, err
		}
	}
	if o.forgetAfter != "" {
		if input.ForgetAfterSeconds, err = boundedDays("--forget-after", o.forgetAfter, "1h and 90d", minForgetAfter, maxForgetAfter); err != nil {
			return input, err
		}
	}
	labels, removals, err := parseLabels(o.tags)
	if err != nil {
		return input, err
	}
	if len(removals) > 0 {
		return input, clierr.Usagef("--tag takes KEY=VALUE")
	}
	input.Labels = labels

	return input, validateTags(labels, nil)
}

func newJoinTokenCreateCommand(f *cli.Factory) *cobra.Command {
	var o joinCreateOptions
	command := &cobra.Command{
		Use:   "create NAME --access ENTRY --max N",
		Short: "Make a join token and print the start script of the new servers (owner)",
		Long: "Makes a join token and prints a start script on standard output: give it to the new server as its start script\n" +
			"(cloud-init or Terraform user data), or run it there as root. It installs the SSH server if needed, makes the login of\n" +
			"the access entry with its public key, and adds the server to --env with the tags of --tag. The entry signs in with an\n" +
			"SSH key. The script holds the token and is printed only once: keep it with > join.sh. With --forget-after a host that joined and\n" +
			"then stays silent is removed again; without it nothing is removed. What the servers will get is listed on standard error.\n\n" +
			"With an access entry for agents there is no start script yet: only the token is printed, and an agent that gets it in\n" +
			"place of its one-time token adds its server.",
		Example: "  machinarchy hosts join-tokens create web --access deploy --max 20 --tag tier=web\n" +
			"  machinarchy hosts join-tokens create build --access deploy --max 3 --expires 7d --url https://machinarchy.example.com",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error { return createJoinToken(command, f, args[0], o) },
	}
	command.Flags().StringVar(&o.access, "access", "", "Access entry of the servers: an SSH key entry, or one for agents")
	command.Flags().IntVar(&o.max, "max", 0, "How many servers may join (1 to 200)")
	command.Flags().StringArrayVar(&o.tags, "tag", nil, "Tag of every server that joins, KEY=VALUE (repeatable)")
	command.Flags().StringVar(&o.expires, "expires", "", "How long the token lasts, such as 12h or 7d (1m to 90d, default 24h)")
	command.Flags().StringVar(&o.forgetAfter, "forget-after", "", "Remove a host that joined and has not answered for this long, such as 7d (1h to 90d)")
	command.Flags().StringVar(&o.url, "url", "", "Address the start script uses to reach Machinarchy, if it differs from the server URL")
	cli.CompleteFlag(command, "access", shared.CompleteAccessNames(f, false))

	return command
}

func createJoinToken(command *cobra.Command, f *cli.Factory, name string, o joinCreateOptions) error {
	input, err := o.input(name)
	if err != nil {
		return err
	}
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	target, err := f.ResolveTarget()
	if err != nil {
		return err
	}
	address := o.url
	if address == "" {
		address = target.Server
	}
	address, parsed, err := joinServerURL(address)
	if err != nil {
		return err
	}
	client, tokens, err := joinTokenClient(command, f)
	if err != nil {
		return err
	}
	if input.AccessProfileID, err = shared.ResolveProfile(command, client, o.access); err != nil {
		return err
	}
	if input.EnvironmentID, err = shared.ResolveEnvironment(command.Context(), client, f.Config().Environment()); err != nil {
		return err
	}
	if input.EnvironmentID != 0 {
		environments, err := client.ListEnvironments(command.Context())
		if err != nil {
			return fmt.Errorf("list environments: %w", err)
		}
		for _, environment := range environments {
			if environment.ID != input.EnvironmentID {
				continue
			}
			if err := shared.ConfirmProtectedEnv(f, environment.Name, envGuarded(f, environment)); err != nil {
				return err
			}
			if envGuarded(f, environment) {
				input.ConfirmEnvironment = []string{environment.Name}
			}
		}
	} else {
		input.ConfirmEnvironment = f.ConfirmEnvs()
	}
	issued, err := tokens.CreateJoinToken(command.Context(), input)
	if err != nil {
		return fmt.Errorf("make the join token: %w", err)
	}
	// Agents have no start script: what goes to the machine is the token.
	given, script := issued.Token+"\n", ""
	if issued.ConnectorKind != agentConnector {
		if script, err = renderJoinScript(address, issued); err != nil {
			return err
		}
		given = script
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(joinIssue{IssuedJoinToken: *issued, Script: script})
	}
	if err := printJoinNotes(command.ErrOrStderr(), f, issued, parsed); err != nil {
		return err
	}
	_, err = io.WriteString(command.OutOrStdout(), given)

	return err
}

// printJoinNotes says what goes with the script or the token. It never repeats the token.
func printJoinNotes(w io.Writer, f *cli.Factory, issued *api.IssuedJoinToken, address *url.URL) error {
	var notes []string
	holds := "The script below holds it; it is shown only now."
	if issued.ConnectorKind == agentConnector {
		holds = "It is printed below, only now. Give it to an agent in the file that " +
			"MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE names; the installer of the agent does not take join tokens yet."
	} else {
		notes = addressNotes(address)
	}
	reached := reachNotes(issued.Reaches, issued.MaxHosts)
	if f.Config().Quiet() {
		// The warnings are still said.
		reached = slices.DeleteFunc(reached, func(line string) bool { return !strings.HasPrefix(line, "Warning:") })
	} else {
		notes = append(notes, fmt.Sprintf("Join token %s: up to %d servers until %s. %s",
			sanitize.Line(issued.Name), issued.MaxHosts, shared.LocalTime(issued.ExpiresAt), holds))
	}
	for _, line := range append(notes, reached...) {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}

	return nil
}

// completeJoinTokenNames offers the tokens that can still be revoked.
func completeJoinTokenNames(f *cli.Factory) cobra.CompletionFunc {
	return cli.CompleteFirst(func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if tokens, ok := client.(api.JoinTokenClient); ok {
			if listed, err := tokens.ListJoinTokens(ctx); err == nil {
				for _, t := range listed {
					if t.RevokedAt == nil {
						names = append(names, t.Name)
					}
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}

func newJoinTokenRevokeCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "revoke NAME|ID",
		Short: "End a join token so no more servers join with it (owner)",
		Long: "Revokes a join token: no server can join with it any more. The hosts that came in with it stay. You confirm by\n" +
			"typing what you named (in a script: --confirm NAME); --yes is not enough. Of several tokens of one name, the newest is revoked.",
		Example: "  machinarchy hosts join-tokens revoke web --confirm web",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			_, tokens, err := joinTokenClient(command, f)
			if err != nil {
				return err
			}
			listed, err := tokens.ListJoinTokens(command.Context())
			if err != nil {
				return fmt.Errorf("list join tokens: %w", err)
			}
			given := strings.TrimSpace(args[0])
			var found *api.JoinToken
			for i, t := range listed {
				if t.RevokedAt == nil && (t.ID == given || t.Name == given) && (found == nil || t.CreatedAt.After(found.CreatedAt)) {
					found = &listed[i]
				}
			}
			if found == nil {
				return clierr.Newf(clierr.ExitNotFound, "machinarchy hosts join-tokens", "no join token %q that is not revoked", sanitize.Line(given))
			}
			if err := f.ConfirmTyped(fmt.Sprintf("Revoke join token %s? No more servers can join with it.", sanitize.Line(given)), given); err != nil {
				return err
			}
			if err := tokens.RevokeJoinToken(command.Context(), found.ID); err != nil {
				return fmt.Errorf("revoke the join token: %w", err)
			}

			return shared.PrintMessage(command, f, msg.Get("host.join_token_revoked").With(msg.Vars{"name": sanitize.Line(found.Name)}))
		},
	}
	command.ValidArgsFunction = completeJoinTokenNames(f)

	return command
}
