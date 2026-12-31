package commands_test

import (
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands"
)

// The reasons for a place where Tab offers nothing.
const (
	invented = "the person makes it up"
	amount   = "a number, a time or a pattern of one"
	asksMore = "it exists on the server, but offering it costs a request this Tab did not make before (114.4)"
)

// nothingForFlags are the flags, on any command, where Tab offers nothing.
// Flags of a number or a duration are not listed.
var nothingForFlags = map[string]string{
	"access-name": invented, "action": invented, "address": invented, "agent-url": invented, "change-note": invented,
	"confirm": invented, "confirm-env": invented, "cron": invented, "description": invented, "email": invented, "git-repository": invented, "git-rev": invented,
	"idempotency-key": invented, "input-json": invented, "name": invented, "on-service": invented, "param": invented, "reason": invented,
	"ca-fingerprint": invented, "review-url": invented, "reviewed-by": invented, "url": invented, "service": invented, "tag": invented, "time-zone": invented,
	"user": invented, "username": invented, "allow": invented, "old-key-id": invented,

	"concurrency": amount, "expires": amount, "forget-after": amount, "groups": amount, "request-timeout": amount, "retry-backoff": amount,
	"starting-deadline": amount, "timeout": amount, "until": amount, "wait-timeout": amount, "revision": amount, "to": amount,

	"agent-id": asksMore, "configuration": asksMore, "environment": asksMore, "fingerprint": asksMore, "from-run": asksMore,
	"id": asksMore, "plan": asksMore, "step": asksMore, "template": asksMore, "trust-fingerprint": asksMore,
}

// nothingFor are single places where Tab offers nothing.
var nothingFor = map[string]string{
	"hosts import --access":       asksMore,
	"hosts prepare --drop":        asksMore,
	"tokens create --env":         asksMore,
	"assignments create --on":     asksMore,
	"assignments update --on":     asksMore,
	"schedules create --on":       asksMore,
	"schedules update --on":       asksMore,
	"workflows start --on":        asksMore,
	"workflows start --group":     asksMore,
	"assignments pause --host":    asksMore,
	"assignments pause --from":    amount,
	"assignments promote --from":  asksMore,
	"compliance report --host":    asksMore,
	"assignments create --except": asksMore,
	"assignments update --except": asksMore,
	"schedules create --except":   asksMore,
	"schedules update --except":   asksMore,
	"workflows start --except":    asksMore,

	// Arguments.
	"access add": invented, "assignments create": invented, "configs create": invented, "envs add": invented, "hosts add": invented,
	"hosts groups create": invented, "hosts join-tokens create": invented, "members add": invented, "members invite": invented, "policies create": invented,
	"runtime-config allow": invented, "schedules create": invented, "secret create": invented, "templates create": invented,
	"tokens create": invented, "workflows create": invented,
	"assignments plans": asksMore, "assignments rollout": asksMore, "compliance packs": asksMore, "compliance report": asksMore,
	"hosts agent-tokens": asksMore, "hosts drift": asksMore, "hosts packages": asksMore, "hosts prepare": asksMore, "hosts relationships delete": asksMore,
	"members": asksMore, "policies": asksMore, "rights": asksMore, "files show": asksMore, "secret": asksMore, "templates": asksMore, "sessions end": asksMore, "tokens revoke": asksMore, "workflows": asksMore,
}

// cutLast cuts the last word of text off.
func cutLast(text string) (before, last string, found bool) {
	i := strings.LastIndex(text, " ")
	if i < 0 {
		return "", text, false
	}

	return text[:i], text[i+1:], true
}

func offersNothing(complete cobra.CompletionFunc) bool {
	return complete == nil || reflect.ValueOf(complete).Pointer() == reflect.ValueOf(cobra.NoFileCompletions).Pointer()
}

