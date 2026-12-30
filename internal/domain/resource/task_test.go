package resource

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestTaskTableEntries(t *testing.T) {
	for _, name := range []string{TaskExecRun, "system.facts", "runtime.info", "service.status", "system.packages", "service.control", "executor.probe", "config.observe", "config.apply", "future.thing"} {
		d, err := (TaskSpec{Name: name}).Definition()
		if err != nil || len(d.Connectors) == 0 || d.MaxTimeoutSeconds <= 0 {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
		// Only the program run over SSH is under the execution policy.
		if isRun := name == TaskExecRun; d.Command != isRun || d.ExecutionPolicy != isRun || d.Concurrency != isRun || d.Retry != isRun {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

// Privilege is a property of the task name, never of its input, and only the
// controller's own table grants it (ADR-075 §4).
func TestPrivilegedTasks(t *testing.T) {
	for name, want := range map[string]bool{
		TaskExecRun: false, "system.facts": false, "service.control": false, "future.thing": false, "executor.probe": true, "config.observe": true, "config.apply": true,
	} {
		task := TaskSpec{Name: name, Input: json.RawMessage(`{"privileged":true}`)}
		if task.Privileged() != want {
			t.Errorf("%s: privileged = %v", name, !want)
		}
	}
	probe, err := (TaskSpec{Name: "executor.probe"}).Definition()
	if err != nil || probe.ReadOnly || probe.Command || probe.Retry || probe.Concurrency {
		t.Fatalf("executor.probe: %+v, %v", probe, err)
	}
	for _, name := range []string{"executor.upgrade", "executor.anything"} {
		if _, err := (TaskSpec{Name: name}).Definition(); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestExecTaskInput(t *testing.T) {
	hostID, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	build := func(input string) (*Operation, error) {
		return NewOperation(1, ActorRef{UserID: 1}, OperationSpec{Concurrency: 1,
			Targets: []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}},
			Task:    TaskSpec{Name: TaskExecRun, Input: json.RawMessage(input), TimeoutSeconds: 10}}, time.Now())
	}
	// What is stored, checked and run is the canonical form.
	op, err := build(`{ "argv": ["rm"], "ARGV": ["uptime"] }`)
	if err != nil || string(op.Spec.Task.Input) != `{"argv":["uptime"]}` || op.Spec.Task.Argv()[0] != "uptime" {
		t.Fatalf("canonical input = %v, %v", op, err)
	}
	for name, input := range map[string]string{
		"none":           ``,
		"no argv":        `{}`,
		"unknown member": `{"argv":["uptime"],"shell":true}`,
		"two values":     `{"argv":["uptime"]}{}`,
		"not an object":  `["uptime"]`,
		"control byte":   `{"argv":["echo","a\u0000b"]}`,
		"too long":       `{"argv":["echo","` + strings.Repeat("a", MaxOperationArgvBytes) + `"]}`,
	} {
		if _, err := build(input); !errors.Is(err, ErrInvalidResource) && !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestTaskApprovalAndPolicy(t *testing.T) {
	run := func(argv ...string) TaskSpec { return ExecTask(argv, false, 30) }
	named := func(name string) TaskSpec { return TaskSpec{Name: name} }
	byCount := domain.RunApprovalPolicy{MinTargets: 2}
	list := func(entries ...string) domain.RunApprovalPolicy { return domain.RunApprovalPolicy{Programs: entries} }
	for _, tc := range []struct {
		policy  domain.RunApprovalPolicy
		task    TaskSpec
		targets int
		want    bool
	}{
		{domain.RunApprovalPolicy{}, run("rm", "-rf", "/"), 200, false},
		{byCount, run("uptime"), 3, true},
		{byCount, run("uptime"), 2, false},
		{list("systemctl"), run("systemctl", "stop", "x"), 1, true},
		{list("reboot"), run("/usr/sbin/reboot"), 1, true},
		{list("rm"), run("rmdir", "x"), 1, false},
		{list("exec.run"), run("uptime"), 1, true},
		{domain.RunApprovalPolicy{}, named("service.control"), 100, false},
		{byCount, named("service.control"), 3, true},
		{byCount, named("service.control"), 2, false},
		{byCount, named("future.thing"), 3, true},
		{byCount, named("runtime.info"), 100, false},
		{byCount, named("system.facts"), 100, false},
		{byCount, named("system.packages"), 100, false},
		{byCount, named("service.status"), 100, false},
		{list("service.status"), named("service.status"), 1, true},
		{list("control"), named("service.control"), 100, false}, // exact name only
	} {
		if got := tc.task.NeedsApproval(tc.policy, tc.targets); got != tc.want {
			t.Errorf("%+v %s %s on %d = %v, want %v", tc.policy, tc.task.Name, tc.task.Input, tc.targets, got, tc.want)
		}
	}

	var nothing domain.ExecutionPolicy
	if err := run("uptime").CheckPolicy(nothing); !errors.Is(err, domain.ErrExecutionNotAllowed) {
		t.Errorf("a program with execution disabled: %v", err)
	}
	if err := named("service.control").CheckPolicy(nothing); err != nil {
		t.Errorf("a capability with execution disabled: %v", err)
	}
	if err := named("exec.shell").CheckPolicy(nothing); !errors.Is(err, ErrInvalidResource) {
		t.Errorf("a reserved name: %v", err)
	}
}

// A program that starts another one must not take it past the program list.
func TestApprovalLooksBehindWrappers(t *testing.T) {
	policy := domain.RunApprovalPolicy{Programs: []string{"systemctl"}}
	for line, want := range map[string]bool{
		"sudo -n systemctl restart nginx.service":      true,
		"/usr/bin/sudo -u root /bin/systemctl stop x":  true,
		"sudo -nu root -- systemctl stop x":            true,
		"sudo --user=root LANG=C systemctl stop x":     true,
		"doas -u root systemctl stop x":                true,
		"env A=B -u HOME systemctl stop x":             true,
		"nice -n 5 systemctl stop x":                   true,
		"nice -10 systemctl stop x":                    true,
		"ionice -c 2 -n 7 systemctl stop x":            true,
		"timeout -k 5 30s systemctl stop x":            true,
		"timeout --signal=KILL 30 systemctl stop x":    true,
		"nohup systemctl stop x":                       true,
		"setsid -w systemctl stop x":                   true,
		"xargs -r -n 1 systemctl stop":                 true,
		"systemd-run -p A=B --wait systemctl stop x":   true,
		"busybox systemctl stop x":                     true,
		"time -p systemctl stop x":                     true,
		"sudo env A=B timeout 5 nice systemctl stop x": true,
		// What cannot be told waits.
		"sh -c uptime":                                              true,
		"/bin/bash -lc uptime":                                      true,
		"sudo sh -c uptime":                                         true,
		"busybox sh -c uptime":                                      true,
		"su -c uptime root":                                         true,
		"su root --command=uptime":                                  true,
		"runuser -u www uptime":                                     true,
		"env -S uptime":                                             true,
		"sudo --made-up uptime":                                     true,
		"sudo -Z uptime":                                            true,
		"timeout --sig KILL 5 uptime":                               true,
		"xargs -I {} {} now":                                        true,
		"env -- - systemctl stop x":                                 true,
		"sudo env -- - A=1 systemctl stop x":                        true,
		"xargs --max-lines systemctl":                               true,
		"sudo -s re$zzboot":                                         true,
		"sudo -i $SHELL -c reboot":                                  true,
		"systemd-run -E X=systemctl env $X":                         true,
		"systemd-run -p ExecStartPre=/usr/sbin/reboot true":         true,
		"systemd-run --property=ExecStopPost=/usr/sbin/reboot true": true,
		"systemd-run -qpExecStartPre=/bin/true true":                true,
		"tcsh -c uptime":                                            true,
		"fish --command=uptime":                                     true,
		"fish -Creboot":                                             true,
		"busybox hush -c uptime":                                    true,
		"rbash -c uptime":                                           true,
		"xargs -I {} sudo {} stop x":                                true,
		"xargs -a /tmp/f sudo":                                      true,
		"xargs env":                                                 true,
		"xargs -a /tmp/f nice":                                      true,
		"xargs sh":                                                  true,
		"env -- A=B systemctl stop x":                               true,
		"xargs -I {} ls {}":                                         false,
		"xargs uptime":                                              false,
		"systemd-run --shell":                                       true,
		"sudo -s":                                                   true,
		// What is told and not listed starts at once.
		"sudo -n uptime":           false,
		"timeout -k 5 30s uptime":  false,
		"env":                      false,
		"sudo -v":                  false,
		"sh /opt/backup.sh":        false,
		"sudo -u systemctl uptime": false,
		"echo sudo systemctl":      false,
	} {
		task := ExecTask(strings.Fields(line), false, 30)
		if got := task.NeedsApproval(policy, 1); got != want {
			t.Errorf("%q waits = %v, want %v", line, got, want)
		}
		// Without a program list nothing changes.
		if task.NeedsApproval(domain.RunApprovalPolicy{MinTargets: 2}, 1) {
			t.Errorf("%q waits without a program list", line)
		}
	}
	listed := domain.RunApprovalPolicy{Programs: []string{"sudo"}}
	if !ExecTask([]string{"sudo", "uptime"}, false, 30).NeedsApproval(listed, 1) {
		t.Error("listing sudo itself no longer holds sudo")
	}
}

func TestTaskRedaction(t *testing.T) {
	run := ExecTask([]string{"mysql", "-pS3cret"}, true, 30).Redacted()
	if string(run.Input) != `{"detach":true}` || !run.Detached() || run.Argv() != nil || run.TimeoutSeconds != 30 {
		t.Errorf("redacted run = %+v %s", run, run.Input)
	}
	other := TaskSpec{Name: "service.control", Input: json.RawMessage(`{"token":"s"}`), TimeoutSeconds: 5}.Redacted()
	if other.Input != nil || other.Name != "service.control" {
		t.Errorf("redacted capability = %+v", other)
	}
}

// Configuration tasks are the controller's own, take a configv1.TaskInput and
// are bounded by what both transports carry (ADR-078 §2).
func TestConfigurationTasks(t *testing.T) {
	for name, readOnly := range map[string]bool{"config.observe": true, "config.apply": false} {
		d, err := (TaskSpec{Name: name}).Definition()
		if err != nil || !d.Internal || !d.Privileged || !d.ConfigItems || d.ReadOnly != readOnly || d.Retry || d.Command {
			t.Fatalf("%s: %+v, %v", name, d, err)
		}
	}
	if _, err := (TaskSpec{Name: "config.other"}).Definition(); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("config.other: %v", err)
	}
	hostID, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	build := func(name, input string) (*Operation, error) {
		return NewOperation(1, ActorRef{UserID: 1}, OperationSpec{
			Targets: []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}},
			Task:    TaskSpec{Name: name, Input: json.RawMessage(input)}}, time.Now())
	}
	key := `"fingerprintKey":"` + strings.Repeat("A", 43) + `="`
	item := func(id, extra, content string) string {
		return `{"id":"` + id + `","type":"file","spec":{"path":"/etc/` + id + `","content":"` + content + `"}` + extra + `}`
	}
	input := func(items ...string) string { return `{` + key + `,"items":[` + strings.Join(items, ",") + `]}` }
	fingerprint := `,"fingerprint":"sha256:` + strings.Repeat("a", 64) + `"`
	if _, err := build("config.observe", input(item("a", "", "x"))); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := build("config.apply", input(item("a", fingerprint, "x"))); err != nil {
		t.Fatalf("apply: %v", err)
	}
	large := strings.Repeat("a", 30<<10)
	for label, tc := range map[string][2]string{
		"no input":                  {"config.observe", ``},
		"empty object":              {"config.observe", `{}`},
		"not JSON":                  {"config.observe", `{`},
		"observe with fingerprint":  {"config.observe", input(item("a", fingerprint, "x"))},
		"apply without fingerprint": {"config.apply", input(item("a", "", "x"))},
		"over the transport bound":  {"config.observe", input(item("a", "", large), item("b", "", large), item("c", "", large))},
		// Each < is sent as six bytes, which the bound counts.
		"over the bound once encoded": {"config.observe", input(item("a", "", strings.Repeat("<", 12<<10)))},
	} {
		if _, err := build(tc[0], tc[1]); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", label, err)
		}
	}
}
