package audit

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/anchorcheck"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	auditPageSize = 500
	// auditExportDefaultMax bounds one export so a huge trail cannot fill a disk
	// by accident; --max raises or lowers it.
	auditExportDefaultMax = 100000
)

// NewAuditCommand reads the workspace's tamper-evident audit trail. It needs an
// owner signed in with a password.
func NewAuditCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "audit",
		Short: "List, verify and export the audit trail",
		Long: "Shows who changed what in this workspace, newest first. The trail is append-only and hash-chained; 'verify'\n" +
			"checks the chain and 'export' writes it out as JSON lines together with the head hash. Record the head hash\n" +
			"outside the server to detect later removal of the newest events. Needs an owner signed in with a password.",
		Example: "  machinarchy audit\n  machinarchy audit verify\n  machinarchy audit export --output audit.jsonl\n  machinarchy audit prune --before-id 1200 --archive audit.jsonl --confirm 1200",
		Args:    cobra.NoArgs,
		RunE:    listAudit(f),
	}
	command.Flags().String("action", "", "only events with this action, for example member.role_changed")
	command.Flags().Int("limit", 50, "how many events to show (at most 500)")
	command.AddCommand(newAuditVerifyCommand(f), newAuditExportCommand(f), newAuditPruneCommand(f))
	shared.MarkOwner(command)

	return command
}

func auditClient(command *cobra.Command, f *cli.Factory) (api.AuditClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}
	audit, ok := client.(api.AuditClient)
	if !ok {
		return nil, errors.New("API client does not support the audit trail")
	}

	return audit, nil
}

func listAudit(f *cli.Factory) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, _ []string) error {
		limit, err := command.Flags().GetInt("limit")
		if err != nil {
			return err
		}
		if limit < 1 || limit > auditPageSize {
			return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("--limit must be between 1 and %d", auditPageSize), "", "machinarchy audit --limit 100")
		}
		action, err := command.Flags().GetString("action")
		if err != nil {
			return err
		}
		client, err := auditClient(command, f)
		if err != nil {
			return err
		}
		events, err := client.ListAuditEvents(command.Context(), action, 0, limit)
		if err != nil {
			return fmt.Errorf("list audit events: %w", err)
		}

		rows := make([][]string, 0, len(events))
		ids := make([]string, 0, len(events))
		for _, e := range events {
			ids = append(ids, strconv.FormatInt(e.ID, 10))
			rows = append(rows, []string{strconv.FormatInt(e.ID, 10), e.OccurredAt.Local().Format("2006-01-02 15:04:05"),
				sanitize.Line(e.ActorUsername), sanitize.Line(e.Action), sanitize.Line(e.TargetType + " " + e.TargetID), sanitize.Line(e.Outcome)})
		}

		return shared.PrintList(command, f, events, ids, []string{"ID", "TIME", "ACTOR", "ACTION", "TARGET", "OUTCOME"}, rows)
	}
}

func newAuditVerifyCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "verify",
		Short: "Check the audit trail's hash chain",
		Long: "Recomputes every event's hash and link on the server. A valid result proves no earlier event was edited, removed\n" +
			"or reordered. It cannot see events removed from the end: keep the printed head hash somewhere outside the server\n" +
			"and compare it next time. With --anchors FILE (the JSON lines the server's anchor sink wrote, ADR-063) it also\n" +
			"checks that every anchored head is still in the trail, which does expose removed tail events. Exits non-zero\n" +
			"when the chain or an anchor check fails.",
		Example: "  machinarchy audit verify\n  machinarchy audit verify --anchors audit-anchors.jsonl",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := auditClient(command, f)
			if err != nil {
				return err
			}
			result, err := client.VerifyAudit(command.Context())
			if err != nil {
				return fmt.Errorf("verify audit trail: %w", err)
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				if err := printer.Document(result); err != nil {
					return err
				}
			} else {
				out := command.OutOrStdout()
				if result.Valid {
					_, _ = fmt.Fprintf(out, "Audit trail is intact: %d events.\nHead hash: %s\n", result.Events, sanitize.Line(result.HeadHash))
					if cp := result.Checkpoint; cp != nil {
						_, _ = fmt.Fprintf(out, "Older events were pruned: checked from the checkpoint at event %d (hash %s).\n", cp.LastEventID, sanitize.Line(cp.LastHash))
					}
				} else {
					_, _ = fmt.Fprintf(out, "Audit trail is BROKEN at event %d: %s\n", result.FirstInvalidID, sanitize.Line(result.Reason))
				}
			}
			if !result.Valid {
				return clierr.Detailed(clierr.ExitFailure, errors.New("the audit hash chain is broken"), "", "machinarchy audit export --output audit.jsonl")
			}
			anchorsPath, err := command.Flags().GetString("anchors")
			if err != nil {
				return err
			}
			if anchorsPath == "" {
				return nil
			}
			return verifyAnchors(command, client, result, anchorsPath)
		},
	}
	command.Flags().String("anchors", "", "also check the anchor records in this JSON-lines file against the trail")

	return command
}

