//go:build !windows

package commands_test

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// installBlock is the text between the first start after heading, and end.
func installBlock(t *testing.T, file, heading, start, end string) string {
	t.Helper()
	page, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(page), heading)
	_, rest, _ = strings.Cut(rest, start)
	block, _, found := strings.Cut(rest, end)
	if !found {
		t.Fatalf("%s has no install block", file)
	}

	return strings.TrimSpace(html.UnescapeString(block))
}

// The block for macOS and Linux of "Install and start" and of the website, run
// with stand-ins for curl and sudo: it installs the right file and no other, and
// saves nothing where another account could exchange it before sudo reads it.
func TestShellInstallSteps(t *testing.T) {
	if _, err := exec.LookPath("shasum"); err != nil {
		t.Skip("needs shasum")
	}
	block := installBlock(t, "../../../docs/user/install-and-start.md", "### macOS and Linux", "```sh\n", "```")
	if site := installBlock(t, "../../../site/index.html", "Commands that install the CLI", "<code>", "</code>"); site != block {
		t.Errorf("the website has another block:\n%s\nthan the page:\n%s", site, block)
	}

	const program = "the program\n"
	sum := sha256.Sum256([]byte(program))
	stand := t.TempDir()
	for name, script := range map[string]string{
		"curl": "#!/bin/sh\nfor url; do :; done\nname=${url##*/}\n" +
			"if [ \"$name\" = checksums.txt ]; then ls machinarchy-* | sed \"s/^/$SUM  /\" >\"$name\"; else echo 'the program' >\"$name\"; fi\n",
		"sudo": "#!/bin/sh\n[ \"$1\" = install ] || exit 0\nls -ld . | cut -c1-10 >\"$OUT/mode\"\ncp \"$4\" \"$OUT/installed\"\n",
	} {
		if err := os.WriteFile(filepath.Join(stand, name), []byte(script), 0o700); err != nil { //nolint:gosec // it has to run
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		sum       string
		installed bool
	}{
		"right":          {hex.EncodeToString(sum[:]), true},
		"wrong checksum": {strings.Repeat("0", 64), false},
	} {
		t.Run(name, func(t *testing.T) {
			here, temporary, out := t.TempDir(), t.TempDir(), t.TempDir()
			run := exec.CommandContext(t.Context(), "sh", "-c", block)
			run.Dir = here
			run.Env = append(os.Environ(), "PATH="+stand+":"+os.Getenv("PATH"), "TMPDIR="+temporary, "SUM="+tc.sum, "OUT="+out)
			text, err := run.CombinedOutput()
			if (err == nil) != tc.installed {
				t.Errorf("run = %v:\n%s", err, text)
			}
			got, _ := os.ReadFile(filepath.Join(out, "installed"))
			if (string(got) == program) != tc.installed {
				t.Errorf("installed %q", got)
			}
			if mode, _ := os.ReadFile(filepath.Join(out, "mode")); tc.installed && string(mode) != "drwx------\n" {
				t.Errorf("the folder of the file is %q", mode)
			}
			for _, folder := range []string{here, temporary} {
				if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
					t.Errorf("left behind: %v, %v", left, err)
				}
			}
		})
	}
}
