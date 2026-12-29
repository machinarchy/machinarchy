package hosts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	minEnrollTTL = time.Minute
	maxEnrollTTL = 24 * time.Hour
	// sharedAgentEntry is the access entry `hosts add --agent` reuses or creates.
	sharedAgentEntry = "agents"
)

// agentIssue is what `hosts enroll` and `hosts add --agent` print with -o json|yaml.
// The token is shown once and is left out when it went to a file.
type agentIssue struct {
	Host                 string    `json:"host" yaml:"host"`
	ServerURL            string    `json:"serverUrl" yaml:"serverUrl"`
	HostID               string    `json:"hostId" yaml:"hostId"`
	TokenID              string    `json:"tokenId" yaml:"tokenId"`
	ExpiresAt            time.Time `json:"expiresAt" yaml:"expiresAt"`
	ControllerPublicKeys []string  `json:"controllerPublicKeys" yaml:"controllerPublicKeys"`
	InstallBlob          string    `json:"installBlob,omitempty" yaml:"installBlob,omitempty"`
	InstallBlobFile      string    `json:"installBlobFile,omitempty" yaml:"installBlobFile,omitempty"`
}

func validateEnrollTTL(ttl time.Duration) error {
	if ttl < minEnrollTTL || ttl > maxEnrollTTL {
		return clierr.Usagef("--ttl must be between 1m and 24h")
	}

	return nil
}

const agentURLUsage = "Address agents use to reach the gateway, if it differs from the server URL (https://HOST[:PORT])"

// validateAgentURL refuses what the agent or its installer would refuse, before
// a token is issued. Empty means the server URL.
func validateAgentURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || !agentURLShape.MatchString(raw) || u.Host == "" || u.User != nil {
		return clierr.Usagef("--agent-url must be https://HOST[:PORT] (http only for development), got %q", sanitize.Line(raw))
	}

	return nil
}

var agentURLShape = regexp.MustCompile(`^https?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(:[0-9]{1,5})?$`)

// agentGatewayKeys reads the controller's public keys; a server without an agent gateway says so.
func agentGatewayKeys(command *cobra.Command, inventory api.InventoryClient) ([]string, error) {
	key, err := inventory.ControllerKey(command.Context())
	if err != nil {
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Status == 503 {
			return nil, clierr.Detailed(clierr.ExitFailure, errors.New("this server has no agent gateway"),
				"it cannot enrol agents, so nothing was changed", "machinarchy hosts add NAME ADDRESS")
		}

		return nil, fmt.Errorf("read the controller key: %w", err)
	}
	keys := key.PublicKeys
	if len(keys) == 0 && key.PublicKey != "" {
		keys = []string{key.PublicKey}
	}
	if len(keys) == 0 {
		return nil, clierr.Detailed(clierr.ExitFailure, errors.New("the server reported no controller key"), "an agent cannot be installed without it", "")
	}

	return keys, nil
}

// installCommand fetches the agent release's installer and runs it as root. The
// script is saved first, so a partial download never runs, and the blob comes
// from a file or standard input, never from the command line.
const installCommand = "curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 " +
	"--remote-name https://github.com/machinarchy/machinarchy-agent/releases/latest/download/install.sh && sudo bash install.sh "

// installBlob is the agent's environment settings, base64 so it stays one short line.
// It holds the one-time token: it is shown once, never put in a command line.
// It must hold only settings the agent accepts: the agent refuses to start on a
// removed one, such as the old agent name.
func installBlob(serverURL, token string, keys []string) string {
	var b strings.Builder
	b.WriteString("# Machinarchy agent settings; the token is single use.\n")
	fmt.Fprintf(&b, "MACHINARCHY_AGENT_SERVER_URL=%s\n", serverURL)
	fmt.Fprintf(&b, "MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=%s\n", strings.Join(keys, ","))
	fmt.Fprintf(&b, "MACHINARCHY_AGENT_ENROLLMENT_TOKEN=%s\n", token)

	return base64.StdEncoding.EncodeToString([]byte(b.String()))
}

// enrollOptions are the flags `hosts enroll` and `hosts add --agent` share.
type enrollOptions struct {
	ttl       time.Duration
	tokenOut  string
	agentURL  string
	revokeOld bool
	// retired holds the removed broker flags; any of them being set is refused.
	retired retiredBrokerFlags
}