// verifyAnchors checks the sink's anchor records against the server's trail.
func verifyAnchors(command *cobra.Command, client api.AuditClient, verification *api.AuditVerification, path string) error {
	file, err := os.Open(path) // #nosec G304 -- user-chosen input path
	if err != nil {
		return clierr.Detailed(clierr.ExitFailure, fmt.Errorf("cannot read %s: %w", sanitize.Line(path), err), "", "")
	}
	records, err := anchorcheck.Parse(file)
	_ = file.Close()
	if err != nil {
		return clierr.Detailed(clierr.ExitFailure, err, "", "")
	}
	workspace, lowest := 0, int64(0)
	for _, r := range records {
		if workspace != 0 && r.WorkspaceID != workspace {
			return clierr.Detailed(clierr.ExitUsage, errors.New("the anchor file holds more than one workspace"), "", "")
		}
		workspace = r.WorkspaceID
		if lowest == 0 || r.EventID < lowest {
			lowest = r.EventID
		}
	}
	if workspace == 0 {
		return clierr.Detailed(clierr.ExitFailure, errors.New("the anchor file holds no records"), "", "")
	}
	chain := anchorcheck.Chain{Hashes: map[int64]string{}}
	if cp := verification.Checkpoint; cp != nil {
		chain.CheckpointID, chain.CheckpointHash = cp.LastEventID, cp.LastHash
	}
	var before int64
	for done := false; !done; {
		events, err := client.ListAuditEvents(command.Context(), "", before, auditPageSize)
		if err != nil {
			return fmt.Errorf("list audit events: %w", err)
		}
		for _, e := range events {
			if chain.Head == 0 {
				chain.Head = e.ID
			}
			chain.Hashes[e.ID] = e.Hash
			before = e.ID
			if e.ID <= lowest {
				done = true
			}
		}
		if len(events) < auditPageSize {
			done = true
		}
	}
	result := anchorcheck.Verify(workspace, records, chain)
	out := command.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Anchors checked: %d (%d older than the prune checkpoint).\n", result.Checked, result.Covered)
	for _, problem := range result.Problems {
		_, _ = fmt.Fprintf(out, "ANCHOR PROBLEM: %s\n", sanitize.Line(problem))
	}
	if !result.OK() {
		return clierr.Detailed(clierr.ExitFailure, errors.New("the anchors do not match the audit trail"), "", "")
	}
	_, _ = fmt.Fprintln(out, "Every anchor matches the trail.")

	return nil
}

// auditSummary is the last line of an export.
type auditSummary struct {
	Events   int    `json:"events"`
	HeadID   int64  `json:"headId,omitempty"`
	HeadHash string `json:"headHash,omitempty"`
	OldestID int64  `json:"oldestId,omitempty"`
	// ChainLinked is true when every event's prevHash matched the event before
	// it; it is false when a link was broken and omitted when --action filtered
	// the events (a filtered export has gaps by design).
	ChainLinked *bool `json:"chainLinked,omitempty"`
	BrokenAtID  int64 `json:"brokenAtId,omitempty"`
	Truncated   bool  `json:"truncated"`
}

