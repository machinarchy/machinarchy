package resource

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const byHand = "# mine\n\n config.observe file /etc/motd \nconfig.apply file /etc/motd\t\n#executor.probe\n"

func fromAssignment(lines ...string) []AllowLine {
	out := make([]AllowLine, len(lines))
	for i, line := range lines {
		out[i] = AllowLine{Line: line, From: AllowFromAssignment}
	}
	return out
}

// Whatever hosts prepare does, what a person wrote is the same bytes afterwards
// (ADR-133 §4).
func TestAllowFileKeepsWhatPeopleWrote(t *testing.T) {
	t.Parallel()
	const line = "config.apply file /etc/nginx/nginx.conf"
	list := byHand
	step := func(name string, add []AllowLine, drop []string, remove bool) PrepareList {
		t.Helper()
		change, err := NewPrepareList(NewExecutorLook(true, true, list), add, drop, remove)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		after, exists := change.after(remove)
		if !exists || !strings.HasPrefix(after, byHand) || allowSum(after) != change.AfterSum {
			t.Fatalf("%s: %q", name, after)
		}
		list = after
		return change
	}
	first := step("first", append(fromAssignment(line, "config.apply file /etc/motd", line), AllowLine{Line: "executor.probe", From: AllowFromPerson}), nil, false)
	if len(first.Add) != 2 || len(first.Keep) != 2 || first.Keep[0] != (AllowLine{Line: "config.observe file /etc/motd", From: allowByHand}) {
		t.Fatalf("%+v", first)
	}
	want := byHand + allowBegin + "\n# from assignments\n" + line + "\n# added with --allow\nexecutor.probe\n" + allowEnd + "\n"
	if list != want {
		t.Fatalf("got\n%s\nwant\n%s", list, want)
	}
	// Somebody writes below the block; that stays too.
	list += "# below\nsystem.facts"
	if again := step("again", nil, nil, false); again.Changes() || again.BeforeSum != again.AfterSum || list != want+"# below\nsystem.facts" {
		t.Fatalf("a run without lines changed the list: %q", list)
	}
	step("more", fromAssignment("config.observe service nginx.service"), nil, false)
	step("drop", nil, []string{line, "config.observe service nginx.service"}, false)
	if strings.Contains(list, "nginx") || !strings.Contains(list, "executor.probe\n"+allowEnd) || !strings.HasSuffix(list, "# below\nsystem.facts") {
		t.Fatalf("after drop: %q", list)
	}
	removed := step("remove", nil, nil, true)
	if list != byHand+"# below\nsystem.facts" || len(removed.Drop) != 1 {
		t.Fatalf("after remove: %q", list)
	}
}

