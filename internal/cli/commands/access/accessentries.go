package access

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/shell"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// NewAccessCommand lists, shows, adds and removes access entries.
func NewAccessCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "access",
		Short: "List, add, show and remove how Machinarchy reaches machines",
		Long: "An access entry says how the controller logs in to machines: with an SSH key, with an SSH password, or through\n" +
			"an installed agent. Keys and passwords are stored encrypted on the server and are never shown again.",
		Example: "  machinarchy access\n  machinarchy access add deploy-key --how ssh-key --user deploy --key-file ~/.ssh/id_ed25519\n  machinarchy access show deploy-key",
		Args:    cobra.NoArgs,
		RunE:    listAccess(f),
	}
	command.AddCommand(newAccessShowCommand(f), newAccessAddCommand(f), newAccessRotateCommand(f), newAccessRemoveCommand(f))
	shared.CompleteChildren(command, shared.CompleteAccessNames(f, true), "show", "rotate", "remove")

	return command
}

// accessRow is one access entry as `access -o json` prints it. It holds
// secret references never values.
type accessRow struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	How         string `json:"how" yaml:"how"`
	User        string `json:"user,omitempty" yaml:"user,omitempty"`
	HostKey     string `json:"hostKeyPolicy,omitempty" yaml:"hostKeyPolicy,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Hosts       int    `json:"hosts" yaml:"hosts"`
}

func listAccess(f *cli.Factory) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, _ []string) error {
		client, _, inventory, err := shared.AccessClients(command.Context(), f)
		if err != nil {
			return err
		}
		profiles, err := shared.Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
			return client.ListAccessProfiles(command.Context(), cursor)
		})
		if err != nil {
			return fmt.Errorf("list access entries: %w", err)
		}
		hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
		if err != nil {
			return fmt.Errorf("list hosts: %w", err)
		}
		uses := hostsPerProfile(hosts)

		documents := make([]accessRow, 0, len(profiles))
		rows := make([][]string, 0, len(profiles))
		names := make([]string, 0, len(profiles))
		for _, profile := range profiles {
			detail, err := inventory.GetAccessProfile(command.Context(), profile.ID)
			if err != nil {
				return fmt.Errorf("read access entry %q: %w", sanitize.Line(profile.Name), err)
			}
			row := newAccessRow(detail, uses[profile.ID])
			documents = append(documents, row)
			names = append(names, profile.Name)
			rows = append(rows, []string{sanitize.Line(row.Name), row.How, sanitize.Line(row.User), fmt.Sprint(row.Hosts)})
		}

		return shared.PrintList(command, f, documents, names, []string{"NAME", "HOW", "USER", "HOSTS"}, rows)
	}
}

func hostsPerProfile(hosts []api.Host) map[string]int {
	uses := make(map[string]int)
	for _, host := range hosts {
		if id := host.Spec.AccessProfileID; id != "" {
			uses[id]++
		}
	}

	return uses
}

func newAccessRow(detail *api.AccessProfileDetail, hosts int) accessRow {
	row := accessRow{ID: detail.ID, Name: detail.Name, Description: detail.Description, Hosts: hosts,
		How: shared.DescribeHow(detail.Spec), User: shared.SpecString(detail.Spec, "username"), HostKey: shared.SpecString(detail.Spec, "hostKeyPolicy")}

	return row
}

// policyWords explains a host-key policy to a person.
func policyWords(policy string) string {
	switch policy {
	case shared.PolicyApprove:
		return "ask me to approve each host key"
	case shared.PolicyTOFU:
		return "trust the first key seen (a lab setting)"
	case shared.PolicyPinned:
		return "only keys I pin"
	case "ca":
		return "keys signed by a certificate authority"
	case "":
		return "the server's default (ask me to approve each host key)"
	default:
		return sanitize.Line(policy)
	}
}

func newAccessShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show how an access entry works and which hosts use it",
		Long:    "Shows how an access entry works. The key or password is never shown: it cannot be read back from the server. For a key that the server made, it prints the public half, which goes on each machine.",
		Example: "  machinarchy access show deploy-key",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, _, inventory, err := shared.AccessClients(command.Context(), f)
			if err != nil {
				return err
			}
			id, err := shared.ResolveProfile(command, client, args[0])
			if err != nil {
				return err
			}
			detail, err := inventory.GetAccessProfile(command.Context(), id)
			if err != nil {
				return fmt.Errorf("read access entry: %w", err)
			}
			hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
			if err != nil {
				return fmt.Errorf("list hosts: %w", err)
			}
			var users []string
			for _, host := range hosts {
				if host.Spec.AccessProfileID == id {
					users = append(users, host.Metadata.Name)
				}
			}
			row := newAccessRow(detail, len(users))

			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(struct {
					accessRow   `yaml:",inline"`
					HostNames   []string `json:"hostNames" yaml:"hostNames"`
					PublicKey   string   `json:"publicKey,omitempty" yaml:"publicKey,omitempty"`
					Fingerprint string   `json:"fingerprint,omitempty" yaml:"fingerprint,omitempty"`
				}{row, nonNil(users), detail.PublicKey, detail.Fingerprint})
			}

			if _, err = fmt.Fprintln(command.OutOrStdout(), strings.Join(accessLines(row, users), "\n")); err != nil || detail.PublicKey == "" {
				return err
			}

			return printPublicKey(command, f, api.GeneratedAccessKey{PublicKey: detail.PublicKey, Fingerprint: detail.Fingerprint}, row.User)
		},
	}
}

// accessLines are what `access show` says about an entry and its hosts.
func accessLines(row accessRow, users []string) []string {
	lines := []string{"Name:  " + sanitize.Line(row.Name), "How:   " + accessHowWords(row.How)}
	if row.User != "" {
		lines = append(lines, "User:  "+sanitize.Line(row.User))
	}
	if row.How != shared.HowAgent {
		lines = append(lines, "Host keys: "+policyWords(row.HostKey), "Secret: stored encrypted on the server; it is never shown")
	}
	if row.Description != "" {
		lines = append(lines, "Note:  "+sanitize.Line(row.Description))
	}
	if len(users) == 0 {
		lines = append(lines, "Hosts using it: none")
	} else {
		quoted := make([]string, 0, len(users))
		for _, name := range users {
			quoted = append(quoted, sanitize.Line(name))
		}
		lines = append(lines, fmt.Sprintf("Hosts using it (%d): %s", len(users), strings.Join(quoted, ", ")))
	}

	return lines
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

func accessHowWords(how string) string {
	switch how {
	case shared.HowSSHKey:
		return "ssh with a key"
	case shared.HowSSHPassword:
		return "ssh with a password"
	case shared.HowAgent:
		return "through an installed agent"
	default:
		return how
	}
}

type accessAddOptions struct {
	how, user, keyFile, hostKeyPolicy, description string
	passwordStdin, generateKey                     bool
}

func newAccessAddCommand(f *cli.Factory) *cobra.Command {
	var o accessAddOptions
	command := &cobra.Command{
		Use:   "add NAME [--how ssh-key|ssh-password|agent] [--user USER] [--key-file FILE | --password-stdin | --generate-key]",
		Short: "Add an access entry (owner)",
		Long: "Adds an access entry. Without flags it asks what it needs. The key or password is typed without echo, read from\n" +
			"--key-file or from stdin with --password-stdin; it is never a flag value, is stored encrypted on the server\n" +
			"and is never printed. Host keys: approve (default, you approve each key), tofu (the first key seen is trusted:\n" +
			"a lab setting, keys only) or pinned (only keys you pin). With --generate-key the server makes an ed25519 key,\n" +
			"keeps the private half and prints only the public key to install in ~/.ssh/authorized_keys.",
		Example: "  machinarchy access add deploy-key --how ssh-key --user deploy --key-file ~/.ssh/id_ed25519\n" +
			"  machinarchy access add deploy-key --how ssh-key --user deploy --generate-key\n" +
			"  " + shell.Pipe("machinarchy access add lab --how ssh-password --user ops --password-stdin", "PW") + "\n" +
			"  machinarchy access add agents --how agent",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return runAccessAdd(command, f, strings.TrimSpace(args[0]), o)
		},
	}
	flags := command.Flags()
	flags.StringVar(&o.how, "how", "", "ssh-key, ssh-password or agent")
	cli.CompleteFlag(command, "how", cli.CompleteFixed("ssh-key", "ssh-password", "agent"))
	flags.StringVar(&o.user, "user", "", "SSH login user")
	flags.StringVar(&o.keyFile, "key-file", "", "File with the SSH private key")
	flags.BoolVar(&o.passwordStdin, "password-stdin", false, "Read the SSH password from stdin")
	flags.BoolVar(&o.generateKey, "generate-key", false, "Have the server generate the SSH key and print its public half")
	flags.StringVar(&o.hostKeyPolicy, "host-key-policy", "", "approve (default), tofu (keys only) or pinned")
	cli.CompleteFlag(command, "host-key-policy", cli.CompleteFixed("approve", "tofu", "pinned"))
	flags.StringVar(&o.description, "description", "", "What the entry is for")

	return command
}

func runAccessAdd(command *cobra.Command, f *cli.Factory, name string, o accessAddOptions) error {
	if name == "" {
		return clierr.Usagef("the access entry needs a name")
	}
	prompter := f.Prompter()
	how, err := chooseHow(prompter, o.how)
	if err != nil {
		return err
	}
	if o.generateKey && (how != shared.HowSSHKey || o.keyFile != "" || o.passwordStdin) {
		return clierr.Usagef("--generate-key goes with --how ssh-key only, and not with --key-file or --password-stdin")
	}
	if how == shared.HowAgent {
		if o.user != "" || o.keyFile != "" || o.passwordStdin || o.hostKeyPolicy != "" {
			return clierr.Usagef("an agent entry takes no --user, --key-file, --password-stdin or --host-key-policy")
		}

		return createAccess(command, f, name, o.description, map[string]any{"connectorKind": "agent", "enabled": true})
	}

	user, err := askUser(prompter, o.user, name)
	if err != nil {
		return err
	}
	policy, err := shared.ChooseHostKeyPolicy(prompter, o.hostKeyPolicy, how)
	if err != nil {
		return err
	}
	if o.generateKey {
		return createAccessWithKey(command, f, name, o.description, map[string]any{
			"connectorKind": "ssh", "enabled": true, "username": user, "authenticationMethod": "private-key", "hostKeyPolicy": policy})
	}
	value, err := readCredential(command, prompter, how, o)
	if err != nil {
		return err
	}

	method := "password"
	if how == shared.HowSSHKey {
		method = "private-key"
	}
	return createAccessWithSecret(command, f, name, o.description, value, map[string]any{
		"connectorKind": "ssh", "enabled": true, "username": user, "authenticationMethod": method, "hostKeyPolicy": policy})
}

func chooseHow(p *ui.Prompter, given string) (string, error) {
	options := []string{shared.HowSSHKey, shared.HowSSHPassword, shared.HowAgent}
	if given != "" {
		for _, option := range options {
			if given == option {
				return given, nil
			}
		}

		return "", clierr.Usagef("--how must be ssh-key, ssh-password or agent")
	}
	index, err := p.Choice("How does Machinarchy reach your machines?",
		[]string{"ssh with a key", "ssh with a password", "an installed agent"}, 0)
	if errors.Is(err, ui.ErrNoInput) {
		return "", shared.InputRequired("--how", "machinarchy access add NAME --how ssh-key|ssh-password|agent")
	}
	if err != nil {
		return "", shared.WizardStopped(err)
	}

	return options[index], nil
}

func askUser(p *ui.Prompter, given, name string) (string, error) {
	if strings.TrimSpace(given) != "" {
		return strings.TrimSpace(given), nil
	}
	user, err := p.Line("SSH login user", "")
	if errors.Is(err, ui.ErrNoInput) {
		return "", shared.InputRequired("--user", "machinarchy access add "+name+" --user USER")
	}
	if err != nil {
		return "", shared.WizardStopped(err)
	}
	if strings.TrimSpace(user) == "" {
		return "", clierr.Usagef("the SSH login user cannot be empty")
	}

	return strings.TrimSpace(user), nil
}

// readCredential gets the key or password from a file, stdin or a hidden prompt.
func readCredential(command *cobra.Command, p *ui.Prompter, how string, o accessAddOptions) (string, error) {
	switch {
	case how == shared.HowSSHKey && o.passwordStdin, how == shared.HowSSHPassword && o.keyFile != "":
		return "", clierr.Usagef("--key-file goes with --how ssh-key and --password-stdin with --how ssh-password")
	case o.keyFile != "" && o.passwordStdin:
		return "", clierr.Usagef("use one of --key-file and --password-stdin")
	case how == shared.HowSSHKey && o.keyFile != "":
		return shared.ReadKeyFile(o.keyFile)
	case how == shared.HowSSHPassword && o.passwordStdin:
		return shared.ReadLimitedStdin(command.InOrStdin(), "the password")
	}

	if how == shared.HowSSHKey {
		path, err := p.Line("Path of the SSH private key file", "")
		if errors.Is(err, ui.ErrNoInput) {
			return "", shared.InputRequired("--key-file", "machinarchy access add NAME --how ssh-key --key-file FILE")
		}
		if err != nil {
			return "", shared.WizardStopped(err)
		}

		return shared.ReadKeyFile(strings.TrimSpace(path))
	}
	password, err := p.Secret("SSH password (not shown)")
	if errors.Is(err, ui.ErrNoInput) {
		return "", shared.InputRequired("--password-stdin", shell.Pipe("machinarchy access add NAME --how ssh-password --user USER --password-stdin", "PASSWORD"))
	}
	if err != nil {
		return "", shared.WizardStopped(err)
	}
	if password == "" {
		return "", clierr.Usagef("the password cannot be empty")
	}

	return password, nil
}

// createAccessWithSecret stores the credential as a secret, then the entry. If
// the entry cannot be created the new secret is retired again.
func createAccessWithSecret(command *cobra.Command, f *cli.Factory, name, description, value string, spec map[string]any) error {
	profile, err := shared.MakeAccessWithSecret(command, f, name, description, value, spec)
	if err != nil {
		return err
	}

	return shared.AnnounceAccess(command, f, profile)
}

// createAccessWithKey has the server generate the key, then prints the public
// half and how to install it (ADR-108 §2). The private half never reaches here.
func createAccessWithKey(command *cobra.Command, f *cli.Factory, name, description string, spec map[string]any) error {
	_, access, _, err := shared.AccessClients(command.Context(), f)
	if err != nil {
		return err
	}
	profile, err := access.CreateAccessProfile(command.Context(), api.AccessProfileInput{Name: name, Description: description, Spec: spec, GenerateKey: true})
	if err != nil {
		return fmt.Errorf("add access entry: %w", err)
	}
	if err = shared.AnnounceAccess(command, f, profile); err != nil {
		return err
	}

	return printPublicKey(command, f, api.GeneratedAccessKey{PublicKey: profile.PublicKey, Fingerprint: profile.Fingerprint}, strings.TrimSpace(fmt.Sprint(spec["username"])))
}

// printPublicKey shows the authorized_keys line, its fingerprint and the one
// command that installs it. Machinarchy does not run it (ADR-108 §2).
func printPublicKey(command *cobra.Command, f *cli.Factory, key api.GeneratedAccessKey, user string) error {
	if f.Config().Quiet() {
		_, err := fmt.Fprintln(command.OutOrStdout(), key.PublicKey)

		return err
	}
	out := command.OutOrStdout()
	_, err := fmt.Fprintf(out, "\nPublic key (fingerprint %s):\n  %s\n\nOn each machine, signed in as %s, run:\n  umask 077 && mkdir -p ~/.ssh && echo '%s' >> ~/.ssh/authorized_keys\n",
		sanitize.Line(key.Fingerprint), sanitize.Line(key.PublicKey), sanitize.Line(user), sanitize.Line(key.PublicKey))

	return err
}

func createAccess(command *cobra.Command, f *cli.Factory, name, description string, spec map[string]any) error {
	profile, err := shared.MakeAccess(command, f, name, description, spec)
	if err != nil {
		return err
	}

	return shared.AnnounceAccess(command, f, profile)
}

func newAccessRemoveCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "remove NAME",
		Short: "Remove an access entry (owner)",
		Long: "Removes an access entry from the server. You confirm by typing its name (in a script: --confirm NAME); --yes is\n" +
			"not enough. The server refuses while hosts use the entry. The stored key or password is NOT retired: remove it\n" +
			"with 'machinarchy secret delete' when it is no longer needed.",
		Example: "  machinarchy access remove old-key\n  machinarchy access remove old-key --confirm old-key",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, access, _, err := shared.AccessClients(command.Context(), f)
			if err != nil {
				return err
			}
			id, err := shared.ResolveProfile(command, client, args[0])
			if err != nil {
				return err
			}
			if err := f.ConfirmTyped(fmt.Sprintf("Remove access entry %q? Hosts that use it must be moved first.", sanitize.Line(args[0])), args[0]); err != nil {
				return err
			}
			if err := access.DeleteAccessProfile(command.Context(), id); err != nil {
				return fmt.Errorf("remove access entry: %w", err)
			}

			return shared.PrintMessage(command, f, msg.Get("access.removed").With(msg.Vars{"name": sanitize.Line(args[0])}))
		},
	}
}

//nolint:gocognit // predates the limit; split when next reworked
func newAccessRotateCommand(f *cli.Factory) *cobra.Command {
	var version uint64
	var checkAll, generateKey bool
	command := &cobra.Command{
		Use:   "rotate NAME [--version N] [--check-all | --generate-key]",
		Short: "Point an access entry at another version of its key or password (owner)",
		Long: "Pins the access entry to another version of the secret it already uses (default: the newest; create one with\n" +
			"'machinarchy secret rotate'). New work uses the new version; runs already queued keep the old one. Afterwards it\n" +
			"checks one host that uses the entry (--check-all: every host) and exits non-zero if a check fails. A failed check does\n" +
			"not undo the change: roll back with --version OLD. The old version stays valid until 'machinarchy secret retire-version'.\n" +
			"--generate-key makes a new key on the server instead and prints its public half; the entry keeps using its old\n" +
			"key until you install the new one and run 'machinarchy access rotate NAME' to pin it.",
		Example: "  machinarchy access rotate deploy-key\n  machinarchy access rotate deploy-key --version 1 --check-all\n  machinarchy access rotate deploy-key --generate-key",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, access, inventory, err := shared.AccessClients(command.Context(), f)
			if err != nil {
				return err
			}
			id, err := shared.ResolveProfile(command, client, args[0])
			if err != nil {
				return err
			}
			detail, err := inventory.GetAccessProfile(command.Context(), id)
			if err != nil {
				return fmt.Errorf("read access entry: %w", err)
			}
			if generateKey {
				if version != 0 || checkAll {
					return clierr.Usagef("--generate-key takes no --version or --check-all")
				}
				key, genErr := access.GenerateAccessProfileKey(command.Context(), id, detail.CurrentRevision)
				if genErr != nil {
					return fmt.Errorf("generate key: %w", genErr)
				}
				if _, err = fmt.Fprintf(command.OutOrStdout(), "New key is version %d of the secret. Access entry %s still uses its old key.\n", key.SecretVersion, sanitize.Line(args[0])); err != nil {
					return err
				}
				if err = printPublicKey(command, f, *key, fmt.Sprint(detail.Spec["username"])); err != nil {
					return err
				}
				_, err = fmt.Fprintf(command.OutOrStdout(), "\nAfter installing it, run: machinarchy access rotate %s --version %d\n", sanitize.Line(args[0]), key.SecretVersion)

				return err
			}
			rotated, err := access.RotateAccessProfileCredential(command.Context(), id, detail.CurrentRevision, version)
			if err != nil {
				return fmt.Errorf("rotate access entry: %w", err)
			}
			out := command.OutOrStdout()
			if _, err = fmt.Fprintf(out, "Access entry %s now uses revision %d.\n", sanitize.Line(args[0]), rotated.Revision); err != nil {
				return err
			}
			hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
			if err != nil {
				return fmt.Errorf("list hosts: %w", err)
			}
			var failed []string
			checked := 0
			for _, host := range hosts {
				if host.Spec.AccessProfileID != id {
					continue
				}
				if checked > 0 && !checkAll {
					break
				}
				checked++
				name := sanitize.Line(host.Metadata.Name)
				check, checkErr := client.CheckHost(command.Context(), string(host.Metadata.ID))
				switch {
				case checkErr != nil:
					failed = append(failed, name)
					_, err = fmt.Fprintf(out, "  %s: check failed: %s\n", name, sanitize.Line(checkErr.Error()))
				case !check.Ready:
					failed = append(failed, name)
					_, err = fmt.Fprintf(out, "  %s: not ready (%s)\n", name, sanitize.Line(check.Reason))
				default:
					_, err = fmt.Fprintf(out, "  %s: ready\n", name)
				}
				if err != nil {
					return err
				}
			}
			if checked == 0 {
				_, err = fmt.Fprintln(out, "No host uses this access entry yet, so nothing was checked.")
				return err
			}
			if len(failed) > 0 {
				return clierr.Newf(clierr.ExitConflict, "Roll back with: machinarchy access rotate "+args[0]+" --version OLD",
					"credential changed, but %d host check(s) failed: %s", len(failed), strings.Join(failed, ", "))
			}
			return nil
		},
	}
	command.Flags().Uint64Var(&version, "version", 0, "Secret version to use (default: newest not retired)")
	command.Flags().BoolVar(&checkAll, "check-all", false, "Check every host that uses the entry, not just one")
	command.Flags().BoolVar(&generateKey, "generate-key", false, "Add a server-generated key as a new version and print its public half")
	return command
}
