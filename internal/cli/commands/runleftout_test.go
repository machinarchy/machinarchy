package commands_test

import (
	"context"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// mixedFake is a runFake whose server leaves the hosts named agent-* out of a
// program, as it does for hosts reached through an agent.
type mixedFake struct{ *runFake }

const whyAgent = "reached through an agent, which runs capabilities, not programs"

func (m mixedFake) PreviewRun(ctx context.Context, rule api.TargetRule, task string) (*api.TargetSet, error) {
	set, err := m.PreviewTargets(ctx, rule)
	if err != nil || task != "exec.run" {
		return set, err
	}
	all := set.Hosts
	set.Hosts = nil
	for _, host := range all {
		if strings.HasPrefix(host.Metadata.Name, "agent-") {
			set.LeftOut = append(set.LeftOut, api.LeftOutHost{HostID: host.Metadata.ID, DisplayName: host.Metadata.Name, Reason: whyAgent})
			continue
		}
		set.Hosts = append(set.Hosts, host)
	}
	if len(set.LeftOut) > 0 {
		set.TargetsHash = "split-" + set.TargetsHash
	}

	return set, nil
}

// GetOperation adds what the server stores on a run it left hosts out of.
func (m mixedFake) GetOperation(ctx context.Context, id string) (*api.Operation, error) {
	op, err := m.runFake.GetOperation(ctx, id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil && len(m.submits) > 0 && m.submits[0].SkipUnsupported {
		op.Spec.LeftOut = []api.LeftOutHost{{HostID: "h-agent-01", DisplayName: "agent-01", Reason: whyAgent},
			{HostID: "h-agent-02", DisplayName: "agent-02", Reason: whyAgent}}
	}

	return op, err
}

func mixedRun(t *testing.T, c runCfg, args ...string) (*runFake, result) {
	t.Helper()
	fake := newRunFake(append(fleet("web", 2, 3), fleet("agent", 2, 3)...)...)
	fake.script = func(hosts []api.Host) []api.Operation {
		var targets []api.OperationTarget
		for _, host := range hosts {
			if !strings.HasPrefix(host.Metadata.Name, "agent-") {
				targets = append(targets, target(host.Metadata.Name, "Succeeded", exit(0), "up\n", ""))
			}
		}
		return []api.Operation{operation("", "Succeeded", targets...)}
	}
	c.client = mixedFake{fake}

	return fake, runCLI(t, fake, c, args...)
}

func TestRunAsksBeforeItLeavesHostsOut(t *testing.T) {
	fake, got := mixedRun(t, runCfg{terminal: true, stdin: "n\n"}, "run", "--on", "web-*,agent-*", "--", "uptime")
	if got.code == 0 || len(fake.submits) != 0 {
		t.Fatalf("no = %+v, sent %d", got, len(fake.submits))
	}
	for _, want := range []string{"Left out", "agent-01", "agent-02", whyAgent, "Leave 2 hosts out and run on 2 hosts?"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("missing %q in:\n%s", want, got.stderr)
		}
	}

	fake, got = mixedRun(t, runCfg{terminal: true, stdin: "y\n"}, "run", "--on", "web-*,agent-*", "--", "uptime")
	if got.code != 0 || len(fake.submits) != 1 || !fake.submits[0].SkipUnsupported ||
		!strings.HasPrefix(fake.submits[0].ExpectTargetsHash, "split-") {
		t.Fatalf("yes = %+v, sent %+v", got, fake.submits)
	}
	// The result names them again.
	for _, want := range []string{"Left out", "agent-01", "agent-02", whyAgent} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("missing %q in the result:\n%s", want, got.stdout)
		}
	}
}

