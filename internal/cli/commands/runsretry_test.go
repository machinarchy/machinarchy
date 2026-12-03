package commands_test

import (
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// ADR-072 §3: retry is sent only when asked for, and the CLI says when the
// server did not honor it.
func TestRunRetryFlags(t *testing.T) {
	submit := func(fake *runFake, flags ...string) result {
		args := append([]string{"run", "--on", "tier=web", "--yes"}, flags...)
		return runCLI(t, fake, runCfg{}, append(args, "--", "uptime")...)
	}
	for _, test := range []struct {
		flags []string
		want  *api.RetrySpec
	}{
		{nil, nil},
		{[]string{"--retry", "3"}, &api.RetrySpec{MaxAttempts: 3, BackoffSeconds: 5}},
		{[]string{"--retry", "2", "--retry-backoff", "2m"}, &api.RetrySpec{MaxAttempts: 2, BackoffSeconds: 120}},
	} {
		fake := newRunFake(fleet("web", 3, 1)...)
		got := submit(fake, test.flags...)
		if got.code != 0 || fake.submitCount() != 1 || strings.Contains(got.stderr, "ignored --retry") {
			t.Fatalf("%v = %+v", test.flags, got)
		}
		sent := fake.submits[0].Run.Retry
		if (sent == nil) != (test.want == nil) || (sent != nil && *sent != *test.want) {
			t.Errorf("%v sent %+v, want %+v", test.flags, sent, test.want)
		}
	}

	old := newRunFake(fleet("web", 3, 1)...)
	old.ignoreRetry = true
	if got := submit(old, "--retry", "3"); got.code != 0 || !strings.Contains(got.stderr, "the server ignored --retry") {
		t.Fatalf("older server = %+v", got)
	}

	for _, bad := range [][]string{
		{"--retry", "1"}, {"--retry", "6"}, {"--retry", "0"}, {"--retry-backoff", "10s"},
		{"--retry", "2", "--retry-backoff", "6m"}, {"--retry", "2", "--retry-backoff", "0s"},
		{"--retry", "2", "--detach"}, {"--retry", "2", "--timeout", "1h"},
	} {
		fake := newRunFake(fleet("web", 3, 1)...)
		if got := submit(fake, bad...); got.code != clierr.ExitUsage || fake.submitCount() != 0 {
			t.Errorf("%v = %+v", bad, got)
		}
	}
	capability := newRunFake(fleet("web", 3, 1)...)
	if got := runCLI(t, capability, runCfg{}, "run", "--on", "tier=web", "--yes", "--do", "runtime.info", "--retry", "2"); got.code != clierr.ExitUsage || capability.submitCount() != 0 {
		t.Errorf("capability retry = %+v", got)
	}
}
