package commands_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// installHome is an empty home folder, with the folders zsh searches; HOME in
// them stands for that folder.
func installHome(t *testing.T, shell string, fpath ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("bash, zsh and fish are not the shells of Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/"+shell)
	t.Setenv("FPATH", strings.ReplaceAll(strings.Join(fpath, ":"), "HOME", home))
	for _, name := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "ZDOTDIR"} {
		t.Setenv(name, "")
	}
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return home
}

// filesOf lists the files below a folder.
func filesOf(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, strings.TrimPrefix(path, dir+"/"))
		}

		return err
	}); err != nil {
		t.Fatal(err)
	}

	return strings.Join(files, " ")
}

func contains(t *testing.T, got result, code int, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if got.code != code || !strings.Contains(got.stdout+got.stderr, want) {
			t.Errorf("want code %d and %q, got %+v", code, want, got)
		}
	}
}

// C-08
func TestCompletionInstallDryRunForZsh(t *testing.T) {
	t.Run("a folder on fpath", func(t *testing.T) {
		home := installHome(t, "zsh", "/usr/share", "HOME/plugins/git", "HOME/open/completions", "HOME/mine/completions")
		for _, dir := range []string{"plugins/git", "open/completions", "mine/completions"} {
			if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil { // #nosec G301 -- as a shell needs it
				t.Fatal(err)
			}
		}
		if err := os.Chmod(filepath.Join(home, "open/completions"), 0o777); err != nil { // #nosec G302 -- anybody may write there, so it is not used
			t.Fatal(err)
		}
		got := execute(t, nil, "", "completion", "install", "--dry-run")
		contains(t, got, 0, "Shell: zsh\n", "This will write:   ~/mine/completions/_machinarchy\n", "It already does", "nothing was written")
		if strings.Contains(got.stdout, "Add th") || filesOf(t, home) != ".zshrc" {
			t.Errorf("files %q, output %+v", filesOf(t, home), got)
		}
	})
	t.Run("none", func(t *testing.T) {
		// The person owns the folder of Homebrew too, but it is not theirs alone.
		shared := filepath.Join(t.TempDir(), "site-functions")
		if err := os.Mkdir(shared, 0o755); err != nil { // #nosec G301 -- as a shell needs it
			t.Fatal(err)
		}
		home := installHome(t, "zsh", "/usr/share", "relative", shared, "HOME/link", "HOME/absent/completions")
		if err := os.Symlink(shared, filepath.Join(home, "link")); err != nil {
			t.Fatal(err)
		}
		got := execute(t, nil, "", "completion", "install", "--dry-run")
		contains(t, got, 0, "This will write:   ~/.zsh/completions/_machinarchy\n", "zsh must look in that folder; the lines",
			"Add these two lines to ~/.zshrc", "\n  fpath=(~/.zsh/completions $fpath)\n  autoload -Uz compinit && compinit\n")
		if filesOf(t, home) != ".zshrc link" || filesOf(t, shared) != "" {
			t.Errorf("a dry run wrote %q", filesOf(t, home))
		}
	})
}

// C-09
func TestCompletionInstallWritesOneFile(t *testing.T) {
	for _, c := range []struct{ shell, env, file, says string }{
		{"bash", "", ".local/share/bash-completion/completions/machinarchy", "bash-completion (version 2)"},
		{"bash", "XDG_DATA_HOME", "xdg/bash-completion/completions/machinarchy", "Installed"},
		{"fish", "", ".config/fish/completions/machinarchy.fish", "try:  machinarchy h<TAB>"},
		{"fish", "XDG_CONFIG_HOME", "xdg/fish/completions/machinarchy.fish", "Installed"},
		{"zsh", "", ".zsh/completions/_machinarchy", "Add these two lines"},
	} {
		t.Run(c.shell+c.env, func(t *testing.T) {
			home := installHome(t, c.shell)
			if c.env != "" {
				t.Setenv(c.env, filepath.Join(home, "xdg"))
			}
			contains(t, execute(t, nil, "", "completion", "install", "--yes"), 0, c.says)
			if files := strings.Fields(filesOf(t, home)); len(files) != 2 || !strings.Contains(strings.Join(files, " "), c.file) {
				t.Fatalf("files = %v", files)
			}
			info, err := os.Stat(filepath.Join(home, c.file))
			if err != nil || info.Mode().Perm() != 0o644 {
				t.Fatalf("mode = %v, %v", info, err)
			}
			want := execute(t, nil, "", "completion", c.shell).stdout
			if data, err := os.ReadFile(filepath.Join(home, c.file)); err != nil || string(data) != want { // #nosec G304 -- test path
				t.Errorf("the file is not the script of `completion %s`: %v", c.shell, err)
			}
			if rc, err := os.ReadFile(filepath.Join(home, ".zshrc")); err != nil || string(rc) != "# mine\n" { // #nosec G304 -- test path
				t.Errorf(".zshrc = %q, %v", rc, err)
			}
			// A second time there is nothing to ask.
			contains(t, execute(t, nil, "", "completion", "install"), 0, "up to date")
		})
	}
}

func TestCompletionInstallAsksAndRefuses(t *testing.T) {
	home := installHome(t, "bash")
	contains(t, execute(t, nil, "", "completion", "install"), clierr.ExitUsage, "This will write:", "--yes")
	contains(t, runAuth(t, authRun{terminal: true, stdin: "\n"}, "completion", "install").result, clierr.ExitFailure, "Install? [y/N]", "nothing was changed")
	contains(t, execute(t, nil, "", "completion", "install", "--shell", "tcsh"), clierr.ExitUsage, "bash, zsh and fish")
	contains(t, execute(t, nil, "", "completion", "install", "--shell", "powershell"), clierr.ExitUsage, "machinarchy completion powershell --help")
	contains(t, execute(t, nil, "", "completion", "instal"), clierr.ExitUsage, "machinarchy completion install")
	contains(t, execute(t, nil, "", "completion", "tcsh"), clierr.ExitUsage, "unknown command")
	t.Setenv("SHELL", "")
	contains(t, execute(t, nil, "", "completion", "install"), clierr.ExitUsage, "--shell")
	if filesOf(t, home) != ".zshrc" {
		t.Errorf("a refused install wrote %q", filesOf(t, home))
	}

	// A folder that cannot be written.
	if err := os.WriteFile(filepath.Join(home, ".local"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	contains(t, execute(t, nil, "", "completion", "install", "--shell", "bash", "--yes"), clierr.ExitFailure, "machinarchy completion bash > FILE")
}
