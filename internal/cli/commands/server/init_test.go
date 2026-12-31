package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// fakeDocker writes down how it was started and answers like Docker on this
// computer. A file fail-VERB in FAKE_DOCKER makes that verb fail with its text;
// a file answer-VERB replaces the answer.
const fakeDocker = `#!/bin/sh
PATH=/usr/bin:/bin
verb=
for arg in "$@"; do
  case "$arg" in context|version|volume|pull|run|up|ps|logs|cp) verb=$arg; break ;; esac
done
[ "$1 $2" = "compose version" ] && verb=compose-version
echo "$*" >> "$FAKE_DOCKER/calls"
[ -z "$INSTALL_ENCRYPTION_SECRET$COMPOSE_PROJECT_NAME$MACHINARCHY_CONFIG" ] || echo "$verb" >> "$FAKE_DOCKER/leaked"
if [ -f "$FAKE_DOCKER/fail-$verb" ]; then cat "$FAKE_DOCKER/fail-$verb" >&2; exit 1; fi
if [ -f "$FAKE_DOCKER/answer-$verb" ]; then cat "$FAKE_DOCKER/answer-$verb"; exit 0; fi
case "$verb" in
  context) echo unix:///var/run/docker.sock ;;
  version) echo 29.0.0 ;;
  compose-version) echo 2.23.1 ;;
  volume) echo machinarchy_pgdata ;;
  logs) echo 'the reason is in the log' ;;
  cp) cat "$FAKE_DOCKER/root.crt" > ca.crt ;;
esac
`

// dockerScript is the one copy of fakeDocker: macOS checks a new program for
// half a second when it starts for the first time.
var dockerScript string

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "fake-docker")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	dockerScript = filepath.Join(dir, "docker")
	if err := os.WriteFile(dockerScript, []byte(fakeDocker), 0o700); err != nil { // #nosec G306 -- a program of the tests
		panic(err)
	}

	return m.Run()
}

// lab is one computer for a test.
type lab struct {
	t      *testing.T
	pc     computer
	docker string // folder of the fake docker
	work   string
	// logins is what the sign-in check did.
	logins []string
	tty    bool
	stdin  string
	// server answers instead of the real one.
	server string
}

func newLab(t *testing.T) *lab {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("server init refuses to run on Windows, and the fake docker is a shell script")
	}
	l := &lab{t: t, docker: t.TempDir(), work: t.TempDir()}
	if err := os.Symlink(dockerScript, filepath.Join(l.docker, "docker")); err != nil {
		t.Fatal(err)
	}
	// Nothing else is on the PATH: a test must never reach the real docker.
	t.Setenv("PATH", l.docker)
	t.Setenv("FAKE_DOCKER", l.docker)
	t.Chdir(l.work)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/api/auth/login" {
			l.logins = append(l.logins, string(body))
			_, _ = w.Write([]byte(`{"token":"session-token","user":{"id":1,"username":"admin"}}`))

			return
		}
		l.logins = append(l.logins, r.Method+" "+r.URL.Path)
	}))
	t.Cleanup(server.Close)
	l.server = server.URL
	certificate(t, "Caddy Local Authority", filepath.Join(l.docker, "root.crt"), filepath.Join(l.docker, "root.key"))
	made := 0
	l.pc = computer{
		goos: "linux", version: "v1.2.3",
		portTaken:  func(context.Context, int) bool { return false },
		freeSpace:  func(string) uint64 { return 10 << 30 },
		ownAddress: func() string { return "192.168.1.20" },
		lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
		},
		login: func(ctx context.Context, e api.Endpoint, name, password string) (*api.LoginResult, error) {
			l.logins = append(l.logins, e.URL+" "+e.CAFile)
			e.URL, e.CAFile = server.URL, ""

			return api.Login(ctx, e, name, password)
		},
		random: func(n int) string { made++; return strings.Repeat(strconv.Itoa(made), n*2) },
	}

	return l
}

func (l *lab) write(name, content string) {
	l.t.Helper()
	if err := os.WriteFile(filepath.Join(l.docker, name), []byte(content), 0o600); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) remove(name string) {
	l.t.Helper()
	if err := os.Remove(filepath.Join(l.docker, name)); err != nil {
		l.t.Fatal(err)
	}
}

