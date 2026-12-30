package hosts

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// The account of the access entry may be there already and belong to somebody
// who is not root, who can put a link where root would write. So everything in
// its home is done as that account.
//
// The script runs here with stand-ins for the system's commands. Root's view
// of the home and the account's are two directories: whatever lands in the
// first was done as root.
func TestJoinScriptDoesNothingAsRootInTheHomeOfTheLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script is for POSIX systems")
	}
	dir := t.TempDir()
	bin, asRoot, asLogin, calls := filepath.Join(dir, "bin"), filepath.Join(dir, "root-view"), filepath.Join(dir, "login-view"), filepath.Join(dir, "calls")
	for _, path := range []string{bin, asRoot, asLogin} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"id":         `case "$1" in -u) echo 0 ;; -gn) echo staff ;; esac`,
		"awk":        `for last; do :; done; if [ "$last" = /etc/passwd ]; then echo "$ROOT_HOME"; else exec /usr/bin/awk "$@"; fi`,
		"su":         `echo su >>"$CALLS"; while [ "$1" != -c ]; do shift; done; HOME="$LOGIN_HOME" exec sh -c "$2"`,
		"chown":      `echo chown >>"$CALLS"`,
		"useradd":    `exit 1`,
		"sshd":       `exit 0`,
		"ssh-keygen": `exit 0`,
		"systemctl":  `exit 0`,
		"curl":       `printf 201`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // a stand-in has to run
			t.Fatal(err)
		}
	}
	const key = "ssh-ed25519 AAAAKEY deploy's key"
	script, err := renderJoinScript("https://machinarchy.example.com", &api.IssuedJoinToken{
		JoinToken: api.JoinToken{Name: "web"}, Token: "maj_x", Username: "deploy", PublicKey: key})
	if err != nil {
		t.Fatal(err)
	}
	run := func() string {
		command := exec.Command("sh", "-c", script) //nolint:gosec // the script under test
		command.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "ROOT_HOME=" + asRoot, "LOGIN_HOME=" + asLogin, "CALLS=" + calls}
		// It ends early on a machine without SSH host keys, after the part
		// that is looked at here.
		out, _ := command.CombinedOutput()

		return string(out)
	}
	// The last line of a file that is there has no newline.
	if err := os.Mkdir(filepath.Join(asLogin, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	authorized := filepath.Join(asLogin, ".ssh", "authorized_keys")
	if err := os.WriteFile(authorized, []byte("ssh-ed25519 OTHER"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := run()
	run()

	if entries, err := os.ReadDir(asRoot); err != nil || len(entries) != 0 {
		t.Fatalf("root wrote into the home itself: %v %v\n%s", entries, err, out)
	}
	written, err := os.ReadFile(authorized) //nolint:gosec // a file of this test
	if err != nil || string(written) != "ssh-ed25519 OTHER\n"+key+"\n" {
		t.Fatalf("authorized_keys = %q, %v\n%s", written, err, out)
	}
	if info, err := os.Stat(authorized); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	log, err := os.ReadFile(calls) //nolint:gosec // a file of this test
	if err != nil || strings.Contains(string(log), "chown") {
		t.Errorf("calls = %q, %v: root has no file to hand over", log, err)
	}
}

// The script waits for an answer that can change, and stops at any other.
func TestJoinScriptStopsAtAnAnswerThatWillNotChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script is for POSIX systems")
	}
	for status, want := range map[string]int{"201": 1, "400": 1, "401": 1, "403": 1, "409": 30, "429": 30, "503": 30} {
		dir := t.TempDir()
		bin, calls := filepath.Join(dir, "bin"), filepath.Join(dir, "calls")
		if err := os.Mkdir(bin, 0o700); err != nil {
			t.Fatal(err)
		}
		hostKeyFile := filepath.Join(dir, "ssh_host_ed25519_key.pub")
		if err := os.WriteFile(hostKeyFile, []byte("ssh-ed25519 AAAAHOST root@server\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{
			"id": `echo 0`, "su": `exit 0`, "useradd": `exit 0`, "sshd": `exit 0`, "ssh-keygen": `exit 0`, "systemctl": `exit 0`,
			"sleep": `exit 0`, "curl": `echo x >>"$CALLS"; printf ` + status,
		} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // a stand-in has to run
				t.Fatal(err)
			}
		}
		script, err := renderJoinScript("https://machinarchy.example.com", &api.IssuedJoinToken{
			JoinToken: api.JoinToken{Name: "web"}, Token: "maj_x", Username: "deploy", PublicKey: "ssh-ed25519 AAAAKEY"})
		if err != nil {
			t.Fatal(err)
		}
		script = strings.Replace(script, "/etc/ssh/ssh_host_*_key.pub", hostKeyFile, 1)
		command := exec.Command("sh", "-c", script) //nolint:gosec // the script under test
		command.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "CALLS=" + calls}
		out, err := command.CombinedOutput()
		if (err == nil) != (status == "201") {
			t.Errorf("%s: %v\n%s", status, err, out)
		}
		log, err := os.ReadFile(calls) //nolint:gosec // a file of this test
		if got := strings.Count(string(log), "x"); err != nil || got != want {
			t.Errorf("%s: asked %d times, want %d: %v\n%s", status, got, want, err, out)
		}
	}
}
