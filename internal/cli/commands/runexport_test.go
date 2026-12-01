package commands_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func exportFixture() (*runFake, string) {
	fake := newRunFake(fleet("web", 2, 1)...)
	id := runID("9a8b7c6d", 1)
	fake.put(operation(id, "Succeeded", target("web-01", "Succeeded", exit(0), "ok\n", "")))

	return fake, id
}

func TestRunExportToFileIsPrivateAndPrettyJSON(t *testing.T) {
	fake, id := exportFixture()
	path := filepath.Join(t.TempDir(), "run.json")

	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--export", path)
	if got.code != 0 {
		t.Fatalf("exit = %d:\n%s\n%s", got.code, got.stdout, got.stderr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\n  \"operation\"") || !strings.Contains(string(data), id) {
		t.Fatalf("export file is not the indented document:\n%s", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("export file mode = %v, want 0600", info.Mode().Perm())
	}
	if !strings.Contains(got.stderr, "Saved run r-9a8b7c6d") || !strings.Contains(got.stderr, "keep it private") {
		t.Fatalf("stderr = %q", got.stderr)
	}
	if got.stdout != "" {
		t.Fatalf("stdout = %q, want nothing when writing a file", got.stdout)
	}
}

func TestRunExportRefusesToOverwriteUnlessForced(t *testing.T) {
	fake, _ := exportFixture()
	path := filepath.Join(t.TempDir(), "run.json")
	if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--export", path)
	if got.code == 0 || !strings.Contains(got.stderr, "--force") {
		t.Fatalf("overwrite: exit %d stderr %q", got.code, got.stderr)
	}
	if data, _ := os.ReadFile(path); string(data) != "precious" {
		t.Fatalf("existing file was changed: %q", data)
	}
	got = runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--export", path, "--force")
	if got.code != 0 {
		t.Fatalf("--force: exit %d stderr %q", got.code, got.stderr)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "exportedAt") {
		t.Fatalf("--force did not replace the file: %q", data)
	}
}

func TestRunExportToTerminalWritesOnlyTheDocument(t *testing.T) {
	fake, _ := exportFixture()
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--export", "-")
	if got.code != 0 || !strings.HasPrefix(got.stdout, "{\n") || got.stderr != "" {
		t.Fatalf("exit %d stdout %q stderr %q", got.code, got.stdout, got.stderr)
	}
}

func TestRunExportServerRefusalLeavesNoFile(t *testing.T) {
	fake, _ := exportFixture()
	fake.exportErr = &api.Error{Status: 409, Message: "operation has not finished"}
	path := filepath.Join(t.TempDir(), "run.json")
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--export", path)
	if got.code == 0 {
		t.Fatalf("a refused export exited 0:\n%s", got.stderr)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a file was created although the server refused")
	}
}

func TestRunExportUsageErrors(t *testing.T) {
	fake, _ := exportFixture()
	for name, args := range map[string][]string{
		"no run":        {"run", "--export", "x.json"},
		"with cancel":   {"run", "r-9a8b7c6d", "--export", "x.json", "--cancel"},
		"force alone":   {"run", "r-9a8b7c6d", "--force"},
		"empty name":    {"run", "r-9a8b7c6d", "--export", ""},
		"with host":     {"run", "r-9a8b7c6d", "--export", "x.json", "--host", "web-01"},
		"with --on run": {"run", "--on", "all", "--export", "x.json", "--", "uptime"},
	} {
		got := runCLI(t, fake, runCfg{}, args...)
		if got.code != clierr.ExitUsage {
			t.Errorf("%s: exit = %d, want %d\n%s", name, got.code, clierr.ExitUsage, got.stderr)
		}
	}
}
