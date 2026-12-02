package collector

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The command runs the way sshd runs it, with the system sh and, where
// installed, dash.
func TestCommandCollectsFactsFromARealShell(t *testing.T) {
	t.Parallel()
	shells := []string{"/bin/sh"}
	if path, err := exec.LookPath("dash"); err == nil {
		shells = append(shells, path)
	}
	for _, shell := range shells {
		reply, err := exec.Command(shell, "-c", Command()).Output()
		if err != nil {
			t.Fatalf("%s: %v", shell, err)
		}
		facts, err := Parse(string(reply), time.Now())
		if err != nil {
			t.Fatalf("%s: %v: %q", shell, err, reply)
		}
		if facts.OS.Platform != runtime.GOOS || facts.Architecture != runtime.GOARCH || facts.LogicalCPUs < 1 || facts.OS.Kernel == "" {
			t.Fatalf("%s: facts = %+v", shell, facts)
		}
	}
}

func TestParse(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	const good = "Welcome!\n@@MF1 os Linux\n@@MF1 kernel 6.12.1\n@@MF1 arch x86_64\n@@MF1 cpus 8\n" +
		"@@MF1 name \"Debian GNU/Linux 13\"\n@@MF1 version '13'\n@@MF1 extra ignored\n@@MF1 end ok\n"
	facts, err := Parse(good, now)
	if err != nil {
		t.Fatal(err)
	}
	if facts.OS.Platform != "linux" || facts.OS.Name != "Debian GNU/Linux 13" || facts.OS.Version != "13" ||
		facts.OS.Kernel != "6.12.1" || facts.Architecture != "amd64" || facts.LogicalCPUs != 8 || !facts.CollectedAt.Equal(now) {
		t.Fatalf("facts = %+v", facts)
	}
	long, err := Parse(strings.Replace(good, "'13'", strings.Repeat("é", 100), 1), now)
	if err != nil || len(long.OS.Version) != 64 {
		t.Fatalf("long version = %d bytes, %v", len(long.OS.Version), err)
	}
	other, err := Parse(strings.Replace(good, "x86_64", "riscv64", 1), now)
	if err != nil || other.Architecture != "riscv64" {
		t.Fatalf("unmapped architecture = %q, %v", other.Architecture, err)
	}
	for name, reply := range map[string]string{
		"empty":       "",
		"cut off":     strings.Replace(good, "@@MF1 end ok\n", "", 1),
		"no os":       strings.Replace(good, "os Linux", "os ", 1),
		"no arch":     strings.Replace(good, "@@MF1 arch x86_64\n", "", 1),
		"bad cpus":    strings.Replace(good, "cpus 8", "cpus many", 1),
		"zero cpus":   strings.Replace(good, "cpus 8", "cpus 0", 1),
		"repeated":    good + "@@MF1 os Plan9\n",
		"control":     strings.Replace(good, "6.12.1", "6.12\x1b[2J", 1),
		"not utf-8":   strings.Replace(good, "6.12.1", "\xff", 1),
		"too large":   good + strings.Repeat("x", maxReply),
		"other shell": "sh: not found\n",
	} {
		if _, err := Parse(reply, now); !errors.Is(err, ErrReply) {
			t.Errorf("%s: err = %v, want ErrReply", name, err)
		}
	}
}