func TestRunInAScriptRefusesUntilToldToLeaveOut(t *testing.T) {
	for name, c := range map[string]struct {
		cfg  runCfg
		args []string
	}{
		"no terminal":            {runCfg{}, nil},
		"--yes without terminal": {runCfg{}, []string{"--yes"}},
		"--yes on a terminal":    {runCfg{terminal: true}, []string{"--yes"}},
	} {
		args := append(append([]string{"run", "--on", "web-*,agent-*"}, c.args...), "--", "uptime")
		fake, got := mixedRun(t, c.cfg, args...)
		if got.code != 2 || len(fake.submits) != 0 {
			t.Errorf("%s = %+v, sent %d", name, got, len(fake.submits))
		}
		for _, want := range []string{"agent-01", "agent-02", "--skip-unsupported", "Nothing ran"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("%s: missing %q in:\n%s", name, want, got.stderr)
			}
		}
	}

	fake, got := mixedRun(t, runCfg{}, "run", "--on", "web-*,agent-*", "--yes", "--skip-unsupported", "-o", "json", "--", "uptime")
	if got.code != 0 || len(fake.submits) != 1 || !fake.submits[0].SkipUnsupported ||
		!strings.Contains(got.stdout, `"leftOut"`) || !strings.Contains(got.stdout, "agent-02") {
		t.Fatalf("with the flag = %+v, sent %+v", got, fake.submits)
	}
}

func TestRunWithNoHostThatCanRunProgramsIsRefused(t *testing.T) {
	fake, got := mixedRun(t, runCfg{}, "run", "--on", "agent-*", "--yes", "--skip-unsupported", "--", "uptime")
	if got.code == 0 || len(fake.submits) != 0 || !strings.Contains(got.stderr, "agent-01") || !strings.Contains(got.stderr, "Nothing ran") {
		t.Fatalf("only agents = %+v", got)
	}
}

func TestRunWithNothingToLeaveOutDoesNotSayTo(t *testing.T) {
	fake, got := mixedRun(t, runCfg{}, "run", "--on", "web-*", "--yes", "--skip-unsupported", "--", "uptime")
	if len(fake.submits) != 1 || fake.submits[0].SkipUnsupported || strings.Contains(got.stderr, "Left out") {
		t.Fatalf("web only = %+v, sent %+v", got, fake.submits)
	}
}

func TestSkipUnsupportedBelongsToARun(t *testing.T) {
	fake := newRunFake(fleet("web", 1, 3)...)
	got := runCLI(t, fake, runCfg{}, "run", "--skip-unsupported")
	if got.code != 2 {
		t.Fatalf("listing with the flag = %+v", got)
	}
}

// A typed answer to another question does not answer the one about leaving out.
func TestRunAsksAboutLeftOutHostsAfterTheEnvironmentIsTyped(t *testing.T) {
	cfg := runCfg{terminal: true, stdin: "default\nn\n", protected: []string{"default"}}
	fake, got := mixedRun(t, cfg, "run", "--on", "web-*,agent-*", "--", "uptime")
	if got.code == 0 || len(fake.submits) != 0 || !strings.Contains(got.stderr, "Leave 2 hosts out and run on 2 hosts?") {
		t.Fatalf("no = %+v, sent %d", got, len(fake.submits))
	}

	cfg.stdin = "default\ny\n"
	fake, got = mixedRun(t, cfg, "run", "--on", "web-*,agent-*", "--", "uptime")
	if got.code != 0 || len(fake.submits) != 1 || !fake.submits[0].SkipUnsupported {
		t.Fatalf("yes = %+v, sent %d", got, len(fake.submits))
	}
}

// The most hosts a run takes counts those that run, not those left out.
func TestTheHostLimitCountsOnlyWhatRuns(t *testing.T) {
	for name, c := range map[string]struct {
		web, code, sent int
	}{"at the limit": {200, 0, 1}, "over the limit": {201, 2, 0}} {
		fake := newRunFake(append(fleet("web", c.web, 3), fleet("agent", 5, 3)...)...)
		fake.script = func(_ []api.Host) []api.Operation {
			return []api.Operation{operation("", "Succeeded", target("web-01", "Succeeded", exit(0), "up\n", ""))}
		}
		got := runCLI(t, fake, runCfg{client: mixedFake{fake}}, "run", "--on", "web-*,agent-*", "--yes", "--skip-unsupported", "--", "uptime")
		if got.code != c.code || len(fake.submits) != c.sent {
			t.Errorf("%s = %d, sent %d:\n%s", name, got.code, len(fake.submits), got.stderr)
		}
	}
}
