package hosts

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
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
	// InstallCommand holds the token too. Empty when the server hands out no
	// installer, and with --token-out or --agent-url.
	InstallCommand string `json:"installCommand,omitempty" yaml:"installCommand,omitempty"`
	// Allow are the lines for the root service in it (--for).
	Allow []api.AllowLine `json:"allow,omitempty" yaml:"allow,omitempty"`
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

// chooseAgentURL is --agent-url, else the address the server names, else the
// one the CLI itself uses (ADR-135 §2). The server's goes into a settings file
// on the machine, so it must have the shape the agent accepts.
func chooseAgentURL(flag, server, own string) (string, error) {
	switch {
	case flag != "":
		return flag, nil
	case server == "":
		return own, nil
	case validateAgentURL(server) != nil:
		return "", clierr.Detailed(clierr.ExitFailure, fmt.Errorf("the server named an address for agents that they would refuse: %q", sanitize.Line(server)),
			"no install blob was made", "machinarchy hosts enroll NAME --agent-url https://HOST:PORT")
	}
	return server, nil
}

// sameMachineOnly says that no other machine reaches raw: localhost, a
// loopback address or the unspecified one.
func sameMachineOnly(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && (address.Unmap().IsLoopback() || address.Unmap().IsUnspecified())
}

// gatewayOffer is what the server says about joining before a token is issued.
type gatewayOffer struct {
	keys []string
	// installer is nil when the server hands out none.
	installer *agentInstaller
}

// agentGateway reads the controller's public keys and where its installer is; a
// server without an agent gateway says so.
func agentGateway(command *cobra.Command, inventory api.InventoryClient) (*gatewayOffer, error) {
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
	installer, err := installerOf(key)
	if err != nil {
		return nil, err
	}

	return &gatewayOffer{keys: keys, installer: installer}, nil
}

// installCommand fetches the agent release's installer and runs it as root. The
// script is saved first, so a partial download never runs, and the blob comes
// from a file or standard input, never from the command line. The parenthesis of
// privateFolder stays open for the arguments.
const installCommand = privateFolder + " curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 " +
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
	// lines go into the command as --allow; nil without --for.
	lines *api.HostPermissions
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