// calls returns how docker was started since the last call of calls.
func (l *lab) calls() []string {
	l.t.Helper()
	path := filepath.Join(l.docker, "calls")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		l.t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		l.t.Fatal(err)
	}

	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

type outcome struct {
	code           int
	stdout, stderr string
}

func (l *lab) init(args ...string) outcome {
	l.t.Helper()
	l.t.Setenv("MACHINARCHY_CONFIG", filepath.Join(l.work, "absent.yaml"))
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), cli.Options{
		Streams:    cli.IOStreams{In: strings.NewReader(l.stdin), Out: &out, ErrOut: &errOut},
		IsTerminal: func(io.Reader) bool { return l.tty },
		ClientBuilder: func(target profile.Target) (api.Client, error) {
			target.Server, target.CAFile = l.server, ""

			return api.NewHTTPClient(target)
		},
		Groups: []cli.CommandGroup{{ID: "start", Commands: []cli.CommandBuilder{
			func(f *cli.Factory) *cobra.Command { return newServerCommand(f, l.pc) },
		}}},
	}, append([]string{"server", "init", "--plain"}, args...))

	return outcome{code, out.String(), errOut.String()}
}

func (l *lab) names(dir string) string {
	l.t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var names []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			l.t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			l.t.Errorf("%s has permissions %o, want 600", entry.Name(), info.Mode().Perm())
		}
		names = append(names, entry.Name())
	}

	return strings.Join(names, " ")
}

func equalLines(t *testing.T, got, want []string) {
	t.Helper()
	if g, w := strings.Join(got, "\n"), strings.Join(want, "\n"); g != w {
		t.Errorf("docker was started as\n%s\nwant\n%s", g, w)
	}
}

var preflight = []string{
	"context inspect --format {{.Endpoints.docker.Host}}",
	"version --format {{.Server.Version}}",
	"compose version --short",
	"volume ls --quiet",
}

const (
	firstLocal = "compose --project-name machinarchy --env-file .env --env-file first-start.env --file docker-compose.yml --file docker-compose.override.yml --file first-start.yml "
	laterLocal = "compose --project-name machinarchy --env-file .env --file docker-compose.yml --file docker-compose.override.yml "
)

// One answer and Enter lead to a server for this computer.
func TestInitForThisComputer(t *testing.T) {
	l := newLab(t)
	l.tty, l.stdin = true, "\n\n"
	// None of these may reach docker: they would change the server.
	t.Setenv("INSTALL_ENCRYPTION_SECRET", "from-the-shell")
	t.Setenv("COMPOSE_PROJECT_NAME", "other")

	got := l.init()
	if got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	equalLines(t, l.calls(), append(append([]string{}, preflight...),
		firstLocal+"pull --policy missing",
		firstLocal+"run --rm --no-deps --no-TTY machinarchy check-config",
		firstLocal+"up --detach --wait",
		laterLocal+"up --detach --wait"))
	if leaked, _ := os.ReadFile(filepath.Join(l.docker, "leaked")); len(leaked) != 0 {
		t.Errorf("docker got variables of the shell: %s", leaked)
	}
	if names := l.names(defaultDir); names != ".env docker-compose.override.yml docker-compose.yml server.env" {
		t.Errorf("files = %s", names)
	}
	if info, err := os.Stat(defaultDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder is not private: %v %v", info, err)
	}
	password := strings.Repeat("3", 24)
	for _, want := range []string{"http://127.0.0.1:8080", "admin / " + password, "machinarchy login http://127.0.0.1:8080\n", "to a safe place"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "Authority") || strings.Contains(got.stdout, "ca-f") {
		t.Errorf("a server without HTTPS has no authority:\n%s", got.stdout)
	}
	if lines := strings.Count(strings.TrimSpace(got.stdout), "\n") + 1; lines > 10 {
		t.Errorf("the result has %d lines, want at most 10", lines)
	}
	if strings.Contains(got.stderr, password) || strings.Contains(got.stdout+got.stderr, strings.Repeat("1", 64)) || strings.Contains(got.stdout+got.stderr, strings.Repeat("2", 64)) {
		t.Errorf("a secret is shown where it should not be:\n%s\n%s", got.stdout, got.stderr)
	}
	if len(l.logins) != 3 || l.logins[0] != "http://127.0.0.1:8080 " || !strings.Contains(l.logins[1], password) || l.logins[2] != "POST /api/auth/logout" {
		t.Errorf("sign-in check = %q", l.logins)
	}

	// A second time it changes nothing.
	again := l.init()
	if again.code != clierr.ExitConflict || !strings.Contains(again.stderr, "there is a server in") || l.calls() != nil {
		t.Errorf("second init = %+v", again)
	}
}

