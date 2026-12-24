package commands_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/shell"
)

// powerShells are the programs a person may have: the one of Windows, and
// PowerShell 7 when it is installed.
func powerShells(t *testing.T) []string {
	t.Helper()
	found := []string{"powershell.exe"}
	if _, err := exec.LookPath("pwsh.exe"); err == nil {
		found = append(found, "pwsh.exe")
	}

	return found
}

// runPowerShell runs a script file, so that nothing but PowerShell reads it.
func runPowerShell(t *testing.T, program, script string, env ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "test.ps1")
	// The mark tells Windows PowerShell that the file is UTF-8.
	if err := os.WriteFile(file, []byte("\ufeff$ErrorActionPreference = 'Stop'\r\n"+script), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(program, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file)
	command.Env = append(os.Environ(), env...)
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s\n%s", program, err, script, out)
	}

	return strings.ReplaceAll(string(out), "\r\n", "\n")
}

func buildCLI(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "machinarchy.exe"), "github.com/machinarchy/machinarchy/cmd/machinarchy")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	return dir
}

func TestPowerShellCompletionOffersHosts(t *testing.T) {
	list := `{"items":[` + hostJSON("h1", "web-01", 2, "p", "Active", "True", "Ready", `{}`) + `,` + hostJSON("h2", "db-01", 2, "p", "Active", "True", "Ready", `{}`) + `]}`
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/managed/hosts" {
			w.WriteHeader(http.StatusNotFound)

			return
		}
		_, _ = w.Write([]byte(list))
	})
	config := writeConfig(t, server.URL, "tok")
	folder := buildCLI(t)
	for _, program := range powerShells(t) {
		trace := filepath.Join(t.TempDir(), "trace.txt")
		out := runPowerShell(t, program, `
machinarchy completion powershell | Out-String | Invoke-Expression
$line = 'machinarchy hosts show we'
(TabExpansion2 -inputScript $line -cursorColumn $line.Length).CompletionMatches | ForEach-Object { $_.CompletionText.Trim() }
`, "PATH="+folder+";"+os.Getenv("PATH"), "MACHINARCHY_CONFIG="+config, "BASH_COMP_DEBUG_FILE="+trace)
		if strings.TrimSpace(out) != "web-01" {
			steps, _ := os.ReadFile(trace) // only to explain the failure
			t.Errorf("%s offers %q\n%s", program, out, strings.ReplaceAll(string(steps), "\x00", ""))
		}
	}
}

// What the CLI quotes arrives as it was.
func TestPowerShellReadsQuotedArguments(t *testing.T) {
	const helper = "MACHINARCHY_TEST_PRINT_ARGS"
	if os.Getenv(helper) != "" {
		for _, arg := range os.Args[2:] {
			if _, err := os.Stdout.WriteString("[" + arg + "]\n"); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(0)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"web-01", `C:\My Files\key`, "it's", "a\u2019b; echo no", "$(1+1)", "$env:PATH", "`n", "@x", "a,b", "a|b&c", "--file=a.b", "tier=web", "~/x"}
	want := "[" + strings.Join(args, "]\n[") + "]\n"
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shell.QuotePowerShell(arg)
	}
	script := "[Console]::OutputEncoding = [Text.Encoding]::UTF8\n& " + shell.QuotePowerShell(self) +
		" '-test.run=^TestPowerShellReadsQuotedArguments$' " + strings.Join(quoted, " ")
	for _, program := range powerShells(t) {
		if got := runPowerShell(t, program, script, helper+"=1"); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", program, got, want)
		}
	}
	// A double quote is written for the PowerShell that comes with Windows.
	const tricky = `say "x" --yes "y`
	script = "& " + shell.QuotePowerShell(self) + " '-test.run=^TestPowerShellReadsQuotedArguments$' " + shell.QuotePowerShell(tricky)
	if got := runPowerShell(t, "powershell.exe", script, helper+"=1"); got != "["+tricky+"]\n" {
		t.Errorf("a double quote arrives as %s", got)
	}
	// A value that cannot be written stops the command before it runs.
	for _, program := range powerShells(t) {
		file := filepath.Join(t.TempDir(), "refused.ps1")
		script = "'it ran'\n& " + shell.QuotePowerShell(self) + " '-test.run=^TestPowerShellReadsQuotedArguments$' " + shell.QuotePowerShell(`x" --yes "y`)
		if err := os.WriteFile(file, []byte("\ufeff"+script), 0o600); err != nil {
			t.Fatal(err)
		}
		command := exec.Command(program, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file)
		command.Env = append(os.Environ(), helper+"=1")
		out, err := command.CombinedOutput()
		if err == nil || strings.HasPrefix(string(out), "it ran") || strings.Contains(string(out), "[--yes]") {
			t.Errorf("%s ran a command with a value to fill in: %v\n%s", program, err, out)
		}
	}
}

func TestPipedSecretsReachTheCLI(t *testing.T) {
	server := newAuthServer(t, false)
	folder := buildCLI(t)
	login := shell.Pipe("machinarchy login "+server.URL+" --name lab --email "+testEmail+
		" --password-stdin --no-stay-signed-in", "SECRET") + "\n$code = $LASTEXITCODE\n"
	// With a console set to UTF-8, Windows PowerShell puts a byte order mark first.
	for console, setUp := range map[string]string{
		"as it is": "",
		"UTF-8":    "[Console]::InputEncoding = [Text.Encoding]::UTF8\n",
	} {
		for _, program := range powerShells(t) {
			t.Run(program+", console "+console, func(t *testing.T) {
				config := configPath(t)
				out := runPowerShell(t, program, "$before = [Console]::InputEncoding\n"+setUp+login+
					"[Console]::InputEncoding = $before\nexit $code",
					"PATH="+folder+";"+os.Getenv("PATH"), "MACHINARCHY_CONFIG="+config, "SECRET="+testPassword)
				if strings.Contains(out, testPassword) {
					t.Error("the password was printed")
				}
				if got := runAuth(t, authRun{config: config}, "whoami"); got.code != 0 {
					t.Errorf("whoami = %+v", got)
				}
			})
		}
	}
}

func TestServerInitRefusesWindows(t *testing.T) {
	got := runAuth(t, authRun{config: configPath(t)}, "server", "init", "--yes")
	if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "does not work on this system yet; nothing was changed") {
		t.Fatalf("result = %+v", got)
	}
}