// A comment is somebody's too: taking the service away leaves a file that has
// nothing else (ADR-133 §4). Only white space is nobody's.
func TestRemoveKeepsComments(t *testing.T) {
	t.Parallel()
	block := allowBegin + "\nexecutor.probe\n" + allowEnd + "\n"
	for before, want := range map[string]string{
		"# ask the web team first\n" + block: "# ask the web team first\n",
		block + "# below":                    "# below",
		allowBegin + "\n# a note\n" + block:  allowBegin + "\n# a note\n",
		" \n\t\n" + block + "\n":             "",
		block:                                "",
		"":                                   "",
		allowReplaced:                        "",
	} {
		change, err := NewPrepareList(NewExecutorLook(true, true, before), nil, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		after, exists := change.after(true)
		if exists != (want != "") || exists && after != want || exists != (change.AfterSum != NoAllowFile) {
			t.Errorf("%q: %q, %v", before, after, exists)
		}
	}
}

func TestAllowFileEdges(t *testing.T) {
	t.Parallel()
	block := allowBegin + "\nexecutor.probe\n" + allowEnd + "\n"
	for name, tc := range map[string]struct {
		text         string
		hand, ours   int
		withOneAdded string
	}{
		"empty":              {text: "", withOneAdded: allowBegin + "\n# from assignments\nsystem.facts\n" + allowEnd + "\n"},
		"no last newline":    {text: "executor.probe", hand: 1, withOneAdded: "executor.probe\n" + allowBegin + "\n# from assignments\nsystem.facts\n" + allowEnd + "\n"},
		"old header":         {text: allowReplaced + "executor.probe\n", hand: 1},
		"block":              {text: block, ours: 1},
		"block, no newline":  {text: strings.TrimSuffix(block, "\n"), ours: 1},
		"no end":             {text: allowBegin + "\nexecutor.probe\n", hand: 1},
		"no begin":           {text: "executor.probe\n" + allowEnd + "\n", hand: 1},
		"mark in a line":     {text: "x " + block, hand: 2},
		"end before begin":   {text: allowEnd + "\n" + allowBegin + "\nexecutor.probe\n", hand: 1},
		"a note in it":       {text: allowBegin + "\n# keep this\nexecutor.probe\n" + allowEnd + "\n", hand: 1},
		"a damaged one more": {text: allowBegin + "\nexecutor.probe\n" + block, hand: 1, ours: 1},
	} {
		file := ParseAllowFile(tc.text)
		if len(file.ByHand()) != tc.hand || len(file.Ours()) != tc.ours {
			t.Errorf("%s: by hand %q, ours %q", name, file.ByHand(), file.Ours())
		}
		after := file.With(fromAssignment("system.facts"), nil).String()
		if tc.withOneAdded != "" && after != tc.withOneAdded {
			t.Errorf("%s: %q", name, after)
		}
		// Reading it again finds the same lines, whatever the file was like.
		again := ParseAllowFile(after)
		if len(again.ByHand()) != tc.hand || len(again.Ours()) != tc.ours+1 || again.String() != after {
			t.Errorf("%s: read again: by hand %q, ours %q", name, again.ByHand(), again.Ours())
		}
	}
}

func TestCheckAllowLine(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"executor.probe", "system.facts", "config.apply file /etc/motd", "config.observe directory /etc/my app",
		"config.apply package nginx", "config.apply service nginx.service", "config.apply user deploy", "config.apply group docker"} {
		if err := CheckAllowLine(line); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
	for _, line := range []string{"", " executor.probe", "executor.probe ", "a\nexec.run", "a\x00", "\xff", "# x", "$(id)",
		"config.apply", "config.observe", "exec.run", "executor.upgrade", "executor.prepare", "executor.look", "executor.probe now",
		"config.apply file", "config.apply file ", "config.apply file /etc/", "config.apply file /", "config.apply directory /etc/x/",
		"config.apply file etc/motd", "config.apply file /etc/../root/x", "config.apply file /etc//motd", "config.apply  file /etc/motd",
		"config.apply cron x", "config.apply service nginx", "config.apply group a b", "config.apply file /etc/mo\u200btd", "config.apply file /etc/\u202emotd",
		"config.apply file /etc/mo\u2028td", "config.apply file /etc/mo\u2029td", "config.apply file /etc/mo\U000e0041td", "config.apply file /" + strings.Repeat("a", 5000),
		"config.apply file /etc/mo\u3164td", "config.apply file /etc/mo\u115ftd", "config.apply file /etc/mo\uffa0td", "config.apply file /etc/mo\u034ftd",
		"config.apply file /etc/mo\u17b4td", "config.apply file /etc/mo\u180btd", "config.apply file /etc/mo\u2800td", "config.apply file /etc/mo\ufe0ftd",
		"config.apply file /etc/mo\U000e0100td"} {
		if err := CheckAllowLine(line); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestAmountsToRoot(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]bool{
		"config.apply group sudo": true, "config.apply group web": false, "config.observe group sudo": false,
		"config.apply file /etc/sudoers.d/x": true, "config.apply directory /etc/systemd": true, "config.apply file /etc/": true,
		"config.apply file /etc/motd": false, "config.apply file /etc/sudoers.dx": false, "exec.run": true, "executor.probe": false,
		"config.apply directory /etc": true, "config.apply directory /usr": true, "config.apply directory /etc/nginx": false, "config.apply file /etcetera": false,
		"config.apply file /etc/init.d/x": true, "config.apply file /etc/apt/apt.conf.d/x": true, "config.apply file /etc/logrotate.d/x": true,
		"config.apply file /etc/update-motd.d/x": true, "config.apply file /etc/modprobe.d/x": true, "config.apply file /usr/lib/x.so": true,
		"config.apply file /usr/libexec/x": true, "config.apply file /etc/sudo.conf": true, "config.apply file /etc/anacrontab": true,
		"config.apply file /etc/bashrc": true, "config.apply group incus-admin": true,
		"config.apply file /root/.ssh/authorized_keys": true, "config.apply directory /root": true, "config.apply file /srv/root/x": false,
	} {
		if got := AmountsToRoot(line); got != want {
			t.Errorf("%q: %v", line, got)
		}
	}
}

func TestNewPrepareListRefuses(t *testing.T) {
	t.Parallel()
	block := "system.facts\n" + allowBegin + "\nexecutor.probe\n" + allowEnd + "\n"
	many := make([]AllowLine, MaxPrepareLines+1)
	for i := range many {
		many[i] = AllowLine{Line: "config.apply file /etc/f" + strings.Repeat("x", i), From: AllowFromPerson}
	}
	for name, tc := range map[string]struct {
		list string
		add  []AllowLine
		drop []string
		says string
	}{
		"dropped by hand": {list: block, drop: []string{"system.facts"}, says: "by hand"},
		"added, dropped":  {list: block, add: fromAssignment("executor.probe"), drop: []string{"executor.probe"}, says: "both added"},
		"no source":       {add: []AllowLine{{Line: "executor.probe"}}, says: "comes from"},
		"too many":        {add: many, says: "at most 256"},
		"too large":       {list: strings.Repeat("# note\n", MaxAllowFileBytes/7), add: fromAssignment("executor.probe"), says: "larger than"},
	} {
		if _, err := NewPrepareList(NewExecutorLook(true, true, tc.list), tc.add, tc.drop, false); !errors.Is(err, ErrInvalidResource) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestExecutorLookOutput(t *testing.T) {
	t.Parallel()
	for _, look := range []ExecutorLook{NewExecutorLook(true, true, byHand), NewExecutorLook(false, false, ""), NewExecutorLook(true, true, "")} {
		raw, err := json.Marshal(look)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := ParseExecutorLook(string(raw)); err != nil || got != look {
			t.Errorf("%+v, %v", got, err)
		}
	}
	for _, output := range []string{"", "{}", `{"service":true,"list":"exec.run","sum":"none"}`, `{"service":true,"list":"x","sum":"` + allowSum("y") + `"}`} {
		if _, err := ParseExecutorLook(output); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", output, err)
		}
	}
}

// executor.prepare is made by the controller, is held for approval whatever the
// settings say, and carries lists that were not changed on their way.
func TestExecutorPrepareTask(t *testing.T) {
	t.Parallel()
	ids := make([]ID, 4)
	for i := range ids {
		id, err := NewResourceID()
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	list, err := NewPrepareList(NewExecutorLook(true, true, byHand), fromAssignment("config.apply group sudo"), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	list.Hosts, list.Login = []ID{ids[2]}, PrepareLogin{User: "deploy", Profile: ids[3], Revision: 1}
	task := func(change func(*PrepareInput)) TaskSpec {
		input := PrepareInput{Profile: ids[0], Look: ids[1], Lists: []PrepareList{list}}
		if change != nil {
			change(&input)
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return TaskSpec{Name: TaskExecutorPrepare, Input: raw, TimeoutSeconds: 60}
	}
	d, err := task(nil).Definition()
	if err != nil || !d.Elevation || !d.Internal || !d.OwnerOnly || d.Privileged || d.ReadOnly || d.Retry || d.Concurrency || d.ExecutionPolicy {
		t.Fatalf("%+v, %v", d, err)
	}
	if !task(nil).NeedsApproval(domain.RunApprovalPolicy{}, 1) {
		t.Fatal("not held for approval")
	}
	got, err := task(nil).Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if err := got.validate(0, nil); err != nil {
		t.Fatal(err)
	}
	if err := got.validate(0, &RetrySpec{MaxAttempts: 2, BackoffSeconds: 5}); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("retry: %v", err)
	}
	input, err := got.PrepareInput()
	if err != nil {
		t.Fatal(err)
	}
	change, after, exists, ok := input.ForHost(ids[2])
	if !ok || !exists || allowSum(after) != change.AfterSum || !change.Add[0].Root {
		t.Fatalf("%+v %q", change, after)
	}
	if _, _, _, ok := input.ForHost(ids[3]); ok {
		t.Fatal("a change for another host")
	}
	for name, change := range map[string]func(*PrepareInput){
		"no profile":       func(i *PrepareInput) { i.Profile = "" },
		"no look":          func(i *PrepareInput) { i.Look = "../x" },
		"no list":          func(i *PrepareInput) { i.Lists = []PrepareList{} },
		"no host":          func(i *PrepareInput) { i.Lists[0].Hosts = nil },
		"no login":         func(i *PrepareInput) { i.Lists[0].Login = PrepareLogin{} },
		"no login name":    func(i *PrepareInput) { i.Lists[0].Login.User = " " },
		"no login entry":   func(i *PrepareInput) { i.Lists[0].Login.Profile = "" },
		"no sudo login":    func(i *PrepareInput) { i.Access = &PrepareAccess{Name: "sudo", Revision: 1} },
		"no sudo entry":    func(i *PrepareInput) { i.Access = &PrepareAccess{User: "admin", Revision: 1} },
		"no sudo version":  func(i *PrepareInput) { i.Access = &PrepareAccess{Name: "sudo", User: "admin"} },
		"no login version": func(i *PrepareInput) { i.Lists[0].Login.Revision = 0 },
		"a host twice":     func(i *PrepareInput) { i.Lists[0].Hosts = []ID{ids[2], ids[2]} },
		"another before":   func(i *PrepareInput) { i.Lists[0].Before = "exec.run\n" },
		"another after":    func(i *PrepareInput) { i.Lists[0].AfterSum = allowSum("exec.run\n") },
		"a hidden line":    func(i *PrepareInput) { i.Lists[0].Keep = i.Lists[0].Keep[1:] },
		"a hidden warning": func(i *PrepareInput) { i.Lists[0].Add = fromAssignment("config.apply group sudo") },
		"a line never added": func(i *PrepareInput) {
			i.Lists[0].Add = []AllowLine{{Line: "exec.run", From: AllowFromPerson, Root: true}}
		},
		"remove that adds": func(i *PrepareInput) { i.Remove = true },
		"too many hosts": func(i *PrepareInput) {
			for range MaxPrepareHosts {
				id, err := NewResourceID()
				if err != nil {
					t.Fatal(err)
				}
				i.Lists[0].Hosts = append(i.Lists[0].Hosts, id)
			}
		},
	} {
		if _, err := task(change).Normalized(); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, raw := range []string{string(got.Input) + "{}", strings.Replace(string(got.Input), "{", `{"sudo":"x",`, 1)} {
		if _, err := (TaskSpec{Name: TaskExecutorPrepare, Input: json.RawMessage(raw)}).Normalized(); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%.20s: %v", raw, err)
		}
	}
}

// An older command replaced the whole list. Its task is refused, and one that is
// stored stays readable.
func TestExecutorPrepareOutdated(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"profile":"p","allow":["executor.probe"]}`, `{"profile":"p","allow":null,"remove":true}`, `{"profile":"p","remove":true}`} {
		task := TaskSpec{Name: TaskExecutorPrepare, TimeoutSeconds: 300, Input: json.RawMessage(raw)}
		if _, err := task.Normalized(); !errors.Is(err, ErrPrepareOutdated) {
			t.Errorf("%s: %v", raw, err)
		}
		if _, err := task.PrepareInput(); !errors.Is(err, ErrPrepareOutdated) {
			t.Errorf("%s: %v", raw, err)
		}
		if err := task.validate(0, nil); err != nil {
			t.Errorf("stored %s: %v", raw, err)
		}
	}
}

// A run of a version with other rules (marks, refused characters, which file
// stays) is not started, and does not make the history unreadable.
func TestExecutorPrepareOfOtherRules(t *testing.T) {
	t.Parallel()
	id := ID("0a0a0a0a-1111-4111-8111-111111111111")
	for name, change := range map[string]func(*PrepareList){
		"a line without its mark": func(l *PrepareList) { l.Add[0].Root = false },
		"a line refused now":      func(l *PrepareList) { l.Add[0].Line = "config.apply file /etc/mo\u3164td" },
		"another file at the end": func(l *PrepareList) { l.AfterSum = NoAllowFile },
	} {
		list, err := NewPrepareList(NewExecutorLook(true, true, byHand), fromAssignment("config.apply group sudo"), nil, false)
		if err != nil {
			t.Fatal(err)
		}
		list.Hosts, list.Login = []ID{id}, PrepareLogin{User: "deploy", Profile: id, Revision: 1}
		change(&list)
		raw, err := json.Marshal(PrepareInput{Profile: id, Look: id, Lists: []PrepareList{list}})
		if err != nil {
			t.Fatal(err)
		}
		task := TaskSpec{Name: TaskExecutorPrepare, TimeoutSeconds: 300, Input: raw}
		if err := task.validate(0, nil); err != nil {
			t.Errorf("%s: stored: %v", name, err)
		}
		if _, err := task.PrepareInput(); !errors.Is(err, ErrPrepareOutdated) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := task.Normalized(); !errors.Is(err, ErrPrepareOutdated) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