func TestInitForOtherComputers(t *testing.T) {
	l := newLab(t)
	l.tty, l.stdin = true, "2\nlocalhost\nhttp://\n\n\n" // two answers that cannot be, then the suggested one
	got := l.init("-o", "json")
	if got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	dir := filepath.Join(l.work, defaultDir)
	equalLines(t, l.calls(), append(append([]string{}, preflight...),
		firstLocal+"pull --policy missing",
		firstLocal+"run --rm --no-deps --no-TTY machinarchy check-config",
		firstLocal+"up --detach --wait",
		firstLocal+"cp caddy:/data/caddy/pki/authorities/local/root.crt ca.crt",
		laterLocal+"up --detach --wait"))
	if names := l.names(defaultDir); names != ".env ca.crt docker-compose.override.yml docker-compose.yml server.env" {
		t.Errorf("files = %s", names)
	}
	var doc summary
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("%v: %s", err, got.stdout)
	}
	fingerprint := api.SavedFingerprint(filepath.Join(l.docker, "root.crt"))
	if fingerprint == "" || doc.CAFingerprint != fingerprint || !strings.Contains(got.stdout, `"caFingerprint": "`+fingerprint+`"`) {
		t.Errorf("fingerprint = %q, want %q", doc.CAFingerprint, fingerprint)
	}
	// The folder's path may go through a link (/var on macOS).
	if doc.URL != "https://192.168.1.20" || doc.Username != "admin" || len(doc.Password) != 24 || !doc.Reached ||
		filepath.Base(doc.CAFile) != "ca.crt" || !strings.HasSuffix(doc.Directory, filepath.Base(dir)) {
		t.Errorf("document = %+v", doc)
	}
	if !strings.Contains(got.stderr, "Browsers warn until you trust it") || !strings.Contains(got.stderr, "firewall") {
		t.Errorf("stderr = %s", got.stderr)
	}
}

// The command for the first sign-in needs no file: it carries the fingerprint of
// the certificate that was copied out of the container (ADR-136 §6).
func TestInitPrintsTheFingerprint(t *testing.T) {
	l := newLab(t)
	got := l.init("--address", "192.168.1.20", "--yes")
	if got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	fingerprint := api.SavedFingerprint(filepath.Join(l.docker, "root.crt"))
	for _, want := range []string{
		"\n  Authority " + fingerprint + "\n",
		"\n  machinarchy login https://192.168.1.20 --ca-fingerprint " + fingerprint + "\n",
		"ca.crt",
	} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "--ca-file") {
		t.Errorf("a file is still needed:\n%s", got.stdout)
	}
}

// Caddy may be writing the file at that moment, and nothing else than one
// certificate has a fingerprint to print.
func TestInitStopsWithoutACertificate(t *testing.T) {
	l := newLab(t)
	l.write("root.crt", "-----BEGIN CERTIF")
	got := l.init("--address", "192.168.1.20", "--yes")
	if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "certificate of the server could not be read") || got.stdout != "" {
		t.Errorf("init = %+v", got)
	}
	if n := strings.Count(strings.Join(l.calls(), "\n"), "local/root.crt"); n != tries {
		t.Errorf("it tried %d times, want %d", n, tries)
	}
}

// The files of an older command do not hand out the authority, so a second
// computer could not get it: the file it is, as before.
func TestInitGoesOnWithAnOlderComposeFile(t *testing.T) {
	l := newLab(t)
	if got := l.init("--address", "192.168.1.20", "--no-start"); got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	compose := filepath.Join(defaultDir, composeFile)
	save(t, compose, strings.ReplaceAll(load(t, compose), "/install/ca.crt", "/other"))
	got := l.init("--yes")
	if got.code != 0 || !strings.Contains(got.stdout, "ca.crt\n  machinarchy hosts add") || !strings.Contains(got.stdout, "--ca-file ") || strings.Contains(got.stdout, "--ca-fingerprint") {
		t.Errorf("init = %+v", got)
	}
}