//nolint:gocognit // predates the limit; split when next reworked
func newAuditExportCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "export",
		Short: "Write the audit trail as JSON lines",
		Long: "Writes every event, newest first, one JSON object per line, then a final {\"summary\":...} line holding the head\n" +
			"hash (the newest event's hash) and whether the chain links held. Store the file and the head hash outside the\n" +
			"server. The export is bounded by --max (default 100000); a truncated export says so. --output refuses to\n" +
			"overwrite an existing file and creates it readable only by you.",
		Example: "  machinarchy audit export --output audit.jsonl\n  machinarchy audit export --action member.role_changed",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			maxEvents, err := command.Flags().GetInt("max")
			if err != nil {
				return err
			}
			if maxEvents < 1 {
				return clierr.Detailed(clierr.ExitUsage, errors.New("--max must be at least 1"), "", "machinarchy audit export --max 1000")
			}
			action, err := command.Flags().GetString("action")
			if err != nil {
				return err
			}
			path, err := command.Flags().GetString("output")
			if err != nil {
				return err
			}
			client, err := auditClient(command, f)
			if err != nil {
				return err
			}

			out := command.OutOrStdout()
			var file *os.File
			if path != "" {
				file, err = fsutil.CreatePrivate(path)
				if err != nil {
					return clierr.Detailed(clierr.ExitFailure, fmt.Errorf("cannot create %s: %w", sanitize.Line(path), err), "an existing file is never overwritten", "")
				}
				out = file
			}
			buffered := bufio.NewWriter(out)
			summary, exportErr := exportAudit(command, client, buffered, action, maxEvents)
			if exportErr == nil {
				exportErr = buffered.Flush()
			}
			if file != nil {
				if closeErr := file.Close(); exportErr == nil {
					exportErr = closeErr
				}
				if exportErr != nil {
					_ = os.Remove(path) // never leave a partial export that looks complete
				}
			}
			if exportErr != nil {
				return exportErr
			}
			if path != "" {
				_, _ = fmt.Fprintf(command.ErrOrStderr(), "Exported %d events to %s. Head hash: %s\n", summary.Events, sanitize.Line(path), sanitize.Line(summary.HeadHash))
			}
			if summary.ChainLinked != nil && !*summary.ChainLinked {
				return clierr.Detailed(clierr.ExitFailure, fmt.Errorf("the audit chain is broken at event %d", summary.BrokenAtID), "", "machinarchy audit verify")
			}

			return nil
		},
	}
	command.Flags().String("action", "", "only events with this action (the chain check is skipped)")
	command.Flags().String("output", "", "write to this new file instead of the terminal")
	if err := command.MarkFlagFilename("output"); err != nil {
		panic(err.Error()) // the flag was defined just above
	}
	command.Flags().Int("max", auditExportDefaultMax, "stop after this many events")

	return command
}

func exportAudit(command *cobra.Command, client api.AuditClient, out io.Writer, action string, maxEvents int) (auditSummary, error) {
	var summary auditSummary
	linked := action == ""
	var expectPrev string // the hash the next (older) event must have
	var before int64
	encoder := json.NewEncoder(out)

	for summary.Events < maxEvents {
		page := auditPageSize
		if remaining := maxEvents - summary.Events; remaining < page {
			page = remaining
		}
		events, err := client.ListAuditEvents(command.Context(), action, before, page)
		if err != nil {
			return summary, fmt.Errorf("list audit events: %w", err)
		}
		if len(events) == 0 {
			break
		}
		for _, e := range events {
			if before != 0 && e.ID >= before {
				return summary, fmt.Errorf("the server returned event %d out of order", e.ID)
			}
			if summary.Events == 0 {
				summary.HeadID, summary.HeadHash = e.ID, e.Hash
			} else if linked && e.Hash != expectPrev && summary.BrokenAtID == 0 {
				summary.BrokenAtID = e.ID
			}
			expectPrev = e.PrevHash
			summary.Events++
			summary.OldestID = e.ID
			before = e.ID
			if err := encoder.Encode(e); err != nil {
				return summary, err
			}
		}
		if len(events) < page {
			break
		}
	}
	if summary.Events >= maxEvents {
		// Truncated only when older events remain.
		more, err := client.ListAuditEvents(command.Context(), action, before, 1)
		if err != nil {
			return summary, fmt.Errorf("list audit events: %w", err)
		}
		summary.Truncated = len(more) > 0
	}
	if action == "" {
		ok := summary.BrokenAtID == 0
		summary.ChainLinked = &ok
	}

	return summary, encoder.Encode(map[string]auditSummary{"summary": summary})
}
