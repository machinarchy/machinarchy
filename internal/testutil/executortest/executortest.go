// Package executortest gives tests an executor release their hosts can run.
// The real executor refuses anything but Linux, so test hosts (sshtest runs
// commands on this machine) get a stand-in that speaks the same protocol.
//
// It is test support code: import it only from _test.go files.
package executortest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
)

// Version is the stand-in's release version.
const Version = "0.3.0"

const fakePackage = "github.com/machinarchy/machinarchy/internal/testutil/executortest/fakeexecutor"

var built struct {
	sync.Once
	dir, checksums string
	err            error
}

// Dir builds the stand-in once per test process and returns a release
// directory (as MACHINARCHY_EXECUTOR_DIR) and its checksum list. It also makes
// this machine's shell look like a supported Linux host to hosts started by
// this process.
func Dir(t testing.TB) (dir, checksums string) {
	t.Helper()
	built.Do(func() { built.dir, built.checksums, built.err = build() })
	if built.err != nil {
		t.Fatalf("build the stand-in executor: %v", built.err)
	}
	return built.dir, built.checksums
}

// Release is Dir, loaded.
func Release(t testing.TB) *executor.Release {
	t.Helper()
	release, err := executor.LoadPinned(Dir(t))
	if err != nil {
		t.Fatal(err)
	}
	return release
}

// Signer returns a fresh controller signing key.
func Signer(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// build leaves its directory behind for the operating system to clean up: it
// is shared by every test of the process.
func build() (dir, checksums string, err error) {
	dir, err = os.MkdirTemp("", "mh-executor")
	if err != nil {
		return "", "", err
	}
	binary := filepath.Join(dir, "fake")
	command := exec.Command("go", "build", "-ldflags=-s -w", "-o", binary, fakePackage) // #nosec G204 -- fixed test arguments
	if out, err := command.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("%w: %s", err, out)
	}
	data, err := os.ReadFile(binary) // #nosec G304 -- the file just built
	if err != nil {
		return "", "", err
	}
	for _, arch := range []string{"amd64", "arm64"} {
		name := "machinarchy-agent_v" + Version + "_linux_" + arch
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil { // #nosec G703 -- fixed names in a new directory
			return "", "", err
		}
		checksums += fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	}
	if runtime.GOOS != "linux" {
		bin := filepath.Join(dir, "bin")
		if err := os.Mkdir(bin, 0o700); err != nil {
			return "", "", err
		}
		uname := "#!/bin/sh\ncase $1 in -s) echo Linux ;; -m) echo x86_64 ;; esac\n"
		if err := os.WriteFile(filepath.Join(bin, "uname"), []byte(uname), 0o700); err != nil { // #nosec G306 -- a test script
			return "", "", err
		}
		// /sbin holds sha256sum on macOS.
		if err := os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH")+string(os.PathListSeparator)+"/sbin"); err != nil {
			return "", "", err
		}
	}
	return dir, checksums, nil
}
