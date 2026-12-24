package commands_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/shell"
)

// The PowerShell block of "Install and start", run as a person would paste it,
// but with another server: it installs the right file and no other.
func TestPowerShellInstallSteps(t *testing.T) {
	page, err := os.ReadFile("../../../docs/user/install-and-start.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(page), "### Windows")
	_, rest, _ = strings.Cut(rest, "```powershell\n")
	block, _, _ := strings.Cut(rest, "```")
	const address = "https://github.com/machinarchy/machinarchy/releases/latest/download"
	if strings.Count(block, address) != 1 || !strings.Contains(block, "Get-FileHash") {
		t.Fatalf("the block of the page changed:\n%s", block)
	}

	const program = "the program"
	sum := sha256.Sum256([]byte(program))
	right := hex.EncodeToString(sum[:])
	for name, tc := range map[string]struct {
		line      string // with NAME for the file
		installed bool
	}{
		"right":          {right + "  NAME\n", true},
		"wrong checksum": {strings.Repeat("0", 64) + "  NAME\n", false},
		"not listed":     {right + "  machinarchy-linux-amd64\n", false},
		"another name":   {right + "  NAME.old\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			asked := ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if file := path.Base(r.URL.Path); file != "checksums.txt" {
					asked = file
					_, _ = w.Write([]byte(program))

					return
				}
				_, _ = w.Write([]byte(strings.ReplaceAll(tc.line, "NAME", asked)))
			}))
			defer server.Close()

			for _, shellProgram := range powerShells(t) {
				local := t.TempDir()
				// A failing line of a pasted block does not stop the next one.
				script := "$ErrorActionPreference = 'Continue'\nSet-Location " + shell.QuotePowerShell(t.TempDir()) + "\n" +
					strings.ReplaceAll(block, address, server.URL) + "\nexit 0"
				out := runPowerShell(t, shellProgram, script, "LOCALAPPDATA="+local)
				data, err := os.ReadFile(filepath.Join(local, "Programs", "machinarchy", "machinarchy.exe"))
				if installed := err == nil && string(data) == program; installed != tc.installed {
					t.Errorf("%s: installed = %t (%v)\n%s", shellProgram, installed, err, out)
				}
				if strings.Contains(out, asked+": OK") != tc.installed || strings.Contains(out, "FAILED") == tc.installed {
					t.Errorf("%s says %q", shellProgram, out)
				}
			}
		})
	}
}