// retiredBrokerFlags are the broker flags of the old agent path. They stay
// defined (hidden) only so that using one is refused with the replacement
// named instead of a bare "unknown flag".
type retiredBrokerFlags struct {
	natsURL, credsFile string
	remember           bool
}

const brokerFlagsRetired = "agents no longer connect to a broker: the install blob holds the server URL, the controller key and the one-time token, nothing else"

func addRetiredBrokerFlags(command *cobra.Command, r *retiredBrokerFlags) {
	flags := command.Flags()
	flags.StringVar(&r.natsURL, "nats-url", "", "Removed")
	flags.StringVar(&r.credsFile, "nats-creds-file", "", "Removed")
	flags.BoolVar(&r.remember, "remember", false, "Removed")
	for _, name := range []string{"nats-url", "nats-creds-file", "remember"} {
		if err := flags.MarkHidden(name); err != nil {
			panic(err.Error()) // the flag was defined just above
		}
	}
}

// refuseRetiredBrokerFlags stops before anything is sent when a removed flag was given.
func refuseRetiredBrokerFlags(command *cobra.Command) error {
	for _, name := range []string{"nats-url", "nats-creds-file", "remember"} {
		if command.Flags().Changed(name) {
			return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("--%s was removed", name), brokerFlagsRetired,
				"machinarchy hosts enroll NAME")
		}
	}

	return nil
}

// issueAgentEnrolment issues a one-time token for host and prints the install blob.
func issueAgentEnrolment(command *cobra.Command, f *cli.Factory, access api.AccessClient, host api.Host, keys []string, o enrollOptions) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if o.tokenOut != "" {
		if _, err := os.Lstat(o.tokenOut); err == nil {
			return clierr.Usagef("%s already exists; --token-out never overwrites a file", sanitize.Line(o.tokenOut))
		}
	}
	target, err := f.ResolveTarget()
	if err != nil {
		return err
	}
	name := host.Metadata.Name
	issued, err := access.CreateEnrollmentToken(command.Context(), api.EnrollmentTokenInput{
		HostID: host.Metadata.ID, TTLSeconds: int(o.ttl.Seconds())})
	if err != nil {
		return fmt.Errorf("issue the enrolment token: %w", err)
	}
	agentURL := o.agentURL
	if agentURL == "" {
		agentURL = target.Server
	}
	blob := installBlob(agentURL, issued.Token, keys)
	document := agentIssue{Host: name, ServerURL: agentURL, HostID: host.Metadata.ID, TokenID: issued.ID, ExpiresAt: issued.ExpiresAt, ControllerPublicKeys: keys}
	if o.tokenOut != "" {
		if err := writeNewPrivateFile(o.tokenOut, blob+"\n"); err != nil {
			revokeErr := access.RevokeEnrollmentToken(command.Context(), issued.ID)
			if revokeErr != nil {
				err = errors.Join(err, fmt.Errorf("the issued token %s could not be revoked either: %w", issued.ID, revokeErr))
			}

			return fmt.Errorf("save the install blob: %w", err)
		}
		document.InstallBlobFile = o.tokenOut
	} else {
		document.InstallBlob = blob
	}
	if o.revokeOld {
		if err := revokeOldTokens(command, access, host.Metadata.ID, issued.ID); err != nil {
			return err
		}
	}

	if printer.Format() != output.FormatTable {
		return printer.Document(document)
	}
	if err := printInstallSteps(command, f, name, issued.ExpiresAt, o.tokenOut); err != nil {
		return err
	}
	if o.tokenOut != "" {
		return nil
	}
	_, err = fmt.Fprintln(command.OutOrStdout(), blob)

	return err
}

// writeNewPrivateFile creates path with mode 0600 and fails if it exists.
func writeNewPrivateFile(path, content string) (err error) {
	file, err := fsutil.CreatePrivate(path)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	_, err = file.WriteString(content)

	return err
}

// revokeOldTokens revokes this host's earlier tokens that are still unused.
func revokeOldTokens(command *cobra.Command, access api.AccessClient, hostID, keep string) error {
	tokens, err := access.ListEnrollmentTokens(command.Context())
	if err != nil {
		return fmt.Errorf("list enrolment tokens: %w", err)
	}
	for _, token := range tokens {
		if token.ID == keep || token.HostID != hostID || token.UsedAt != nil || token.RevokedAt != nil || time.Now().After(token.ExpiresAt) {
			continue
		}
		if err := access.RevokeEnrollmentToken(command.Context(), token.ID); err != nil {
			return fmt.Errorf("revoke the earlier token %s (the new one was issued): %w", token.ID, err)
		}
	}

	return nil
}

