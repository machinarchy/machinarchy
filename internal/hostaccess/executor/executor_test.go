package executor_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// The "host" is this machine: the scripts run in a real shell over a real SSH
// session, with a faked uname so that it looks like a Linux host.

type password struct{}

func (password) Resolve(context.Context, secrets.ResolutionRequest) ([]byte, error) {
	return []byte("pw"), nil
}

type records struct {
	mu   sync.Mutex
	last *resource.HostExecutor
	err  error
}

func (r *records) SaveHostExecutor(_ context.Context, record resource.HostExecutor) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return false, r.err
	}
	changed := r.last == nil || r.last.State != record.State || r.last.Version != record.Version
	r.last = &record
	return changed, record.Validate()
}

func (r *records) GetHostExecutor(context.Context, domain.WorkspaceID, resource.ID) (*resource.HostExecutor, error) {
	return r.last, nil
}

// corrupting uploads another program.
type corrupting struct {
	executor.Runner
	program []byte
}

func (c corrupting) RunExecutor(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, command string, stdin io.Reader) (string, error) {
	if stdin != nil {
		upload, err := executortest.Archive("machinarchy-agent_v1.0.0_linux_amd64", c.program)
		if err != nil {
			return "", err
		}
		stdin = bytes.NewReader(upload)
	}
	return c.Runner.RunExecutor(ctx, host, profile, operationID, command, stdin)
}

type env struct {
	t         *testing.T
	home      string
	server    *sshtest.Server
	connector *hostaccess.SSHConnector
	host      *resource.Host
	profile   *resource.AccessProfileRevision
	records   *records
}

