package executor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// scriptHost runs the scripts for real in a folder that stands for the host's
// root. Tools that need root are stand-ins, and each call of a tool that could
// change something can be made to fail.
type scriptHost struct {
	t    *testing.T
	root string
	// onSystemctl and onFlock are shell code that each call of the tool runs first.
	onSystemctl, onFlock string
}

// standIns go in front of a script as functions, so most of them start no process.
// They stand in a command in single quotes and cannot hold one themselves.
const standIns = `
step() {
	read -r n <"ROOT/calls"
	n=$((n + 1))
	echo "$n" >"ROOT/calls"
	read -r fail <"ROOT/fail"
	[ "$n" != "$fail" ]
}
id() { echo 0; }
uname() { echo Linux; }
stat() {
	case "$2" in
	%u) read -r say <"ROOT/owner" ;;
	%A) read -r say <"ROOT/mode" ;;
	esac
	echo "$say"
}
getent() { step && { [ ! -e "ROOT/members" ] || cat "ROOT/members"; }; }
groupadd() { step; }
usermod() { step; }
gpasswd() { step; }
systemctl() { step; }
install() { step && for last; do :; done && command mkdir -p "$last"; }
sha256sum() { step && if [ -x /usr/bin/sha256sum ]; then command sha256sum; else command shasum -a 256; fi; }
mktemp() { step && command mktemp "$@"; }
mv() { step && command mv "$@"; }
chmod() { step && command chmod "$@"; }
rm() { step && command rm "$@"; }
gzip() { step && command gzip "$@"; }
base64() { step && command base64 "$@"; }
flock() {
	step && if [ -x /usr/bin/flock ]; then command flock "$@"; else
		command perl -e "use Fcntl qw(:flock); open(my \$f, qw(>>&=), 9) or exit 1; flock(\$f, LOCK_EX | LOCK_NB) or exit 1"
	fi
}
`

