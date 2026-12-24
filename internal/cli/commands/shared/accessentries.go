package shared

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// maxKeyFile bounds a key file or a password read from stdin.
const maxKeyFile = 1 << 20

// Values of --how.
const (
	HowSSHKey      = "ssh-key"
	HowSSHPassword = "ssh-password"
	HowAgent       = "agent"
)

// Host-key policies, in the words of the spec.
const (
	PolicyApprove = "approve"
	PolicyTOFU    = "tofu"
	PolicyPinned  = "pinned"
)

// accessClients returns the plain, access and inventory halves of the API client.
func AccessClients(ctx context.Context, f *cli.Factory) (api.Client, api.AccessClient, api.InventoryClient, error) {
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	access, ok := client.(api.AccessClient)
	if !ok {
		return nil, nil, nil, errors.New("API client does not support Access Profiles")
	}
	inventory, ok := client.(api.InventoryClient)
	if !ok {
		return nil, nil, nil, errors.New("API client does not support Access Profiles")
	}

	return client, access, inventory, nil
}

func SpecString(spec map[string]any, key string) string {
	value, _ := spec[key].(string)

	return value
}

// describeHow turns an Access Profile spec into the words of --how.
func DescribeHow(spec map[string]any) string {
	switch SpecString(spec, "connectorKind") {
	case "agent":
		return HowAgent
	case "ssh":
		if SpecString(spec, "authenticationMethod") == "private-key" {
			return HowSSHKey
		}

		return HowSSHPassword
	default:
		return "unknown"
	}
}

// wizardStopped turns a closed or "back" answer into a calm stop.
func WizardStopped(err error) error {
	if errors.Is(err, ui.ErrBack) || errors.Is(err, io.EOF) {
		return clierr.Newf(clierr.ExitFailure, "", "stopped; nothing was changed")
	}

	return err
}

// chooseHostKeyPolicy applies the host-key policy; tofu is offered only with a key.
func ChooseHostKeyPolicy(p *ui.Prompter, given, how string) (string, error) {
	switch given {
	case PolicyApprove, PolicyPinned:
		return given, nil
	case PolicyTOFU:
		if how != HowSSHKey {
			return "", clierr.Detailed(clierr.ExitUsage, errors.New("tofu works only with an SSH key"),
				"trusting the first key seen is allowed only with key logins", "--host-key-policy approve")
		}

		return given, nil
	case "":
	default:
		return "", clierr.Usagef("--host-key-policy must be approve, tofu or pinned")
	}
	if !p.Interactive {
		return PolicyApprove, nil
	}
	options, values := []string{"ask me to approve each host key (recommended)", "only keys I pin"}, []string{PolicyApprove, PolicyPinned}
	if how == HowSSHKey {
		options = append(options, "trust the first key seen (a lab setting)")
		values = append(values, PolicyTOFU)
	}
	index, err := p.Choice("Which SSH host keys does Machinarchy accept?", options, 0)
	if err != nil {
		return "", WizardStopped(err)
	}

	return values[index], nil
}

func ReadKeyFile(path string) (string, error) {
	path = fsutil.ArgPath(path)
	info, err := os.Stat(path)
	if err != nil {
		return "", clierr.Newf(clierr.ExitNotFound, "Check the path of the private key file.", "cannot read the key file %q", sanitize.Line(path))
	}
	if !info.Mode().IsRegular() || info.Size() > maxKeyFile {
		return "", clierr.Usagef("%q is not a regular key file of at most 1 MiB", sanitize.Line(path))
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the path is the user's own --key-file.
	if err != nil {
		return "", clierr.Newf(clierr.ExitFailure, "Check the file's permissions.", "cannot read the key file %q", sanitize.Line(path))
	}
	text := strings.TrimSpace(string(data))
	if !strings.Contains(text, "PRIVATE KEY") {
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("%q does not look like an SSH private key", sanitize.Line(path)),
			"a private key file starts with -----BEGIN ... PRIVATE KEY-----; a .pub file is the public half and cannot log in",
			"machinarchy access add NAME --how ssh-key --key-file PATH-OF-THE-PRIVATE-KEY")
	}

	return string(data), nil
}

func ReadLimitedStdin(in io.Reader, what string) (string, error) {
	data, err := io.ReadAll(io.LimitReader(Input(in), maxKeyFile+1))
	if err != nil {
		return "", fmt.Errorf("read %s from stdin: %w", what, err)
	}
	if len(data) > maxKeyFile {
		return "", clierr.Usagef("%s on stdin is longer than 1 MiB", what)
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if value == "" {
		return "", clierr.Usagef("%s on stdin is empty", what)
	}

	return value, nil
}

// makeAccessWithSecret is createAccessWithSecret without the success line.
func MakeAccessWithSecret(command *cobra.Command, f *cli.Factory, name, description, value string, spec map[string]any) (*api.AccessProfile, error) {
	management, err := f.NewManagementClient(command.Context())
	if err != nil {
		return nil, err
	}
	document, err := json.Marshal(map[string]string{"name": name, "description": "Credential of access entry " + name,
		"purpose": "ssh-credential", "value": value})
	if err != nil {
		return nil, err
	}
	raw, err := management.CreateSecret(command.Context(), document)
	if err != nil {
		return nil, fmt.Errorf("store the credential: %w", err)
	}
	var created SecretMetadata
	if err := json.Unmarshal(raw, &created); err != nil {
		return nil, fmt.Errorf("decode the stored credential: %w", err)
	}
	spec["credential"] = map[string]any{"id": created.ID, "version": created.CurrentVersion}

	profile, err := MakeAccess(command, f, name, description, spec)
	if err != nil {
		if retireErr := management.DeleteSecret(command.Context(), created.ID); retireErr != nil {
			return nil, fmt.Errorf("%w (the stored credential %s could not be removed again: %w; remove it with 'machinarchy secret delete %s')",
				err, created.ID, retireErr, created.ID)
		}

		return nil, err
	}

	return profile, nil
}

func MakeAccess(command *cobra.Command, f *cli.Factory, name, description string, spec map[string]any) (*api.AccessProfile, error) {
	_, access, _, err := AccessClients(command.Context(), f)
	if err != nil {
		return nil, err
	}
	profile, err := access.CreateAccessProfile(command.Context(), api.AccessProfileInput{Name: name, Description: description, Spec: spec})
	if err != nil {
		return nil, fmt.Errorf("add access entry: %w", err)
	}

	return profile, nil
}

func AnnounceAccess(command *cobra.Command, f *cli.Factory, profile *api.AccessProfile) error {
	if f.Config().Quiet() {
		_, err := fmt.Fprintln(command.OutOrStdout(), profile.ID)

		return err
	}

	return PrintMessage(command, f, msg.Get("access.created").With(msg.Vars{"name": sanitize.Line(profile.Name)}))
}