func newEnv(t *testing.T, platform string) *env {
	t.Helper()
	bin := t.TempDir()
	system, machine, _ := strings.Cut(platform, "/")
	uname := fmt.Sprintf("#!/bin/sh\ncase $1 in -s) echo %s ;; -m) echo %s ;; esac\n", system, machine)
	if err := os.WriteFile(filepath.Join(bin, "uname"), []byte(uname), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH")+":/sbin")
	home := t.TempDir()
	server := sshtest.Start(t, sshtest.Options{Password: "pw", ExecStreams: sshtest.ShellExec("", home)})
	connector, err := hostaccess.NewSSHConnector(password{}, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}},
		4, 30*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	profileID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(1, 0, "managed", nil, resource.HostSpec{AccessProfileID: profileID,
		AccessTarget: resource.HostAccessTarget{Endpoint: server.Addr(), Trust: []string{server.Fingerprint}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	profile := &resource.AccessProfileRevision{ProfileID: profileID, WorkspaceID: 1, Revision: 1,
		Spec: resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy", Authentication: resource.AuthenticationPassword,
			Credential: resource.SecretReference{ID: "secret-id", Version: 1}, Enabled: true}}
	return &env{t: t, home: home, server: server, connector: connector, host: host, profile: profile, records: &records{}}
}

// fakeBuild is a script standing in for the agent binary.
func fakeBuild(version, body string) []byte {
	if body == "" {
		body = fmt.Sprintf("echo 'machinarchy-agent %s (commit c, built b, protocol v1)'", version)
	}
	return []byte("#!/bin/sh\n# " + version + "\n" + body + "\n")
}

// release writes builds of version and returns their directory and checksums.
func release(t *testing.T, version string, build []byte) (dir, checksums string) {
	t.Helper()
	dir = t.TempDir()
	checksums, err := executortest.Pack(dir, version, build)
	if err != nil {
		t.Fatal(err)
	}
	return dir, checksums
}

func (e *env) installer(version string, build []byte, runner executor.Runner) *executor.Installer {
	e.t.Helper()
	loaded, err := executor.LoadPinned(release(e.t, version, build))
	if err != nil {
		e.t.Fatal(err)
	}
	if runner == nil {
		runner = e.connector
	}
	installer, err := executor.NewInstaller(loaded, runner, e.records, executortest.Signer(e.t))
	if err != nil {
		e.t.Fatal(err)
	}
	return installer
}

func (e *env) ensure(installer *executor.Installer) (bool, error) {
	return installer.Ensure(context.Background(), e.host, e.profile, "op-1")
}

func (e *env) dir() string { return filepath.Join(e.home, ".local/state/machinarchy/executor") }

func (e *env) files() []string {
	e.t.Helper()
	entries, err := os.ReadDir(e.dir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func installedName(version string, build []byte) string {
	return fmt.Sprintf("machinarchy-agent-%s-%x", version, sha256.Sum256(build))
}

func TestEnsureInstallsOnceAndReplacesATamperedFile(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	build := fakeBuild("1.0.0", "")
	installer := e.installer("1.0.0", build, nil)
	changed, err := e.ensure(installer)
	if err != nil || !changed {
		t.Fatalf("first Ensure = %v, %v", changed, err)
	}
	path := filepath.Join(e.dir(), installedName("1.0.0", build))
	for name, want := range map[string]os.FileMode{e.dir(): 0o700, path: 0o700} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", name, info, err)
		}
	}
	if got := e.records.last; got.State != resource.ExecutorInstalled || got.Version != "1.0.0" || got.Protocol != 1 {
		t.Fatalf("record = %+v", got)
	}
	before := e.server.Execs()
	if changed, err := e.ensure(installer); err != nil || changed || e.server.Execs() != before+1 {
		t.Fatalf("second Ensure = %v, %v, %d sessions", changed, err, e.server.Execs()-before)
	}

	marker := filepath.Join(e.home, "tampered-ran")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ensure(installer); !errors.Is(err, executor.ErrChecksumMismatch) {
		t.Fatalf("tampered Ensure = %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the tampered file was run")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, build) {
		t.Fatalf("file was not replaced: %v", err)
	}
}

// A record the database did not take can be tried again; a changed file on the
// Host is reported all the same, since the next check would not see it.
func TestEnsureWhileTheDatabaseIsAway(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	build := fakeBuild("1.0.0", "")
	installer := e.installer("1.0.0", build, nil)
	e.records.err = errors.New("connection refused")
	if _, err := e.ensure(installer); !errors.Is(err, resource.ErrNoAnswer) {
		t.Fatalf("Ensure = %v, want one to repeat", err)
	}
	if err := os.WriteFile(filepath.Join(e.dir(), installedName("1.0.0", build)), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ensure(installer); !errors.Is(err, executor.ErrChecksumMismatch) || errors.Is(err, resource.ErrNoAnswer) {
		t.Fatalf("tampered Ensure = %v, want a final mismatch", err)
	}
	e.records.err = nil
	if _, err := e.ensure(installer); err != nil {
		t.Fatalf("Ensure after the outage = %v", err)
	}
}

func TestEnsureKeepsTwoVersions(t *testing.T) {
	e := newEnv(t, "Linux/aarch64")
	var names []string
	for i, version := range []string{"1.0.0", "1.0.1", "1.0.2"} {
		build := fakeBuild(version, "")
		if _, err := e.ensure(e.installer(version, build, nil)); err != nil {
			t.Fatal(err)
		}
		names = append(names, installedName(version, build))
		// Distinct, increasing ages whatever the file system's resolution.
		at := time.Now().Add(time.Duration(i-10) * time.Hour)
		if err := os.Chtimes(filepath.Join(e.dir(), names[i]), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.files(); len(got) != 2 || got[0] != names[1] || got[1] != names[2] {
		t.Fatalf("files = %v, want %v", got, names[1:])
	}
}

func TestConcurrentEnsureIsHarmless(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	build := fakeBuild("1.0.0", "")
	installer := e.installer("1.0.0", build, nil)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.ensure(installer); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := e.files(); len(got) != 1 || got[0] != installedName("1.0.0", build) {
		t.Fatalf("files = %v", got)
	}
}

func TestEnsureRecordsWhyAHostCannotRunTheExecutor(t *testing.T) {
	for name, tc := range map[string]struct {
		platform, body string
		want           resource.ExecutorState
	}{
		"platform": {platform: "FreeBSD/amd64", want: resource.ExecutorPlatformUnsupported},
		"machine":  {platform: "Linux/mips", want: resource.ExecutorPlatformUnsupported},
		// 126 is what a shell reports for a file on a noexec file system.
		"noexec":   {platform: "Linux/x86_64", body: "exit 126", want: resource.ExecutorNoExec},
		"start":    {platform: "Linux/x86_64", body: "exit 1", want: resource.ExecutorCannotRun},
		"protocol": {platform: "Linux/x86_64", body: "echo 'machinarchy-agent 1.0.0 (protocol v9)'", want: resource.ExecutorProtocolUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, tc.platform)
			_, err := e.ensure(e.installer("1.0.0", fakeBuild("1.0.0", tc.body), nil))
			if !errors.Is(err, executor.ErrUnsupported) || e.records.last == nil || e.records.last.State != tc.want {
				t.Fatalf("Ensure = %v, record %+v, want %s", err, e.records.last, tc.want)
			}
		})
	}
}

func TestEnsureRefusesASymlinkedDirectory(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	elsewhere := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(e.dir()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, e.dir()); err != nil {
		t.Fatal(err)
	}
	_, err := e.ensure(e.installer("1.0.0", fakeBuild("1.0.0", ""), nil))
	if !errors.Is(err, executor.ErrUnsupported) || e.records.last.State != resource.ExecutorDirectoryUnusable {
		t.Fatalf("Ensure = %v, record %+v", err, e.records.last)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("wrote through the link: %v", entries)
	}
}

func TestCorruptUploadIsNeverInstalled(t *testing.T) {
	build := fakeBuild("1.0.0", "")
	sameSize := bytes.Clone(build)
	sameSize[len(sameSize)-2] ^= 1
	for name, program := range map[string][]byte{"same size": sameSize, "shorter": []byte("#!/bin/sh\nexit 0\n")} {
		e := newEnv(t, "Linux/x86_64")
		_, err := e.ensure(e.installer("1.0.0", build, corrupting{e.connector, program}))
		if !errors.Is(err, executor.ErrInstall) || e.records.last != nil || len(e.files()) != 0 {
			t.Errorf("%s: Ensure = %v, record %+v, files %v", name, err, e.records.last, e.files())
		}
	}
}

func TestEnsureRefusesAnUnsafeStateRoot(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	installer := e.installer("1.0.0", fakeBuild("1.0.0", ""), nil)
	for _, root := range []string{"relative", "/tmp/a b", "/tmp/$(id)", "/tmp/../etc", "/tmp/'"} {
		e.profile.Spec.Execution = &resource.ExecutionSettings{StateRoot: root}
		if _, err := e.ensure(installer); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("root %q: %v", root, err)
		}
	}
	if e.server.Execs() != 0 {
		t.Fatal("a command was sent for an unsafe root")
	}
}

func TestLoadRefusesBuildsThatAreNotThePinnedOnes(t *testing.T) {
	dir, checksums := release(t, "1.0.0", fakeBuild("1.0.0", ""))
	if loaded, err := executor.LoadPinned(dir, checksums); err != nil || loaded.Version != "1.0.0" {
		t.Fatalf("LoadPinned = %v", err)
	}
	// The embedded pins refuse any other directory.
	if _, err := executor.Load(dir); !errors.Is(err, executor.ErrBuildRefused) {
		t.Fatalf("Load = %v", err)
	}
	lines := strings.SplitAfter(checksums, "\n") // amd64 packed, its program, arm64 packed, its program, install.sh
	other := fmt.Sprintf("%x", sha256.Sum256([]byte("other")))
	for name, list := range map[string]string{
		"empty":                 "",
		"one platform":          lines[0] + lines[1] + lines[4],
		"no packed file":        lines[1] + lines[2] + lines[3] + lines[4],
		"no program":            lines[0] + lines[2] + lines[3] + lines[4],
		"no installer":          strings.Join(lines[:4], ""),
		"a line twice":          checksums + lines[0],
		"path":                  strings.Replace(checksums, "  ", "  ../", 1),
		"another name":          checksums + other + "  other.sh\n",
		"two versions":          strings.Replace(checksums, "v1.0.0_linux_arm64", "v1.0.1_linux_arm64", 1),
		"another program in it": strings.Replace(checksums, lines[3][:64], other, 1),
	} {
		if _, err := executor.LoadPinned(dir, list); !errors.Is(err, executor.ErrBuildRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"machinarchy-agent_v1.0.0_linux_arm64.tar.gz", "install.sh"} {
		path := filepath.Join(dir, name)
		good, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		changed := append(bytes.Clone(good), 0)
		if err := os.WriteFile(path, changed, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := executor.LoadPinned(dir, checksums); !errors.Is(err, executor.ErrBuildRefused) {
			t.Errorf("changed %s: %v", name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := executor.LoadPinned(dir, checksums); !errors.Is(err, executor.ErrBuildRefused) {
			t.Errorf("missing %s: %v", name, err)
		}
		if err := os.WriteFile(path, good, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A file that is no archive, or has no program, is refused although its
	// checksum is the pinned one.
	empty, err := executortest.Archive("another-folder", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"no archive": []byte("other"), "no program in it": empty} {
		if err := os.WriteFile(filepath.Join(dir, "machinarchy-agent_v1.0.0_linux_amd64.tar.gz"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		list := strings.Replace(checksums, lines[0][:64], fmt.Sprintf("%x", sha256.Sum256(data)), 1)
		if _, err := executor.LoadPinned(dir, list); !errors.Is(err, executor.ErrBuildRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ADR-135 §3: what goes to a host is the packed file of the release, byte for
// byte; the host takes the program out of it.
func TestEnsureSendsTheReleasedArchive(t *testing.T) {
	e := newEnv(t, "Linux/x86_64")
	build := fakeBuild("1.0.0", "")
	dir, checksums := release(t, "1.0.0", build)
	loaded, err := executor.LoadPinned(dir, checksums)
	if err != nil {
		t.Fatal(err)
	}
	sent := &sending{Runner: e.connector}
	installer, err := executor.NewInstaller(loaded, sent, e.records, executortest.Signer(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ensure(installer); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(dir, "machinarchy-agent_v1.0.0_linux_amd64.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent.data.Bytes(), want) {
		t.Errorf("sent %d bytes, want the %d of the release", sent.data.Len(), len(want))
	}
	installed, err := os.ReadFile(filepath.Join(e.dir(), installedName("1.0.0", build)))
	if err != nil || !bytes.Equal(installed, build) {
		t.Errorf("the host has %d bytes, want the program of %d: %v", len(installed), len(build), err)
	}
}

// sending keeps what is uploaded.
type sending struct {
	executor.Runner
	data bytes.Buffer
}

func (s *sending) RunExecutor(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, command string, stdin io.Reader) (string, error) {
	if stdin != nil {
		stdin = io.TeeReader(stdin, &s.data)
	}
	return s.Runner.RunExecutor(ctx, host, profile, operationID, command, stdin)
}

// overwriteBuilds replaces every installed build with script.
func (e *env) overwriteBuilds(script string) {
	e.t.Helper()
	files, err := filepath.Glob(filepath.Join(e.home, ".local", "state", "machinarchy", "executor", "machinarchy-agent-*"))
	if err != nil || len(files) == 0 {
		e.t.Fatalf("installed builds %v, %v", files, err)
	}
	for _, file := range files {
		if err := os.WriteFile(file, []byte(script), 0o700); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
