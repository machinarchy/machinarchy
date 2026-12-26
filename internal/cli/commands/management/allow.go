package management

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
)

// newConfigAllow adds one entry to the execution policy. It is "publish" with
// the document prepared, so the server's rules for publishing apply to it.
func newConfigAllow(f *cli.Factory) *cobra.Command {
	return &cobra.Command{Use: "allow ENTRY", Short: "Allow one program, with its argument patterns, to be run", Args: cobra.ExactArgs(1),
		Long: "Adds ENTRY to the programs the server allows and publishes it as a new configuration revision.\n" +
			"ENTRY is the program and one pattern per argument, quoted as one word. It does not turn execution on.\n" +
			"An entry ending in * allows any further arguments and has to be typed again, or given to --confirm.",
		Example: "  machinarchy runtime-config allow uptime\n  machinarchy runtime-config allow \"systemctl status {unit}\"",
		RunE:    func(cmd *cobra.Command, args []string) error { return runAllow(f, cmd, args[0]) }}
}

func runAllow(f *cli.Factory, cmd *cobra.Command, raw string) error {
	fields := strings.Fields(raw)
	if len(fields) == 0 || strings.ContainsFunc(raw, unicode.IsControl) {
		return clierr.Usagef("ENTRY must be one line: a program and its argument patterns")
	}
	entry := strings.Join(fields, " ")
	client, err := f.NewManagementClient(cmd.Context())
	if err != nil {
		return err
	}
	active, err := client.RuntimeConfig(cmd.Context())
	if err != nil {
		return askAnOwner(err, entry)
	}
	policy, err := readPolicy(active)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(policy.allowed, func(e string) bool { return strings.Join(strings.Fields(e), " ") == entry }) {
		return printAllowed(f, cmd, "config.allow_present", entry, policy.enabled, active)
	}
	document, err := policy.with(entry)
	if err != nil {
		return err
	}
	if _, err := client.ValidateRuntimeConfig(cmd.Context(), document); err != nil {
		return askAnOwner(err, entry)
	}
	if err := confirmAllow(f, policy.allowed, entry, fields[len(fields)-1] == "*"); err != nil {
		return err
	}
	// The revision that was read is the precondition: a change made meanwhile
	// is refused, not overwritten.
	published, err := client.PublishRuntimeConfig(cmd.Context(), policy.revision, document, "allow "+entry)
	if err != nil {
		return askAnOwner(err, entry)
	}
	return printAllowed(f, cmd, "config.allowed", entry, policy.enabled, published)
}

// confirmAllow shows the list before and after and asks. A wide entry has to
// be named, so --yes alone never allows it.
func confirmAllow(f *cli.Factory, before []string, entry string, wide bool) error {
	after := append(slices.Clone(before), entry)
	change := fmt.Sprintf("Allowed now:  %s\nAllowed then: %s", quoteList(before), quoteList(after))
	if _, err := fmt.Fprintln(f.Streams.ErrOut, change); err != nil {
		return err
	}
	if wide {
		return f.ConfirmWidening(fmt.Sprintf("%q allows any further arguments", entry), entry)
	}
	return f.RequireConfirmation(fmt.Sprintf("Allow %q?", entry))
}

func quoteList(entries []string) string {
	if len(entries) == 0 {
		return "nothing"
	}
	quoted := make([]string, len(entries))
	for i, entry := range entries {
		quoted[i] = fmt.Sprintf("%q", entry)
	}
	return strings.Join(quoted, ", ")
}

// executionPolicy is the part of the active revision this command changes;
// config keeps the rest exactly as the server sent it.
type executionPolicy struct {
	revision uint64
	config   map[string]any
	allowed  []string
	enabled  bool
}

func readPolicy(raw json.RawMessage) (executionPolicy, error) {
	var active struct {
		Revision struct {
			Revision uint64          `json:"revision"`
			Config   json.RawMessage `json:"config"`
		} `json:"revision"`
	}
	var policy executionPolicy
	unreadable := errors.New("the server's runtime configuration has no execution policy this command can read")
	if err := json.Unmarshal(raw, &active); err != nil || active.Revision.Revision == 0 {
		return policy, unreadable
	}
	var typed struct {
		Operations *struct {
			Enabled         bool     `json:"enabled"`
			AllowedPrograms []string `json:"allowedPrograms"`
		} `json:"operations"`
	}
	decoder := json.NewDecoder(bytes.NewReader(active.Revision.Config))
	decoder.UseNumber()
	if err := decoder.Decode(&policy.config); err != nil {
		return policy, unreadable
	}
	if err := json.Unmarshal(active.Revision.Config, &typed); err != nil || typed.Operations == nil {
		return policy, unreadable
	}
	policy.revision, policy.allowed, policy.enabled = active.Revision.Revision, typed.Operations.AllowedPrograms, typed.Operations.Enabled
	return policy, nil
}

// with is the configuration with entry added to the allowed programs.
func (p executionPolicy) with(entry string) (json.RawMessage, error) {
	operations, ok := p.config["operations"].(map[string]any)
	if !ok {
		return nil, errors.New("the server's runtime configuration has no operations section")
	}
	operations["allowedPrograms"] = append(slices.Clone(p.allowed), entry)
	return json.Marshal(p.config)
}

// askAnOwner says who can do this when the server refuses the caller.
func askAnOwner(err error, entry string) error {
	var refused *api.Error
	if errors.As(err, &refused) && refused.Forbidden() && !refused.AboutCode() {
		// The server's own error is not wrapped: its general advice would win.
		return clierr.Detailed(clierr.ExitAuth, errors.New(refused.Error()), "Only an owner, signed in as a person, can change the allowed programs.",
			"Ask an owner to run: machinarchy runtime-config allow "+shared.ShellQuote(entry))
	}
	return err
}

func printAllowed(f *cli.Factory, cmd *cobra.Command, id, entry string, enabled bool, document json.RawMessage) error {
	printer, err := f.Printer(cmd.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printDocument(printer, document)
	}
	if err := shared.PrintMessage(cmd, f, msg.Get(id).With(msg.Vars{"entry": entry})); err != nil {
		return err
	}
	if !enabled {
		return shared.PrintMessage(cmd, f, msg.Get("config.execution_off"))
	}
	return nil
}
