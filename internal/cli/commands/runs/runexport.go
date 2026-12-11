package runs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// exportRun is `run ID --export FILE|-`: it saves a finished run with its
// stored output as indented JSON (ADR-066). The server audits each export and
// only lets people who may execute runs do it. A file is created readable only
// by the owner and an existing one is kept unless --force is given.
func exportRun(command *cobra.Command, f *cli.Factory, client api.Client, id string, o shared.RunOptions) error {
	path := o.ExportPath
	if path == "" {
		return clierr.Usagef("--export needs a file name, or - for the terminal")
	}
	short := shared.ShortRunID(id)
	raw, err := client.ExportOperation(command.Context(), id)
	if err != nil {
		return fmt.Errorf("export run %s: %w", short, err)
	}
	var document bytes.Buffer
	if err := json.Indent(&document, raw, "", "  "); err != nil {
		return fmt.Errorf("export run %s: the server sent a document that is not JSON: %w", short, err)
	}
	document.WriteByte('\n')

	if path == "-" {
		_, err := command.OutOrStdout().Write(document.Bytes())
		return err
	}
	if o.Force {
		if err := fsutil.WriteAtomic(path, document.Bytes(), 0o700, 0o600); err != nil {
			return clierr.Detailed(clierr.ExitFailure, fmt.Errorf("cannot write %s: %w", sanitize.Line(path), err), "", "")
		}
	} else if err := writeNewFile(path, document.Bytes()); err != nil {
		return err
	}
	shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("Saved run %s to %s (%d bytes). The file holds command output: keep it private.", short, sanitize.Line(path), document.Len()))

	return nil
}

// writeNewFile creates path with mode 0600 and refuses an existing file; a
// partial file is removed.
func writeNewFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // user-chosen output path
	if err != nil {
		hint := ""
		if errors.Is(err, os.ErrExist) {
			hint = "an existing file is kept; add --force to replace it"
		}
		return clierr.Detailed(clierr.ExitFailure, fmt.Errorf("cannot create %s: %w", sanitize.Line(path), err), hint, "")
	}
	_, writeErr := file.Write(data)
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(path)
		return fmt.Errorf("write %s: %w", sanitize.Line(path), writeErr)
	}

	return nil
}