// printInstallSteps tells what to do on the machine. It never repeats the token.
func printInstallSteps(command *cobra.Command, f *cli.Factory, rawName string, expires time.Time, tokenFile string) error {
	if f.Config().Quiet() {
		return nil
	}
	where := "The install blob is printed below. It holds a one-time token that is shown only now."
	blobSource, paste := "--blob-stdin", "paste the blob, press Enter, then Ctrl-D"
	if tokenFile != "" {
		where = fmt.Sprintf("The install blob was saved to %s (mode 0600). It holds a one-time token.", sanitize.Line(tokenFile))
		blobSource, paste = "--blob-file agent.blob", "after copying the blob file there as agent.blob"
	}
	cleanup := ""
	if tokenFile != "" {
		cleanup = " and agent.blob"
	}
	_, err := fmt.Fprintf(command.ErrOrStderr(), "Agent enrolment for %s (token valid until %s).\n%s\n\n"+
		"On the machine (systemd Linux, amd64 or arm64), run this one command; %s:\n\n"+
		"  %s%s --start\n\n"+
		"Then delete /etc/machinarchy-agent/enrollment.token%s once the agent has registered.\n"+
		"An agent release without install.sh is installed as its docs/deployment/systemd.md describes.\n"+
		"Then: machinarchy hosts show %s\n\n",
		sanitize.Line(rawName), shared.LocalTime(expires), where, paste, installCommand, blobSource, cleanup, shellWord(rawName))

	return err
}

func newHostsEnrollCommand(f *cli.Factory) *cobra.Command {
	var o enrollOptions
	var showKey bool
	command := &cobra.Command{
		Use:   "enroll NAME",
		Short: "Issue a one-time install blob for an agent host (owner)",
		Long: "Issues a new one-time enrolment token for an existing host and prints the install blob: the controller's\n" +
			"public key, the server URL and the token, as base64 settings. The token is shown once. One command on the machine installs and enrols it.",
		Example: "  machinarchy hosts enroll web-01\n  machinarchy hosts enroll web-01 --ttl 30m --token-out web-01.blob\n  machinarchy hosts enroll web-01 --revoke-old",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := refuseRetiredBrokerFlags(command); err != nil {
				return err
			}
			if err := validateEnrollTTL(o.ttl); err != nil {
				return err
			}
			if err := validateAgentURL(o.agentURL); err != nil {
				return err
			}
			client, access, inventory, err := shared.AccessClients(command.Context(), f)
			if err != nil {
				return err
			}
			host, err := shared.FindHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			keys, err := agentGatewayKeys(command, inventory)
			if err != nil {
				return err
			}
			if showKey {
				if _, err := fmt.Fprintf(command.ErrOrStderr(), "Controller public key: %s\n", sanitize.Line(strings.Join(keys, ","))); err != nil {
					return err
				}
			}

			return issueAgentEnrolment(command, f, access, host, keys, o)
		},
	}
	command.Flags().DurationVar(&o.ttl, "ttl", time.Hour, "How long the token stays valid (1m to 24h)")
	command.Flags().StringVar(&o.tokenOut, "token-out", "", "Write the install blob to this new file (mode 0600, never overwrites)")
	command.Flags().StringVar(&o.agentURL, "agent-url", "", agentURLUsage)
	command.Flags().BoolVar(&o.revokeOld, "revoke-old", false, "Also revoke this host's earlier unused tokens")
	addRetiredBrokerFlags(command, &o.retired)
	command.Flags().BoolVar(&showKey, "show-controller-key", false, "Also print the controller public key")

	return command
}