// The server runs, and only its public name does not lead here yet.
func TestInitWithANameThatLeadsNowhere(t *testing.T) {
	l := newLab(t)
	l.pc.lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
	l.pc.login = func(context.Context, api.Endpoint, string, string) (*api.LoginResult, error) {
		return nil, clierr.Newf(clierr.ExitUnavailable, "", "cannot reach it")
	}
	got := l.init("--address", "https://M.example.com/", "--yes")
	if got.code != 0 || !strings.Contains(got.stdout, "https://m.example.com\n") || strings.Contains(got.stdout, "ca-f") || strings.Contains(got.stdout, "Authority") ||
		!strings.Contains(got.stderr, "leads nowhere yet") || !strings.Contains(got.stderr, "cannot open https://m.example.com") {
		t.Errorf("init = %+v", got)
	}
}

// What is missing is said before anything is written.
func TestInitStopsBeforeItWrites(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*lab)
		args    []string
		code    int
		want    string
	}{
		"no docker":         {func(l *lab) { l.remove("docker") }, nil, clierr.ExitFailure, "docker is not installed"},
		"docker stopped":    {func(l *lab) { l.write("fail-version", "Cannot connect to the Docker daemon") }, nil, clierr.ExitFailure, "does not run"},
		"no right":          {func(l *lab) { l.write("fail-version", "permission denied while trying to connect") }, nil, clierr.ExitFailure, "group docker"},
		"another computer":  {func(l *lab) { l.write("answer-context", "ssh://admin@build-01\n") }, nil, clierr.ExitUsage, "set to another computer"},
		"no compose":        {func(l *lab) { l.write("fail-compose-version", "not a docker command") }, nil, clierr.ExitFailure, "Compose is not installed"},
		"old compose":       {func(l *lab) { l.write("answer-compose-version", "v2.23.0-desktop.1\n") }, nil, clierr.ExitFailure, "too old"},
		"volume of another": {func(l *lab) { l.write("answer-volume", "x\nmachinarchy_data\n") }, nil, clierr.ExitConflict, "volume machinarchy_data"},
		"port taken": {func(l *lab) { l.pc.portTaken = func(_ context.Context, p int) bool { return p == 8080 } }, nil,
			clierr.ExitConflict, "--port 8081"},
		"port 443 taken": {func(l *lab) { l.pc.portTaken = func(_ context.Context, p int) bool { return p == 443 } }, []string{"--address", "10.0.0.5"},
			clierr.ExitConflict, "uses port 443"},
		"port 9443 taken": {func(l *lab) { l.pc.portTaken = func(_ context.Context, p int) bool { return p == 9443 } }, []string{"--address", "10.0.0.5"},
			clierr.ExitConflict, "with --advanced"},
		"disk full":         {func(l *lab) { l.pc.freeSpace = func(string) uint64 { return 5 << 20 } }, nil, clierr.ExitFailure, "only 5 MB"},
		"development build": {func(l *lab) { l.pc.version = "v1.2.3-4-gabcdef" }, nil, clierr.ExitFailure, "development build"},
		"windows":           {func(l *lab) { l.pc.goos = "windows" }, nil, clierr.ExitFailure, "does not work on this system yet"},
		"no answer":         {func(*lab) {}, []string{"--address", ""}, clierr.ExitUsage, "--address"},
		"start not said":    {func(l *lab) { l.pc.version = "1.2.3" }, []string{"--yes=false"}, clierr.ExitUsage, "--yes or --no-start"},
		"bad address":       {func(*lab) {}, []string{"--address", "a b"}, clierr.ExitUsage, "cannot be the address"},
		"port for others":   {func(*lab) {}, []string{"--address", "10.0.0.5", "--port", "8443"}, clierr.ExitUsage, "--port is only"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			tc.prepare(l)
			got := l.init(append([]string{"--address", "localhost", "--yes"}, tc.args...)...)
			if got.code != tc.code || !strings.Contains(got.stderr, tc.want) {
				t.Errorf("init = %+v, want code %d and %q", got, tc.code, tc.want)
			}
			if _, err := os.Stat(defaultDir); !errors.Is(err, os.ErrNotExist) {
				t.Error("the folder was made")
			}
			for _, call := range l.calls() {
				if strings.Contains(call, "--project-name") {
					t.Errorf("docker was started: %s", call)
				}
			}
		})
	}
}