func newScriptHost(t *testing.T, list *string) *scriptHost {
	t.Helper()
	h := &scriptHost{t: t, root: t.TempDir()}
	for _, dir := range []string{"etc/systemd/system", "run/systemd/system", "usr/local/libexec"} {
		if err := os.MkdirAll(filepath.Join(h.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.write("owner", "0\n", 0o644)
	h.write("mode", "-rw-r--r--\n", 0o644)
	if list != nil {
		h.write("etc/machinarchy/executor/allow", *list, 0o644)
	}
	return h
}

func (h *scriptHost) write(name, content string, mode os.FileMode) {
	h.t.Helper()
	path := filepath.Join(h.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
}

// list is the allow list, "" and false when there is none.
func (h *scriptHost) list() (string, bool) {
	h.t.Helper()
	raw, err := os.ReadFile(filepath.Join(h.root, "etc/machinarchy/executor/allow"))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return string(raw), true
}

// run runs what would go over SSH. fail names the call that fails, 0 for none.
func (h *scriptHost) run(fail int, command string, stdin []byte) (out string, calls int) {
	h.t.Helper()
	h.write("calls", "0\n", 0o644)
	h.write("fail", strconv.Itoa(fail)+"\n", 0o644)
	command = strings.ReplaceAll(command, "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "PATH=/usr/bin:/bin"+strings.NewReplacer("ROOT", h.root, "systemctl() { ", "systemctl() { "+h.onSystemctl,
		"flock() {", "flock() { "+h.onFlock).Replace(standIns))
	for _, dir := range []string{"/etc/machinarchy", "/etc/systemd", "/run/systemd", "/run/machinarchy", "/usr/local/libexec"} {
		command = strings.ReplaceAll(command, dir, h.root+dir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := exec.CommandContext(ctx, "sh", "-c", strings.TrimPrefix(command, "'sudo' '-n' ")) // #nosec G204 -- the script under test
	upload, err := run.StdinPipe()
	if err != nil {
		h.t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() {
		_, err := upload.Write(stdin)
		sent <- errors.Join(err, upload.Close())
	}()
	raw, err := run.Output()
	if err != nil {
		h.t.Logf("exit: %v", err)
	}
	// Over SSH an upload that is cut off hides the answer.
	if err := <-sent; err != nil {
		h.t.Errorf("the upload was cut off: %v", err)
	}
	count, err := os.ReadFile(filepath.Join(h.root, "calls"))
	if err != nil {
		h.t.Fatal(err)
	}
	if calls, err = strconv.Atoi(strings.TrimSpace(string(count))); err != nil {
		h.t.Fatal(err)
	}
	return string(raw), calls
}

func sumOf(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

// testBuild is a program that runs, larger than a pipe holds also when it is
// compressed, in an archive with as much behind it.
var testBuild = sync.OnceValue(func() build {
	program := "#!/bin/sh\nexit 0\n# "
	for i := range 3000 {
		program += sumOf(strconv.Itoa(i))
	}
	program += "\n"
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	archive := tar.NewWriter(zip)
	var err error
	for _, name := range []string{"agent/machinarchy-agent", "agent/NOTICE"} {
		err = errors.Join(err, archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o755, Size: int64(len(program))}))
		_, writeErr := archive.Write([]byte(program))
		err = errors.Join(err, writeErr)
	}
	if err = errors.Join(err, archive.Close(), zip.Close()); err != nil {
		panic(err)
	}
	return build{sum: sumOf(program), archive: out.Bytes(), offset: 512, size: int64(len(program))}
})

// prepare runs the root script for the list the look found.
func (h *scriptHost) prepare(fail int, mode, before, after, list string) (string, int) {
	h.t.Helper()
	build := testBuild()
	out, calls := h.run(fail, quote("sudo", "-n", "sh", "-c", rootScript, "machinarchy-prepare", mode, build.sum, "deploy", "host-1", "a2V5",
		base64.StdEncoding.EncodeToString([]byte(list)), before, after, "[Socket]\n", "[Service]\n", build.from(), build.length()), build.archive)
	state := ""
	for _, line := range strings.Split(out, "\n") {
		if value, ok := strings.CutPrefix(line, "state="); ok {
			state = value
		}
	}
	return state, calls
}

const (
	oldList = "# it's mine\nconfig.apply file /etc/motd\n\n"
	newList = oldList + "executor.probe '$(id)' \\n\n\n"
)

func TestRootScriptInstalls(t *testing.T) {
	t.Parallel()
	old := oldList
	for name, start := range map[string]*string{"list": &old, "no list": nil} {
		h := newScriptHost(t, start)
		before := resource.NoAllowFile
		if start != nil {
			before = sumOf(*start)
		}
		for range 2 { // the second time the finished list is there already
			if state, _ := h.prepare(0, "install", before, sumOf(newList), newList); state != "installed" {
				t.Fatalf("%s: %s", name, state)
			}
		}
		if got, _ := h.list(); got != newList {
			t.Fatalf("%s: %q", name, got)
		}
		for file, want := range map[string]string{"etc/machinarchy/executor/host-id": "host-1\n", "etc/machinarchy/executor/trusted-keys": "a2V5\n",
			"etc/systemd/system/machinarchy-executor.socket": "[Socket]\n", "etc/systemd/system/machinarchy-executor@.service": "[Service]\n"} {
			if raw, err := os.ReadFile(filepath.Join(h.root, file)); err != nil || string(raw) != want {
				t.Errorf("%s: %s: %q, %v", name, file, raw, err)
			}
		}
	}
}

// A break at any step leaves the old list or the finished one (ADR-133 §6), and
// running it again completes it.
func TestRootScriptBreaksAtEveryStep(t *testing.T) {
	t.Parallel()
	for mode, done := range map[string]string{"install": "installed", "remove": "removed"} {
		prepare := func(h *scriptHost, fail int) (string, int) {
			return h.prepare(fail, mode, sumOf(oldList), sumOf(newList), newList)
		}
		start := func(t *testing.T) *scriptHost {
			old := oldList
			h := newScriptHost(t, &old)
			h.write("etc/systemd/system/machinarchy-executor.socket", "[Socket]\n", 0o644)
			return h
		}
		state, calls := prepare(start(t), 0)
		if state != done || calls < 10 {
			t.Fatalf("%s: %s after %d calls", mode, state, calls)
		}
		for fail := 1; fail <= calls; fail++ {
			t.Run(fmt.Sprintf("%s/%d", mode, fail), func(t *testing.T) {
				t.Parallel()
				h := start(t)
				state, _ := prepare(h, fail)
				got, _ := h.list()
				if got != oldList && got != newList {
					t.Fatalf("state %s, list %q", state, got)
				}
				if state == done && got != newList {
					t.Fatal("said to be done with the old list")
				}
				if state, _ := prepare(h, 0); state != done {
					t.Fatalf("again: %s", state)
				}
				if got, _ := h.list(); got != newList {
					t.Fatalf("again: %q", got)
				}
			})
		}
	}
}

func TestRootScriptRefusesAnotherList(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(h *scriptHost)
		want   string
	}{
		"changed":        {func(h *scriptHost) { h.write("etc/machinarchy/executor/allow", oldList+"x\n", 0o644) }, "allow_list_changed"},
		"gone":           {func(h *scriptHost) { h.remove("etc/machinarchy/executor/allow") }, "allow_list_changed"},
		"another owner":  {func(h *scriptHost) { h.write("owner", "1000\n", 0o644) }, "allow_list_unreadable"},
		"group writable": {func(h *scriptHost) { h.write("mode", "-rw-rw-r--\n", 0o644) }, "allow_list_unreadable"},
		"all writable":   {func(h *scriptHost) { h.write("mode", "-rw-r--rw-\n", 0o644) }, "allow_list_unreadable"},
		"a link": {func(h *scriptHost) {
			h.remove("etc/machinarchy/executor/allow")
			h.write("elsewhere", oldList, 0o644)
			if err := os.Symlink(filepath.Join(h.root, "elsewhere"), filepath.Join(h.root, "etc/machinarchy/executor/allow")); err != nil {
				h.t.Fatal(err)
			}
		}, "allow_list_unreadable"},
	} {
		for _, mode := range []string{"install", "remove"} {
			old := oldList
			h := newScriptHost(t, &old)
			tc.change(h)
			state, _ := h.prepare(0, mode, sumOf(oldList), sumOf(newList), newList)
			if state != tc.want {
				t.Errorf("%s, %s: %s, want %s", name, mode, state, tc.want)
			}
			if _, err := os.Stat(filepath.Join(h.root, "usr/local/libexec/machinarchy")); !os.IsNotExist(err) {
				t.Errorf("%s, %s: something was written: %v", name, mode, err)
			}
		}
	}
}

// Two runs that were approved for the same list: the second waits for the first,
// finds another list and writes nothing. Without the lock it would write between
// the first one's checks.
func TestRootScriptsRunOneAfterTheOther(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"install", "remove"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			old := oldList
			first := newScriptHost(t, &old)
			first.write("etc/systemd/system/machinarchy-executor.socket", "[Socket]\n", 0o644)
			second := &scriptHost{t: t, root: first.root, onFlock: "echo >ROOT/waits; "}
			second.onFlock = strings.ReplaceAll(second.onFlock, "ROOT", first.root)
			// The first one goes on, after its first check, when the second waits.
			first.onSystemctl = strings.ReplaceAll("case \"$1\" in stop | daemon-reload) echo >ROOT/works; "+
				"i=0; while [ ! -e ROOT/waits ] && [ $i -lt 150 ]; do sleep 0.1; i=$((i + 1)); done; sleep 0.3 ;; esac; ", "ROOT", first.root)

			var firstState string
			var wait sync.WaitGroup
			wait.Go(func() { firstState, _ = first.prepare(0, mode, sumOf(oldList), sumOf(newList), newList) })
			for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(first.root, "works")); err == nil {
					break
				}
				if time.Since(start) > 20*time.Second {
					t.Fatal("the first run did not start")
				}
			}
			const other = oldList + "system.facts\n"
			secondState, _ := second.prepare(0, "install", sumOf(oldList), sumOf(other), other)
			wait.Wait()
			if got, _ := first.list(); got != newList || secondState != "allow_list_changed" || !strings.HasSuffix(firstState, "ed") || firstState == "prepare_failed" {
				t.Fatalf("first %q, second %q, list %q", firstState, secondState, got)
			}
		})
	}
}

// A login of before stays in the group, so it is named (review 151.3, finding 12).
// A directory account can hold a backslash, which echo would expand in sh.
func TestRootScriptNamesOtherMembers(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"install", "remove"} {
		old := oldList
		h := newScriptHost(t, &old)
		h.write("members", "machinarchy-exec:x:990:olddeploy,deploy,CORP\\nadmin,backup\n", 0o644)
		build := testBuild()
		out, _ := h.run(0, quote("sudo", "-n", "sh", "-c", rootScript, "machinarchy-prepare", mode, build.sum, "deploy", "host-1", "a2V5",
			base64.StdEncoding.EncodeToString([]byte(newList)), sumOf(oldList), sumOf(newList), "[Socket]\n", "[Service]\n", build.from(), build.length()), build.archive)
		if got := otherMembers(out); !slices.Equal(got, []string{"olddeploy", `CORP\nadmin`, "backup"}) {
			t.Errorf("%s: others %q in %q", mode, got, out)
		}
	}
}