// agentOfHost finds the agent enrolled for a host: the one the server says is
// bound to it. An older server does not say; there it is the agent that used one
// of the host's enrolment tokens. Agents that are already revoked are ignored.
// It refuses rather than guesses when there is none or more than one.
func agentOfHost(ctx context.Context, access api.AccessClient, inventory api.InventoryClient, host api.Host) (string, error) {
	revoked := map[string]bool{}
	if raw, err := inventory.ListAgents(ctx); err == nil {
		var listed struct {
			Items []struct {
				ID        string     `json:"id"`
				HostID    string     `json:"hostId"`
				RevokedAt *time.Time `json:"revokedAt"`
			} `json:"items"`
		}
		if json.Unmarshal(raw, &listed) == nil {
			for _, agent := range listed.Items {
				revoked[agent.ID] = agent.RevokedAt != nil
				if agent.HostID != "" && agent.HostID == host.Metadata.ID && agent.RevokedAt == nil {
					return agent.ID, nil
				}
			}
		}
	}
	tokens, err := access.ListEnrollmentTokens(ctx)
	if err != nil {
		return "", fmt.Errorf("list agent tokens: %w", err)
	}
	var candidates []string
	seen := map[string]bool{}
	for _, token := range tokens {
		if id := token.UsedByAgent; token.HostID == host.Metadata.ID && id != "" && !seen[id] && !revoked[id] {
			seen[id] = true
			candidates = append(candidates, id)
		}
	}
	name := sanitize.Line(host.Metadata.Name)
	switch len(candidates) {
	case 1:
		return candidates[0], nil
	case 0:
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("no active agent found for host %q", name),
			"the server did not report an enrolled agent for this host; 'hosts agent-tokens' shows the ID as 'used by ID'",
			"machinarchy hosts revoke-agent "+name+" --agent-id ID")
	default:
		quoted := make([]string, len(candidates))
		for i, id := range candidates {
			quoted[i] = sanitize.Line(id)
		}

		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("host %q has %d active agents: %s", name, len(candidates), strings.Join(quoted, ", ")),
			"choose the one to revoke", "machinarchy hosts revoke-agent "+name+" --agent-id ID")
	}
}

func newHostsRevokeAgentCommand(f *cli.Factory) *cobra.Command {
	var agentID string
	var unused bool
	command := &cobra.Command{
		Use:   "revoke-agent [NAME] [--agent-id ID | --unused]",
		Short: "Revoke an agent's identity so it can no longer serve commands (owner)",
		Long: "Revokes the agent identity, so the agent can no longer serve commands. The host stays in the inventory and the machine is\n" +
			"not touched. You confirm by typing the host's name (in a script: --confirm NAME); --yes is not enough. A host in a protected\n" +
			"env also needs the env's name. The server says which agent serves the host; if the host has none, or an older server names\n" +
			"several or none, give --agent-id ID (the ID that 'machinarchy hosts agent-tokens' shows as 'used by ID').\n\n" +
			"An identity whose host is gone is revoked by --agent-id ID alone, confirmed by typing the ID. --unused shows every identity\n" +
			"that has no host and revokes them all after asking (in a script: --yes).",
		Example: "  machinarchy hosts revoke-agent web-01\n  machinarchy hosts revoke-agent --agent-id agent-3f9 --confirm agent-3f9\n  machinarchy hosts revoke-agent --unused",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			agentID = strings.TrimSpace(agentID)
			switch {
			case unused && (len(args) > 0 || agentID != ""):
				return clierr.Usagef("--unused takes no NAME and no --agent-id")
			case !unused && len(args) == 0 && agentID == "":
				return clierr.Usagef("name the host, or give --agent-id ID or --unused")
			}
			client, access, inventory, err := shared.AccessClients(command.Context(), f)
			if err != nil {
				return err
			}
			switch {
			case unused:
				return revokeUnusedAgents(command, f, inventory)
			case len(args) == 0:
				return revokeAgentByID(command, f, inventory, agentID)
			}

			return revokeAgentOfHost(command, f, client, access, inventory, args[0], agentID)
		},
	}
	command.Flags().StringVar(&agentID, "agent-id", "", "ID of the agent to revoke")
	command.Flags().BoolVar(&unused, "unused", false, "Revoke every identity that has no host")

	return command
}

