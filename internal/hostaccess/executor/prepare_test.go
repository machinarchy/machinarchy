package executor

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type scriptedRunner struct {
	replies  []string
	commands []string
	stdin    []int
}

func (r *scriptedRunner) RunExecutor(_ context.Context, _ *resource.Host, _ *resource.AccessProfileRevision, _, command string, stdin io.Reader) (string, error) {
	r.commands = append(r.commands, command)
	size := 0
	if stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", err
		}
		size = len(data)
	}
	r.stdin = append(r.stdin, size)
	if len(r.replies) == 0 {
		return "", nil
	}
	reply := r.replies[0]
	r.replies = r.replies[1:]
	return reply, nil
}

func testSigner(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func prepareWith(t *testing.T, runner *scriptedRunner, login string, before func(PrepareResult) error) error {
	t.Helper()
	host, err := resource.NewHost(1, 0, "web", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	installer := &Installer{runner: runner, signer: testSigner(t), now: time.Now,
		release: &Release{Version: "0.4.0", builds: map[string]build{"amd64": {sum: strings.Repeat("a", 64), compressed: []byte("build")}}}}
	_, err = installer.Prepare(context.Background(), host, &resource.AccessProfileRevision{}, "op",
		PrepareRequest{LoginUser: login, BeforeSum: resource.NoAllowFile, List: "executor.probe\n",
			AfterSum: sumOf("executor.probe\n"), Before: before})
	return err
}

func TestPrepare(t *testing.T) {
	t.Parallel()
	ready, ok := "arch=amd64\nstate=ready\n", func(PrepareResult) error { return nil }
	refused := errors.New("not audited")
	for name, tc := range map[string]struct {
		replies  []string
		login    string
		before   func(PrepareResult) error
		want     error
		commands int
	}{
		"installed":          {replies: []string{ready, "state=installed\n"}, commands: 2},
		"no sudo":            {replies: []string{"state=sudo_unavailable\n"}, want: ErrSudoUnavailable, commands: 1},
		"no systemd":         {replies: []string{"state=systemd_unavailable\n"}, want: ErrNoSystemd, commands: 1},
		"platform":           {replies: []string{"state=platform_unsupported\n"}, want: ErrUnsupported, commands: 1},
		"checksum":           {replies: []string{ready, "state=upload_corrupt\n"}, want: ErrChecksumMismatch, commands: 2},
		"step failed":        {replies: []string{ready, "state=prepare_failed\n"}, want: ErrPrepareFailed, commands: 2},
		"list changed":       {replies: []string{ready, "state=allow_list_changed\n"}, want: ErrAllowListChanged, commands: 2},
		"list changed later": {replies: []string{ready, "state=allow_list_changed_late\n"}, want: ErrAllowListChangedLate, commands: 2},
		"list unsafe":        {replies: []string{ready, "state=allow_list_unreadable\n"}, want: ErrAllowListUnreadable, commands: 2},
		"no answer":          {replies: []string{ready, ""}, want: ErrPrepareUnknown, commands: 2},
		"not audited":        {replies: []string{ready}, before: func(PrepareResult) error { return refused }, want: refused, commands: 1},
		"login injected":     {login: "x; reboot", want: domain.ErrInvalidInput},
		"login option":       {login: "-G", want: domain.ErrInvalidInput},
	} {
		runner := &scriptedRunner{replies: tc.replies}
		if tc.login == "" {
			tc.login = "deploy"
		}
		if tc.before == nil {
			tc.before = ok
		}
		if err := prepareWith(t, runner, tc.login, tc.before); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if len(runner.commands) != tc.commands {
			t.Errorf("%s: %d commands, want %d", name, len(runner.commands), tc.commands)
		}
		if len(runner.commands) == 2 && (!strings.HasPrefix(runner.commands[1], "'sudo' '-n' 'sh' '-c' ") || runner.stdin[1] == 0) {
			t.Errorf("%s: root command %.40s with %d bytes", name, runner.commands[1], runner.stdin[1])
		}
	}
}

func TestPrepareScriptsParse(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{"look": lookScript, "probe": probeScript, "root": rootScript} {
		command := exec.Command("sh", "-n")
		command.Stdin = strings.NewReader(script)
		if out, err := command.CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", name, err, out)
		}
	}
}