func TestInitKeepsAFolderWithOtherFiles(t *testing.T) {
	l := newLab(t)
	if err := os.WriteFile("notes.txt", []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := l.init("--dir", ".", "--address", "localhost", "--yes")
	if got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "holds other files") || l.names(".") != "notes.txt" {
		t.Errorf("init = %+v, files %s", got, l.names("."))
	}
}

// A start that fails half way keeps the files; the same command goes on with
// the same secrets and does not trip over its own volumes.
func TestInitGoesOnAfterAFailure(t *testing.T) {
	secrets := func(t *testing.T) string {
		t.Helper()
		p, err := readPlan(defaultDir)
		if err != nil {
			t.Fatal(err)
		}

		return p.sessionKey + p.encryptionSecret + p.ownerPassword
	}
	for verb, tc := range map[string]struct {
		says string
		want string
		// second is what the next try starts after the checks.
		second []string
	}{
		"pull": {"denied", "images could not be fetched", append(append([]string{}, preflight[3]),
			firstLocal+"pull --policy missing", firstLocal+"run --rm --no-deps --no-TTY machinarchy check-config")},
		"run": {"Network Created The settings are not valid: MACHINARCHY_X must be a number", "accept its settings: MACHINARCHY_X must be a number",
			[]string{firstLocal + "pull --policy missing", firstLocal + "ps --quiet --status running machinarchy", firstLocal + "run --rm --no-deps --no-TTY machinarchy check-config"}},
		"up": {"container is unhealthy", "the reason is in the log",
			[]string{firstLocal + "pull --policy missing", firstLocal + "ps --quiet --status running machinarchy", firstLocal + "run --rm --no-deps --no-TTY machinarchy check-config"}},
	} {
		t.Run(verb, func(t *testing.T) {
			l := newLab(t)
			l.write("fail-"+verb, tc.says)
			got := l.init("--address", "localhost", "--port", "8090", "--yes")
			if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, tc.want) || !strings.Contains(got.stderr, "machinarchy server init\n") {
				t.Fatalf("first try = %+v", got)
			}
			before := secrets(t)
			if strings.Contains(got.stdout+got.stderr, before[:20]) || strings.Contains(got.stdout+got.stderr, strings.Repeat("3", 24)) {
				t.Errorf("a secret is shown: %+v", got)
			}
			l.calls()
			l.remove("fail-" + verb)
			if verb != "pull" {
				l.write("answer-volume", "machinarchy_data\n")
			}

			if other := l.init("--address", "10.0.0.5", "--yes"); other.code != clierr.ExitConflict || !strings.Contains(other.stderr, "are for http://127.0.0.1:8090") {
				t.Errorf("another address = %+v", other)
			}
			l.calls()
			got = l.init("--yes")
			if got.code != 0 || !strings.Contains(got.stdout, "http://127.0.0.1:8090") || !strings.Contains(got.stdout, strings.Repeat("3", 24)) {
				t.Fatalf("second try = %+v", got)
			}
			want := append(append([]string{}, preflight[:3]...), tc.second...)
			equalLines(t, l.calls(), append(want, firstLocal+"up --detach --wait", laterLocal+"up --detach --wait"))
			after, err := os.ReadFile(filepath.Join(defaultDir, secretsFile))
			if err != nil || !strings.Contains(string(after), before[:64]) || !strings.Contains(string(after), before[64:128]) {
				t.Errorf("the secrets changed (%v)", err)
			}
		})
	}
}

// The files of another server's volumes are not started over.
func TestInitGoesOnOnlyWithItsOwnVolumes(t *testing.T) {
	l := newLab(t)
	if got := l.init("--address", "localhost", "--no-start"); got.code != 0 || !strings.Contains(got.stderr, "not started") {
		t.Fatalf("--no-start = %+v", got)
	}
	l.write("answer-volume", "machinarchy_data\n")
	if got := l.init("--yes"); got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "volume machinarchy_data") {
		t.Errorf("init = %+v", got)
	}
}