func revokeAgentOfHost(command *cobra.Command, f *cli.Factory, client api.Client, access api.AccessClient, inventory api.InventoryClient, given, agentID string) error {
	host, err := shared.FindHost(command.Context(), f, client, given)
	if err != nil {
		return err
	}
	if agentID == "" {
		if agentID, err = agentOfHost(command.Context(), access, inventory, host); err != nil {
			return err
		}
	}
	env, protected, err := hostEnvName(command.Context(), f, client, host)
	if err != nil {
		return err
	}
	if err := shared.ConfirmProtectedEnv(f, env, protected); err != nil {
		return err
	}
	name := sanitize.Line(host.Metadata.Name)
	if err := f.ConfirmTyped(fmt.Sprintf("Revoke agent %s of host %q? It can no longer serve commands.", sanitize.Line(agentID), name), host.Metadata.Name); err != nil {
		return err
	}
	if err := inventory.RevokeAgent(command.Context(), agentID); err != nil {
		return fmt.Errorf("revoke agent: %w", err)
	}

	return shared.PrintMessage(command, f, msg.Get("host.agent_revoked").With(msg.Vars{"host": name, "agent": sanitize.Line(agentID)}))
}

// listedAgent is what the CLI reads of an enrolled agent.
type listedAgent struct {
	ID         string    `json:"id"`
	Hostname   string    `json:"hostname"`
	HostID     string    `json:"hostId"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	Connected  bool      `json:"connected"`
	// Unused: the server says it has no host and is not a development agent of
	// the shared token. An older server never says so.
	Unused bool `json:"unused"`
}

func listAgents(ctx context.Context, inventory api.InventoryClient) ([]listedAgent, error) {
	raw, err := inventory.ListAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	var listed struct {
		Items []listedAgent `json:"items"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return nil, fmt.Errorf("read the list of agents: %w", err)
	}

	return listed.Items, nil
}

// revokeAgentByID revokes an identity that has no host to name. One that has a
// host is revoked by that name, which also guards a protected env.
func revokeAgentByID(command *cobra.Command, f *cli.Factory, inventory api.InventoryClient, agentID string) error {
	agents, err := listAgents(command.Context(), inventory)
	if err != nil {
		return err
	}
	clean := sanitize.Line(agentID)
	for _, agent := range agents {
		if agent.ID == agentID && agent.HostID != "" {
			return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("agent %s serves a host", clean), "name the host too",
				"machinarchy hosts revoke-agent NAME --agent-id "+clean)
		}
	}
	if err := f.ConfirmTyped(fmt.Sprintf("Revoke agent %s? It can no longer serve commands.", clean), agentID); err != nil {
		return err
	}
	if err := inventory.RevokeAgent(command.Context(), agentID); err != nil {
		return fmt.Errorf("revoke agent: %w", err)
	}

	return shared.PrintMessage(command, f, msg.Get("host.identity_revoked").With(msg.Vars{"agent": clean}))
}

// revokeUnusedAgents shows the identities that have no host, asks, and revokes
// them.
func revokeUnusedAgents(command *cobra.Command, f *cli.Factory, inventory api.InventoryClient) error {
	agents, err := listAgents(command.Context(), inventory)
	if err != nil {
		return err
	}
	unused := slices.DeleteFunc(agents, func(agent listedAgent) bool { return !agent.Unused || agent.HostID != "" })
	if len(unused) == 0 {
		return shared.PrintMessage(command, f, msg.Get("host.no_unused_agents"))
	}
	for _, agent := range unused {
		seen := "last seen " + shared.LocalTime(agent.LastSeenAt)
		if agent.Connected {
			seen = "connected now"
		}
		if _, err := fmt.Fprintf(command.OutOrStdout(), "%s  %s  %s\n", sanitize.Line(agent.ID), sanitize.Line(agent.Hostname), seen); err != nil {
			return err
		}
	}
	confirmed, err := f.Confirm(fmt.Sprintf("Revoke these %d agent identities? Each can then no longer serve commands.", len(unused)))
	if err != nil {
		return err
	}
	if !confirmed {
		return clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
	}
	for i, agent := range unused {
		if err := inventory.RevokeAgent(command.Context(), agent.ID); err != nil {
			return fmt.Errorf("revoke agent %s (%d of %d were revoked before it): %w", sanitize.Line(agent.ID), i, len(unused), err)
		}
		if err := shared.PrintMessage(command, f, msg.Get("host.identity_revoked").With(msg.Vars{"agent": sanitize.Line(agent.ID)})); err != nil {
			return err
		}
	}

	return nil
}

