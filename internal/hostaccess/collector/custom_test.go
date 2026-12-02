package collector

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// collect runs the real script over dir, trusting the test's own user in
// place of root.
func collect(t *testing.T, shell, dir string, uid int) (map[string]string, bool) {
	t.Helper()
	modified := strings.Replace(script, "custom_dir=/etc/machinarchy/facts.d", "custom_dir='"+dir+"'", 1)
	modified = strings.Replace(modified, "custom_uid=0", "custom_uid="+strconv.Itoa(uid), 1)
	if strings.Count(modified, dir) != 1 {
		t.Fatal("the script no longer sets custom_dir as expected")
	}
	reply, err := exec.Command(shell, "-c", modified).Output()
	if err != nil {
		t.Fatalf("%s: %v", shell, err)
	}
	facts, err := Parse(string(reply), time.Now())
	if err != nil {
		t.Fatalf("%s: %v: %q", shell, err, reply)
	}
	return facts.Custom, facts.CustomTruncated
}

func shells() []string {
	found := []string{"/bin/sh"}
	if path, err := exec.LookPath("dash"); err == nil {
		found = append(found, path)
	}
	return found
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func factsDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "facts.d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestScriptReadsCustomFactsAsData(t *testing.T) {
	t.Parallel()
	dir := factsDir(t)
	marker := filepath.Join(t.TempDir(), "ran")
	write(t, filepath.Join(dir, "10-base.facts"),
		"# comment\n\n  role = web \r\nrack=r1\nrun=$(touch "+marker+")\ntick=`touch "+marker+"`\nsplat=*\nslash=a\\nb\n", 0o644)
	write(t, filepath.Join(dir, "20-over.facts"), "rack=r2\nlast=no-newline", 0o644)
	write(t, filepath.Join(dir, "ignored.txt"), "txt=1\n", 0o644)
	want := map[string]string{"role": "web", "rack": "r2", "run": "$(touch " + marker + ")", "tick": "`touch " + marker + "`",
		"splat": "*", "slash": `a\nb`, "last": "no-newline"}
	for _, shell := range shells() {
		got, truncated := collect(t, shell, dir, os.Getuid())
		if !maps.Equal(got, want) || truncated {
			t.Fatalf("%s: custom = %q, truncated %v", shell, got, truncated)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a fact file was executed")
	}
}

func TestScriptLeavesOutUntrustedAndOversizeInput(t *testing.T) {
	t.Parallel()
	dir := factsDir(t)
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, outside, "linked=1\n", 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "link.facts")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.facts"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.facts"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "group.facts"), "group=1\n", 0o664)
	write(t, filepath.Join(dir, "other.facts"), "other=1\n", 0o646)
	write(t, filepath.Join(dir, "big.facts"), "big=1\n"+strings.Repeat("#", 9000), 0o644)
	write(t, filepath.Join(dir, "good.facts"), "good=1\nnul=a\x00b\nBad=1\nempty=\nnoequals\nlong="+strings.Repeat("v", 500)+
		"\nutf=\xff\nesc=\x1b[31m\n", 0o644)
	for _, shell := range shells() {
		got, truncated := collect(t, shell, dir, os.Getuid())
		if !maps.Equal(got, map[string]string{"good": "1"}) || !truncated {
			t.Fatalf("%s: custom = %q, truncated %v", shell, got, truncated)
		}
	}
}

func TestScriptRefusesAnUntrustedDirectory(t *testing.T) {
	t.Parallel()
	dir := factsDir(t)
	write(t, filepath.Join(dir, "a.facts"), "a=1\n", 0o644)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, shell := range shells() {
		for name, got := range map[string]func() (map[string]string, bool){
			"owner":   func() (map[string]string, bool) { return collect(t, shell, dir, os.Getuid()+1) },
			"symlink": func() (map[string]string, bool) { return collect(t, shell, link, os.Getuid()) },
		} {
			if custom, truncated := got(); len(custom) != 0 || !truncated {
				t.Errorf("%s %s: custom = %q, truncated %v", shell, name, custom, truncated)
			}
		}
		if custom, truncated := collect(t, shell, dir+"-missing", os.Getuid()); len(custom) != 0 || truncated {
			t.Errorf("%s missing: custom = %q, truncated %v", shell, custom, truncated)
		}
	}
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if custom, truncated := collect(t, "/bin/sh", dir, os.Getuid()); len(custom) != 0 || !truncated {
		t.Errorf("writable directory: custom = %q, truncated %v", custom, truncated)
	}
}

func TestScriptBoundsFilesFactsAndReply(t *testing.T) {
	t.Parallel()
	dir := factsDir(t)
	for i := range 20 {
		write(t, filepath.Join(dir, fmt.Sprintf("%02d.facts", i)), fmt.Sprintf("f%02d=1\n", i), 0o644)
	}
	if got, truncated := collect(t, "/bin/sh", dir, os.Getuid()); len(got) != 16 || got["f15"] != "1" || !truncated {
		t.Fatalf("files: custom = %q, truncated %v", got, truncated)
	}

	// Far more text than the reply may carry: the reply stays usable.
	full := factsDir(t)
	for i := range 16 {
		var b strings.Builder
		for j := range 60 {
			fmt.Fprintf(&b, "k%02d-%02d=%s\n", i, j, strings.Repeat("<", 120))
		}
		write(t, filepath.Join(full, fmt.Sprintf("%02d.facts", i)), b.String(), 0o644)
	}
	got, truncated := collect(t, "/bin/sh", full, os.Getuid())
	// "<" is six bytes in JSON, so the output bound drops more than the count.
	if len(got) == 0 || len(got) > 32 || got["k00-00"] == "" || !truncated {
		t.Fatalf("flood: %d custom, truncated %v", len(got), truncated)
	}
}