// Somebody changed the password between two tries.
func TestInitWithAnotherOwnerPassword(t *testing.T) {
	l := newLab(t)
	l.write("answer-ps", "0123456789ab\n")
	l.pc.login = func(context.Context, api.Endpoint, string, string) (*api.LoginResult, error) {
		return nil, clierr.Newf(clierr.ExitAuth, "", "wrong password")
	}
	for range 2 {
		got := l.init("--address", "localhost", "--yes")
		if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "another name or password") || !strings.Contains(l.names(defaultDir), ownerFile) {
			t.Fatalf("init = %+v", got)
		}
	}
	// The second time the server runs, and a second container is not started.
	calls := strings.Join(l.calls(), "\n")
	if strings.Count(calls, "check-config") != 1 {
		t.Errorf("docker was started as\n%s", calls)
	}
}

func TestInitDryRun(t *testing.T) {
	l := newLab(t)
	l.remove("docker") // not needed to look at the files
	l.pc.random = func(int) string { t.Error("a dry run made a secret"); return "" }
	got := l.init("--address", "10.0.0.5", "--dry-run")
	if got.code != 0 || !strings.Contains(got.stdout, "INSTALL_ENCRYPTION_SECRET=***\n") || !strings.Contains(got.stdout, "INSTALL_TLS=tls internal\n") ||
		!strings.Contains(got.stdout, "INSTALL_ADDRESS=10.0.0.5\n") || !strings.Contains(got.stderr, "nothing was written") {
		t.Errorf("dry run = %+v", got)
	}
	if names := l.names("."); names != "" {
		t.Errorf("the dry run wrote %s", names)
	}
}

// A dry run in a folder that is not finished does not show its secrets.
func TestInitDryRunHidesSavedSecrets(t *testing.T) {
	l := newLab(t)
	if got := l.init("--address", "localhost", "--no-start"); got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	got := l.init("--dry-run")
	for _, secret := range []string{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 24)} {
		if got.code != 0 || strings.Contains(got.stdout+got.stderr, secret) {
			t.Errorf("dry run = %+v", got)
		}
	}
}

// The files can be edited between two tries, so what is read back is checked.
func TestInitChecksTheFilesItGoesOnWith(t *testing.T) {
	for name, line := range map[string][2]string{
		"no secret":     {"INSTALL_ENCRYPTION_SECRET=", "# "},
		"wrong address": {"INSTALL_ADDRESS=", "INSTALL_ADDRESS=x;rm "},
		"wrong port":    {"INSTALL_PORT=", "INSTALL_PORT=x"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			if got := l.init("--address", "localhost", "--no-start"); got.code != 0 {
				t.Fatalf("init = %+v", got)
			}
			l.calls()
			path := filepath.Join(defaultDir, secretsFile)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(data), "\n"+line[0], "\n"+line[1], 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			got := l.init("--yes")
			if got.code != clierr.ExitUsage || strings.Contains(got.stderr, strings.Repeat("2", 64)) || strings.Contains(strings.Join(l.calls(), "\n"), "pull") {
				t.Errorf("init = %+v", got)
			}
		})
	}
}

// Every mistake that check-config names is shown on a line of its own, however
// many there are; what docker said before is not.
func TestInitShowsEveryWrongSetting(t *testing.T) {
	l := newLab(t)
	mistakes := make([]string, 0, 80)
	for n := range cap(mistakes) {
		mistakes = append(mistakes, "MACHINARCHY_X"+strconv.Itoa(n)+" must be a duration of at least 24h, written like 90s, 30m or 24h")
	}
	l.write("fail-run", " Network machinarchy_default  Created docker-noise\r\nThe settings are not valid: "+strings.Join(mistakes, "\n")+"\n")
	got := l.init("--address", "localhost", "--yes")
	if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "does not accept 80 of its settings") || !strings.Contains(got.stderr, "Correct them in ") ||
		strings.Contains(got.stderr, "docker-noise") || strings.Contains(got.stderr, "could not be checked") {
		t.Fatalf("init = %+v", got)
	}
	lines := strings.Split(got.stderr, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	for _, mistake := range mistakes {
		if !slices.Contains(lines, mistake) {
			t.Errorf("no line says %q", mistake)
		}
	}
	p, err := readPlan(defaultDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{p.sessionKey, p.encryptionSecret, p.ownerPassword} {
		if secret == "" || strings.Contains(got.stdout+got.stderr, secret) {
			t.Error("a secret is shown")
		}
	}
}