// runHostsAddAgent registers a host reached through an agent and issues its install blob.
func runHostsAddAgent(command *cobra.Command, f *cli.Factory, args []string, o hostsAddOptions) error {
	if err := refuseRetiredBrokerFlags(command); err != nil {
		return err
	}
	if len(args) > 1 {
		return clierr.Usagef("an agent host takes only a NAME, no address")
	}
	if o.user != "" || o.keyFile != "" || o.passwordStdin || o.hostKeyPolicy != "" || o.accessName != "" || o.trustFingerprint != "" {
		return clierr.Usagef("--agent takes no --user, --key-file, --password-stdin, --host-key-policy, --access-name or --trust-fingerprint")
	}
	if err := validateEnrollTTL(o.ttl); err != nil {
		return err
	}
	if err := validateAgentURL(o.agentURL); err != nil {
		return err
	}
	labels, removals, err := parseLabels(o.tags)
	if err != nil {
		return err
	}
	if len(removals) > 0 {
		return clierr.Usagef("--tag takes KEY=VALUE; removing tags is done with 'hosts tag'")
	}
	if err := validateTags(labels, nil); err != nil {
		return err
	}
	name := ""
	if len(args) == 1 {
		name = strings.TrimSpace(args[0])
	} else {
		var err error
		if name, err = askLine(f.Prompter(), "Name for this machine", "", "NAME", "machinarchy hosts add NAME --agent"); err != nil {
			return err
		}
	}
	if err := validateHostName(name); err != nil {
		return err
	}

	client, access, inventory, err := shared.AccessClients(command.Context(), f)
	if err != nil {
		return err
	}
	keys, err := agentGatewayKeys(command, inventory)
	if err != nil {
		return err
	}
	entryID, err := agentEntry(command, f, client, inventory, o.access)
	if err != nil {
		return err
	}
	environmentID, err := shared.ResolveEnvironment(command.Context(), client, f.Config().Environment())
	if err != nil {
		return err
	}
	host, err := client.CreateHost(command.Context(), api.HostInput{EnvironmentID: environmentID, Name: name, Labels: labels, Spec: api.HostSpec{
		Presence: "Managed", AccessProfileID: entryID}})
	if err != nil {
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Status == 409 {
			return clierr.Detailed(clierr.ExitConflict, fmt.Errorf("a host named %s already exists", sanitize.Line(name)),
				"nothing was changed about that host", "machinarchy hosts show "+name)
		}

		return fmt.Errorf("add host: %w", err)
	}
	if err := checkHostEnvironment(host, environmentID); err != nil {
		return err
	}
	if err := shared.PrintMessageTo(command.ErrOrStderr(), f, msg.Get("host.registered").With(msg.Vars{"host": sanitize.Line(name)})); err != nil {
		return err
	}

	return issueAgentEnrolment(command, f, access, *host, keys, enrollOptions{ttl: o.ttl, tokenOut: o.tokenOut, agentURL: o.agentURL})
}

// agentEntry returns the id of the agent access entry: the one named, else the shared entry "agents" (created if missing).
func agentEntry(command *cobra.Command, f *cli.Factory, client api.Client, inventory api.InventoryClient, given string) (string, error) {
	if given != "" {
		id, err := shared.ResolveProfile(command, client, given)
		if err != nil {
			return "", err
		}
		detail, err := inventory.GetAccessProfile(command.Context(), id)
		if err != nil {
			return "", fmt.Errorf("read access entry: %w", err)
		}
		if shared.DescribeHow(detail.Spec) != shared.HowAgent {
			return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("access entry %q reaches machines over SSH", sanitize.Line(detail.Name)),
				"an agent host needs an agent entry", "machinarchy access")
		}

		return id, nil
	}
	profiles, err := shared.Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
		return client.ListAccessProfiles(command.Context(), cursor)
	})
	if err != nil {
		return "", fmt.Errorf("list access entries: %w", err)
	}
	for _, profile := range profiles {
		if !strings.EqualFold(profile.Name, sharedAgentEntry) {
			continue
		}
		detail, err := inventory.GetAccessProfile(command.Context(), profile.ID)
		if err != nil {
			return "", fmt.Errorf("read access entry: %w", err)
		}
		if shared.DescribeHow(detail.Spec) != shared.HowAgent {
			return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("the access entry %q is not an agent entry", sharedAgentEntry),
				"name an agent entry with --access", "machinarchy access")
		}

		return profile.ID, nil
	}
	created, err := shared.MakeAccess(command, f, sharedAgentEntry, "Agent-reached hosts", map[string]any{"connectorKind": "agent", "enabled": true})
	if err != nil {
		return "", err
	}

	return created.ID, nil
}