func (h *scriptHost) remove(name string) {
	h.t.Helper()
	if err := os.Remove(filepath.Join(h.root, name)); err != nil {
		h.t.Fatal(err)
	}
}

func TestRootScriptRemovesEverythingWithoutLinesByHand(t *testing.T) {
	t.Parallel()
	old := oldList
	h := newScriptHost(t, &old)
	if state, _ := h.prepare(0, "remove", sumOf(oldList), resource.NoAllowFile, ""); state != "removed" {
		t.Fatal(state)
	}
	if _, err := os.Stat(filepath.Join(h.root, "etc/machinarchy")); !os.IsNotExist(err) {
		t.Fatalf("the folder is still there: %v", err)
	}
}

func TestLook(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("# note\n", resource.MaxAllowFileBytes/7+1)
	for name, tc := range map[string]struct {
		list   *string
		change func(h *scriptHost)
		want   resource.ExecutorLook
		err    error
	}{
		"list":     {list: ptr(newList), want: resource.NewExecutorLook(false, true, newList)},
		"empty":    {list: ptr(""), want: resource.NewExecutorLook(false, true, "")},
		"no list":  {want: resource.NewExecutorLook(false, false, "")},
		"prepared": {list: ptr(oldList), change: func(h *scriptHost) { h.write("etc/systemd/system/machinarchy-executor.socket", "x", 0o644) }, want: resource.NewExecutorLook(true, true, oldList)},
		"too long": {list: &long, err: ErrAllowListUnreadable},
		"not text": {list: ptr("\xff"), err: ErrAllowListUnreadable},
		"zero":     {list: ptr("a\x00b"), err: ErrAllowListUnreadable},
		"agent":    {change: func(h *scriptHost) { h.write("etc/systemd/system/machinarchy-agent.service", "x", 0o644) }, err: ErrAgentInstalled},
		"a folder": {change: func(h *scriptHost) { h.write("etc/machinarchy/executor/allow/x", "x", 0o644) }, err: ErrAllowListUnreadable},
	} {
		h := newScriptHost(t, tc.list)
		if tc.change != nil {
			tc.change(h)
		}
		out, _ := h.run(0, quote("sh", "-c", lookScript, "machinarchy-look", strconv.Itoa(resource.MaxAllowFileBytes)), nil)
		installer := &Installer{runner: &scriptedRunner{replies: []string{out}}, now: time.Now}
		look, err := installer.Look(context.Background(), &resource.Host{}, &resource.AccessProfileRevision{}, "op")
		if !errors.Is(err, tc.err) || (err == nil && look != tc.want) {
			t.Errorf("%s: %+v, %v (%.200s)", name, look, err, out)
		}
	}
}