// Every command and flag has a completion, takes a file, or is listed above
// with a reason, and never falls back to the names of files (114.4).
func TestTabHasAnAnswerEverywhere(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{Groups: commands.DefaultGroups()})
	used := map[string]bool{}
	listed := func(place string) bool {
		// An argument is also covered by the entry of a command above it.
		for name := place; name != ""; name, _, _ = cutLast(name) {
			if nothingFor[name] != "" {
				used[name] = true

				return true
			}
			if strings.Contains(place, " --") {
				return false
			}
		}

		return false
	}
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		path := strings.TrimPrefix(command.CommandPath(), "machinarchy ")
		if command.ValidArgsFunction == nil && len(command.ValidArgs) == 0 {
			t.Errorf("%s: an argument falls back to files", path)
		}
		takesArguments := (command.HasParent() && command.Args == nil) || slices.ContainsFunc([]int{1, 2, 3}, func(n int) bool {
			return command.Args != nil && command.Args(command, slices.Repeat([]string{"x"}, n)) == nil
		})
		if takesArguments && offersNothing(command.ValidArgsFunction) && !listed(path) {
			t.Errorf("%s: the argument has no completion and no reason", path)
		}
		check := func(flag *pflag.Flag) {
			_, file := flag.Annotations[cobra.BashCompFilenameExt]
			_, folder := flag.Annotations[cobra.BashCompSubdirsInDir]
			if flag.NoOptDefVal != "" || flag.Hidden || file || folder {
				return
			}
			complete, found := command.GetFlagCompletionFunc(flag.Name)
			place := path + " --" + flag.Name
			if !found {
				t.Errorf("%s falls back to files", place)
			}
			number := !strings.HasPrefix(flag.Value.Type(), "string")
			if offersNothing(complete) && !number && nothingForFlags[flag.Name] == "" && !listed(place) {
				t.Errorf("%s has no completion and no reason", place)
			}
			used["--"+flag.Name] = used["--"+flag.Name] || offersNothing(complete)
		}
		command.LocalNonPersistentFlags().VisitAll(check)
		command.PersistentFlags().VisitAll(check)
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(root)
	for name := range nothingFor {
		if !used[name] {
			t.Errorf("%q is listed without need", name)
		}
	}
	for name := range nothingForFlags {
		if !used["--"+name] && !strings.HasPrefix(name, "confirm") {
			t.Errorf("--%s is listed without need", name)
		}
	}
}

