package account

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// copyCA copies a CA file to ca/NAME.pem next to the config file, 0600, and
// returns the path relative to the config directory.
func copyCA(store *profile.Store, name, source string) (string, error) {
	data, err := os.ReadFile(source) // #nosec G304 -- the CA file the person chose with --ca-file
	if err != nil {
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("read the CA file %q: %w", source, err), "", "Check the path.")
	}
	if !bytes.Contains(data, []byte("BEGIN CERTIFICATE")) {
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("the CA file %q holds no PEM certificate", source), "",
			"Give a PEM file with the certificate of your server's CA.")
	}

	relative := filepath.Join("ca", name+".pem")
	if err := fsutil.WriteAtomic(store.CAPath(relative), data, 0o700, 0o600); err != nil {
		return "", fmt.Errorf("save the CA file: %w", err)
	}

	return relative, nil
}