func ptr(text string) *string { return &text }

// A list that changes while the script works stays as it is, but by then other
// parts were written: the answer says so and is not the one for "nothing written".
func TestRootScriptSaysWhenTheListChangedLate(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ mode, after, list, spoil string }{
		"install":                 {"install", sumOf(newList), newList, "echo edited >\"LIST\""},
		"remove":                  {"remove", sumOf(newList), newList, "echo edited >\"LIST\""},
		"remove all":              {"remove", resource.NoAllowFile, "", "echo edited >\"LIST\""},
		"install, no longer safe": {"install", sumOf(newList), newList, "echo -rw-rw-rw- >\"ROOT/mode\""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			old := oldList
			h := newScriptHost(t, &old)
			h.write("etc/systemd/system/machinarchy-executor.socket", "[Socket]\n", 0o644)
			// Install reloads systemd, and remove stops the service, between the two checks.
			spoil := strings.NewReplacer("LIST", "/etc/machinarchy/executor/allow", "ROOT", h.root).Replace(tc.spoil)
			h.onSystemctl = "case \"$1\" in stop | daemon-reload) " + spoil + " ;; esac; "
			if state, _ := h.prepare(0, tc.mode, sumOf(oldList), tc.after, tc.list); state != "allow_list_changed_late" {
				t.Errorf("state %q", state)
			}
			want := "edited\n"
			if strings.Contains(tc.spoil, "ROOT") {
				want = oldList
			}
			if got, _ := h.list(); got != want {
				t.Errorf("the list was written: %q", got)
			}
		})
	}
}