// The table of 114.4.
func TestTabOffersRealChoices(t *testing.T) {
	const plans = `{"items":[{"id":"9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10","assignmentId":"a1","createdAt":"2026-12-09T08:00:00Z","applied":true},` +
		`{"id":"8a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10","assignmentId":"gone","createdAt":"2026-12-08T08:00:00Z"}]}`
	const runs = `{"items":[{"id":"4k2p9x1a-0000-7000-8000-000000000001","state":"PartiallySucceeded","targets":{"Succeeded":11,"Failed":3}},` +
		`{"id":"8d1q0b7c-0000-7000-8000-000000000002","state":"PartiallySucceeded","targets":{}},` +
		`{"id":"1d1q0b7c-0000-7000-8000-000000000002","state":"PendingApproval","targets":{"Pending":1}}]}`
	hosts := hostsGroupServer(t)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/managed/config-plans":
			jsonReply(http.StatusOK, plans)(w, r)
		case "/api/v1/managed/config-assignments":
			jsonReply(http.StatusOK, `{"items":[{"id":"a1","name":"web-motd"}]}`)(w, r)
		case "/api/v1/managed/operations":
			jsonReply(http.StatusOK, runs)(w, r)
		case "/api/v1/managed/hosts":
			if r.URL.Query().Get("environment") == "1" {
				jsonReply(http.StatusOK, `{"items":[`+hostJSON("h1", "web-01", 1, "prof-2", "Active", "True", "Ready", `{"tier":"web"}`)+`]}`)(w, r)

				return
			}
			hosts.Config.Handler.ServeHTTP(w, r)
		default:
			hosts.Config.Handler.ServeHTTP(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")
	planList := "9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10\tweb-motd " + local("2026-12-09T08:00:00Z") + ", applied|" +
		"8a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10\t" + local("2026-12-08T08:00:00Z")
	const runList = "r-4k2p9x1a\t11 ok, 3 failed|r-8d1q0b7c\tpartially succeeded|r-1d1q0b7c\twaits for approval"

	for _, c := range []struct {
		args     string
		want     string
		requests int
	}{
		{"hosts --status ", "ready|attention|all", 0},
		{"hosts -o ", "table|json|yaml|name", 0},
		{"hosts -o y", "yaml", 0},
		{"run --state P", "PendingApproval|PartiallySucceeded", 0},
		{"access add --how ssh", "ssh-key|ssh-password", 0},
		{"assignments create --mode ", "detect|enforce", 0},
		{"tokens create --role ", "reader|operator", 0},
		{"access add --host-key-policy ", "approve|tofu|pinned", 0},
		{"hosts add --host-key-policy t", "tofu", 0},
		{"members role olena ", "reader|operator|owner", 0},
		{"switch ", "test\t" + server.URL, 0},
		{"--server ", "test\t" + server.URL, 0},
		{"switch test ", "", 0},
		{"hosts --tagged t", "tier=web", 1},
		{"hosts --tagged tier=web,", "", 1},
		{"assignments apply ", planList, 2},
		{"trace plan 9", strings.Split(planList, "|")[0], 2},
		{"trace run ", runList, 1},
		{"run ", runList, 1},
		{"hosts trust ", "web-02\twaiting for key approval|chg-01\tkey changed", 1},
		{"hosts show web-01 ", "", 0},
		{"policies show ", "", 0},
		{"run --on w", "web-01\tready|web-02\twaiting for key approval", 1},
		{"run --on web-01,w", "web-01,web-02", 1},
		{"run --env production --on ", "all\tevery host|tier=web|web-01\tready", 2},
		{"run --env any --on db", "db-01\tcannot connect", 1},
		{"run --env nowhere --on ", "", 1},
	} {
		before := server.count()
		got := completions(t, config, strings.Split(c.args, " ")...)
		if strings.Join(got, "|") != c.want {
			t.Errorf("%q offers %q, want %q", c.args, strings.Join(got, "|"), c.want)
		}
		if asked := server.count() - before; asked != c.requests {
			t.Errorf("%q asked %d times, want %d", c.args, asked, c.requests)
		}
	}

	// A flag that takes a file leaves it to the shell; the others do not.
	for args, want := range map[string]string{"configs create --file ": ":0", "hosts import ": ":0", "audit export --output ": ":0",
		"server init --dir ": ":16", "configs create --git-rev ": ":4", "envs add ": ":4"} {
		got := execute(t, nil, "", append([]string{"--config", config, "__complete"}, strings.Split(args, " ")...)...)
		if !strings.HasPrefix(got.stdout, want+"\n") {
			t.Errorf("%q: %q, want %q", args, got.stdout, want)
		}
	}
	// Nobody signed in: the fixed words stay, the rest is empty.
	absent := filepath.Join(t.TempDir(), "absent.yaml")
	for _, args := range []string{"switch ", "trace run ", "assignments apply ", "hosts --tagged ", "run --on ", "hosts trust "} {
		if got := completions(t, absent, strings.Split(args, " ")...); len(got) != 0 {
			t.Errorf("%q without a login offers %v", args, got)
		}
	}
}

// Names and descriptions from a server reach the shell only when they are
// plain (04-security.md T16).
func TestTabDropsHostileText(t *testing.T) {
	bad := []string{"$(id)", "`id`", "a;b", "a|b", "a&b", "a'b", `a\"b`, "a\\u001b[31m", "a\\tb", "a\\nb", "a b", "\\u202ea", "a>b", "a*", "~{a}"}
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		var items []string
		for _, name := range bad {
			switch r.URL.Path {
			case "/api/v1/managed/config-assignments":
				items = append(items, `{"id":"`+name+`","name":"`+name+`"}`)
			case "/api/v1/managed/config-plans":
				items = append(items, `{"id":"p`+string(rune('a'+len(items)))+`","assignmentId":"`+name+`"}`, `{"id":"`+name+`"}`)
			case "/api/v1/managed/operations":
				items = append(items, `{"id":"`+name+`","state":"Succeeded"}`, `{"id":"r`+string(rune('a'+len(items)))+`","state":"`+name+`"}`)
			default:
				items = append(items, `{"metadata":{"id":"1","name":"`+name+`","labels":{"k":"`+name+`"}},"spec":{},"status":{}}`)
			}
		}
		jsonReply(http.StatusOK, `{"items":[`+strings.Join(items, ",")+`]}`)(w, r)
	})
	config := writeConfig(t, server.URL, "tok")
	for _, args := range []string{"hosts show ", "hosts --tagged ", "run --on ", "run ", "trace run ", "trace plan ", "assignments show "} {
		for _, candidate := range completions(t, config, strings.Split(args, " ")...) {
			if strings.ContainsAny(candidate, "$`;|&'\"\\\x1b\u202e>*{") {
				t.Errorf("%q offers %q", args, candidate)
			}
		}
	}
}
