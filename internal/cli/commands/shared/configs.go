package shared

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// maxConfigurationDocument is the server's bound on a submitted document
// (ADR-077 section 2).
const MaxConfigurationDocument = 256 << 10

// configurationError names the refusals a person can act on; anything else is
// passed on.
func ConfigurationError(action string, err error) error {
	var apiErr *api.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &apiErr) && apiErr.Status == 404 && action == "reach configurations":
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server stores no configurations (it may predate them)")
	case errors.As(err, &apiErr) && apiErr.Status == 409 && apiErr.Field("code") == "targets_changed":
		return clierr.Newf(clierr.ExitConflict, "run the command again to see the new set of hosts",
			"the set of hosts changed while you were deciding. Nothing was saved")
	}

	return fmt.Errorf("%s: %w", action, err)
}

func ConfigurationClient(command *cobra.Command, f *cli.Factory) (api.Client, api.ConfigurationClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, nil, err
	}
	configurations, ok := client.(api.ConfigurationClient)
	if !ok {
		return nil, nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with configurations")
	}

	return client, configurations, nil
}

// findConfiguration reads one Configuration by name or ID.
func FindConfiguration(ctx context.Context, client api.ConfigurationClient, ref string) (*api.Configuration, error) {
	// Configuration names have the syntax of group names (ADR-076 rule 1).
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a configuration name or ID", sanitize.Line(ref))
	}
	configuration, err := client.GetConfiguration(ctx, ref)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy configs",
			"no configuration %q (a server older than configurations answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}

	return configuration, nil
}

func AllConfigurations(ctx context.Context, client api.ConfigurationClient) ([]api.Configuration, error) {
	configurations, err := Collect(func(cursor string) (api.Page[api.Configuration], error) {
		return client.ListConfigurations(ctx, cursor)
	})
	if err != nil {
		return nil, ConfigurationError("reach configurations", err)
	}
	slices.SortFunc(configurations, func(a, b api.Configuration) int { return strings.Compare(a.Name, b.Name) })

	return configurations, nil
}

// readDocument reads a YAML or JSON document from a file, or stdin for "-".
// The server parses and validates it.
func ReadDocument(command *cobra.Command, file string) (string, error) {
	if file == "" {
		return "", clierr.Usagef("give the document with --file FILE, or --file - to read it from standard input")
	}
	reader := Input(command.InOrStdin())
	if file != "-" {
		// #nosec G304 -- the operator names the file to publish.
		opened, err := os.Open(fsutil.ArgPath(file))
		if err != nil {
			return "", clierr.Usage(err)
		}
		defer func() { _ = opened.Close() }() // read-only: a close error cannot lose data
		reader = opened
	}
	read, err := io.ReadAll(io.LimitReader(reader, MaxConfigurationDocument+1))
	if err != nil {
		return "", fmt.Errorf("read the document: %w", err)
	}
	if len(read) > MaxConfigurationDocument {
		return "", clierr.Usagef("the document is larger than %d bytes", MaxConfigurationDocument)
	}

	return string(read), nil
}

// refersToSecrets reports whether a document has an item with a secret
// reference. It only chooses the credential to send: the server decides, and a
// document this cannot read is refused there.
func RefersToSecrets(document []byte) bool {
	var parsed struct {
		Items []struct {
			Spec map[string]any `yaml:"spec"`
		} `yaml:"items"`
	}
	if yaml.Unmarshal(document, &parsed) != nil {
		return false
	}
	for _, item := range parsed.Items {
		if _, ok := item.Spec["contentFrom"]; ok {
			return true
		}
	}

	return false
}

// TextHiddenNote says who reads the text of a configuration (ADR-132 §4).
const TextHiddenNote = "the text of a configuration is shown to owners and operators only, also to operators of a single env"

// WriteHiddenItems lists what a configuration is about, for somebody who may
// not read its text.
func WriteHiddenItems(out io.Writer, items []api.ConfigItemName) {
	WriteLine(out, "Items (not their text: "+TextHiddenNote+"):")
	for _, item := range items {
		WriteLine(out, "  "+sanitize.Line(strings.TrimSpace(fmt.Sprintf("%s  %s  %s", item.ID, item.Type, item.Target))))
	}
}

// parseRevision reads --revision: a number from 1, or "sha256:" and a full
// document digest.
func ParseRevision(value string) (number uint64, digest string, err error) {
	if hex, found := strings.CutPrefix(value, "sha256:"); found {
		if len(hex) != 64 || strings.Trim(hex, "0123456789abcdef") != "" {
			return 0, "", clierr.Usagef("--revision sha256: needs all 64 lowercase hexadecimal characters of the digest")
		}

		return 0, value, nil
	}
	number, err = strconv.ParseUint(value, 10, 63)
	if err != nil || number == 0 {
		return 0, "", clierr.Usagef("--revision must be 1 or more, or sha256:DIGEST")
	}

	return number, "", nil
}

// revisionByDigest reads the newest revision whose document has the digest.
func RevisionByDigest(ctx context.Context, client api.ConfigurationClient, configurationID, digest string) (*api.ConfigurationRevision, error) {
	revision, err := client.GetConfigurationRevisionByDigest(ctx, configurationID, digest)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy configs revisions NAME", "no revision of this configuration has that digest")
	}
	if err != nil {
		return nil, fmt.Errorf("read revision by digest: %w", err)
	}

	return revision, nil
}

// printStored prints the document with -o, else message.
func PrintStored(command *cobra.Command, f *cli.Factory, value any, message string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(value)
	}
	WriteLine(command.OutOrStdout(), message)

	return nil
}