// issueAgentEnrolment issues a one-time token for host and prints the command
// that installs the agent, or the install blob for the installer from GitHub.
func issueAgentEnrolment(command *cobra.Command, f *cli.Factory, access api.AccessClient, host api.Host, offer *gatewayOffer, o enrollOptions) error {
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
	agentURL, err := chooseAgentURL(o.agentURL, issued.AgentURL, target.Server)
	if err != nil {
		if revokeErr := access.RevokeEnrollmentToken(command.Context(), issued.ID); revokeErr != nil {
			err = errors.Join(err, fmt.Errorf("the issued token %s could not be revoked either: %w", issued.ID, revokeErr))
		}
		return err
	}
	blob := installBlob(agentURL, issued.Token, offer.keys)
	document := agentIssue{Host: name, ServerURL: agentURL, HostID: host.Metadata.ID, TokenID: issued.ID, ExpiresAt: issued.ExpiresAt, ControllerPublicKeys: offer.keys}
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

	if sameMachineOnly(agentURL) {
		if _, err := fmt.Fprintf(command.ErrOrStderr(), "Warning: agents are told to connect to %s, which only the machine it runs on can reach.\n"+
			"Set MACHINARCHY_AGENT_GATEWAY_URL on the server, or pass --agent-url https://HOST:PORT.\n\n", sanitize.Line(agentURL)); err != nil {
			return err
		}
	}

	// The script knows the server's own address for agents, so another one
	// needs the blob, as does a file and an unusual token.
	if offer.installer != nil && o.tokenOut == "" && o.agentURL == "" && agentTokenShape.MatchString(issued.Token) {
		return printInstallCommand(command, f, printer, *offer.installer, target, document, issued.Token, o.lines)
	}
	if o.lines != nil { // a token of an unknown shape: the blob holds no lines
		shared.WriteAgentLines(command.ErrOrStderr(), []string{name}, "", lineTexts(o.lines.Hosts[0].Lines))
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
		blobSource, paste = `--blob-file "$OLDPWD/agent.blob"`, "after copying the blob file there as agent.blob, in the folder where that file is"
	}
	cleanup := ""
	if tokenFile != "" {
		cleanup = " and agent.blob"
	}
	_, err := fmt.Fprintf(command.ErrOrStderr(), "Agent enrolment for %s (token valid until %s).\n%s\n\n"+
		"On the machine (systemd Linux, amd64 or arm64), run this one command; %s:\n\n"+
		"  %s%s --start)\n\n"+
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
		Short: "Print the command that installs the agent of a host, with a new one-time token (owner)",
		Long: "Issues a new one-time token for an existing host and prints the command to run on the machine. It fetches the\n" +
			"installer from the server and holds the token, which is shown once. With a certificate that not every machine knows,\n" +
			"it is four lines that compare the installer first.\n" +
			"With --token-out or --agent-url, and from a server that hands out no installer, it is an install blob instead:\n" +
			"the server's address, its public keys and the token as base64, for the installer from GitHub.",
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
			offer, err := agentGateway(command, inventory)
			if err != nil {
				return err
			}
			if showKey {
				if _, err := fmt.Fprintf(command.ErrOrStderr(), "Controller public key: %s\n", sanitize.Line(strings.Join(offer.keys, ","))); err != nil {
					return err
				}
			}

			return issueAgentEnrolment(command, f, access, host, offer, o)
		},
	}
	command.Flags().DurationVar(&o.ttl, "ttl", time.Hour, "How long the token stays valid (1m to 24h)")
	command.Flags().StringVar(&o.tokenOut, "token-out", "", "Write an install blob for the installer from GitHub to this new file (mode 0600, never overwrites)")
	command.Flags().StringVar(&o.agentURL, "agent-url", "", agentURLUsage)
	command.Flags().BoolVar(&o.revokeOld, "revoke-old", false, "Also revoke this host's earlier unused tokens")
	addRetiredBrokerFlags(command, &o.retired)
	command.Flags().BoolVar(&showKey, "show-controller-key", false, "Also print the controller public key")

	return command
}

// checkAgentFlags refuses flags that do not go with --agent.
func checkAgentFlags(command *cobra.Command, args []string, o hostsAddOptions) error {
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
	if len(o.assignments) > 0 && (o.tokenOut != "" || o.agentURL != "") {
		return clierr.Usagef("--for goes into the command of the server, so it takes no --token-out and no --agent-url")
	}

	return nil
}

// checkAgentAssignments refuses --for before a host is made: when there is no
// command for the lines to go into, or an assignment that does not exist.
func checkAgentAssignments(command *cobra.Command, client api.Client, offer *gatewayOffer, assignments []string) error {
	if len(assignments) == 0 {
		return nil
	}
	if offer.installer == nil {
		return clierr.Detailed(clierr.ExitFailure, errors.New("this server hands out no installer, so --for has no command to go into"),
			"nothing was changed", "machinarchy hosts add NAME --agent")
	}
	_, err := readAssignments(command.Context(), client, assignments)

	return err
}

// runHostsAddAgent registers a host reached through an agent and issues its install blob.
func runHostsAddAgent(command *cobra.Command, f *cli.Factory, args []string, o hostsAddOptions) error {
	if err := checkAgentFlags(command, args, o); err != nil {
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
	offer, err := agentGateway(command, inventory)
	if err != nil {
		return err
	}
	if err := checkAgentAssignments(command, client, offer, o.assignments); err != nil {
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

	enrol := enrollOptions{ttl: o.ttl, tokenOut: o.tokenOut, agentURL: o.agentURL}
	if len(o.assignments) > 0 {
		if enrol.lines, err = linesForNewHost(command.Context(), client, *host, o.assignments); err != nil {
			return err
		}
	}

	return issueAgentEnrolment(command, f, access, *host, offer, enrol)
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
