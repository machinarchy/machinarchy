// Package executortest gives tests an executor release their hosts can run.
// The real executor refuses anything but Linux, so test hosts (sshtest runs
// commands on this machine) get a stand-in that speaks the same protocol.
//
// It is test support code: import it only from _test.go files.
package executortest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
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

// installerPlaces is what a server fills in, as the real installer has it.
const installerPlaces = `readonly SERVER_BASE="@SERVER_BASE@"
readonly SERVER_SUMS="@SERVER_SUMS@"
readonly SERVER_AGENT_URL="@SERVER_AGENT_URL@"
readonly SERVER_KEYS="@SERVER_KEYS@"
`

// Pack writes a release of version into dir as the agent repository publishes
// it, with program for both platforms, and returns its checksum list.
func Pack(dir, version string, program []byte) (checksums string, err error) {
	write := func(name string, data []byte) error {
		checksums += fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
		return os.WriteFile(filepath.Join(dir, name), data, 0o600)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		name := "machinarchy-agent_v" + version + "_linux_" + arch
		archive, err := Archive(name, program)
		if err != nil {
			return "", err
		}
		if err := write(name+".tar.gz", archive); err != nil {
			return "", err
		}
		// The program is listed too, and lies in the archive only.
		checksums += fmt.Sprintf("%x  %s\n", sha256.Sum256(program), name)
	}
	return checksums, write("install.sh", []byte("#!/usr/bin/env bash\nreadonly DEFAULT_VERSION=\"v"+version+"\"\n"+installerPlaces))
}

// Archive packs program as a release does: in a folder called name, with other
// files before and after it. The last one does not fit into a pipe, so a host
// that stops reading at the end of the program is noticed.
func Archive(name string, program []byte) ([]byte, error) {
	filler := make([]byte, 256<<10)
	if _, err := rand.Read(filler); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipped)
	err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o755})
	for _, file := range []struct {
		name string
		data []byte
	}{{"INSTALL.md", []byte("read me\n")}, {"machinarchy-agent", program}, {"NOTICE", filler}} {
		err = errors.Join(err, archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name + "/" + file.name, Mode: 0o755, Size: int64(len(file.data))}))
		_, writeErr := archive.Write(file.data)
		err = errors.Join(err, writeErr)
	}
	err = errors.Join(err, archive.Close(), zipped.Close())
	return out.Bytes(), err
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
	if checksums, err = Pack(dir, Version, data); err != nil {
		return "", "", err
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
