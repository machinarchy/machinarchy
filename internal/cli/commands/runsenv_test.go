package commands_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// Environments of runFake.
const (
	envProduction = 1
	envStaging    = 2
	envDefault    = 3
)

// envFleet has tier=web in production and staging, tier=db in production only,
// tier=app in default only and tier=mix in default and staging.
func envFleet() []api.Host {
	hosts := append(fleet("db", 2, envProduction), fleet("app", 2, envDefault)...)
	for env, names := range map[int][]string{envProduction: {"web-01", "web-02"}, envStaging: {"web-03"}} {
		for _, name := range names {
			hosts = append(hosts, managedHost("h-"+name, name, env, "10.0.0.1:22", map[string]string{"tier": "web"}))
		}
	}

	return append(hosts,
		managedHost("h-mix-01", "mix-01", envDefault, "10.0.0.1:22", map[string]string{"tier": "mix"}),
		managedHost("h-mix-02", "mix-02", envStaging, "10.0.0.1:22", map[string]string{"tier": "mix"}))
}

// The owner's table of 2026-12-22: where `run` goes when no environment is
// chosen. An empty rule means that nothing may be sent.
func TestRunWithNoEnvChosen(t *testing.T) {
	names := func(list ...string) *api.TargetRule { return &api.TargetRule{Include: list} }
	tags := func(selector string) *api.TargetRule { return &api.TargetRule{Selector: selector} }
	script, person := false, true
	for _, c := range []struct {
		name   string
		person bool
		stdin  string
		args   []string
		code   int
		rule   *api.TargetRule
		stderr []string
	}{
		// Host names are found in any environment, with and without a terminal.
		{"name, script", script, "", []string{"--on", "web-01", "--yes"}, 0, names("web-01"), []string{"[test · production]", `1 in "production"`}},
		{"name, person", person, "y\n", []string{"--on", "web-01"}, 0, names("web-01"), []string{`1 in "production"`}},
		{"names in two envs", script, "", []string{"--on", "web-01,web-03", "--yes"}, 0, names("web-01", "web-03"), []string{"[test · all environments]", "production 1, staging 1"}},
		{"unknown name", script, "", []string{"--on", "web-99", "--yes"}, clierr.ExitNotFound, nil, []string{"no such host: web-99"}},

		// Every match in default: runs there.
		{"default, script", script, "", []string{"--on", "tier=app", "--yes"}, 0, tags("environment=default,tier=app"), []string{"[test · default]", `2 of 3 in "default"`}},
		{"default, person", person, "y\n", []string{"--on", "tier=app"}, 0, tags("environment=default,tier=app"), []string{"[test · default]"}},
		{"default, pattern", script, "", []string{"--on", "app-*", "--yes"}, 0, names("app-01", "app-02"), []string{"[test · default]"}},

		// Every match in one other environment.
		{"other, person", person, "y\n", []string{"--on", "tier=db"}, 0, tags("environment=production,tier=db"), []string{"[test · production]", "Run it? [y/N]"}},
		{"other, person says no", person, "n\n", []string{"--on", "tier=db"}, 1, nil, []string{`2 of 4 in "production"`}},
		{"other, script", script, "", []string{"--on", "tier=db", "--yes"}, 2, nil, []string{"only in production (2 hosts)", "Nothing ran", "machinarchy run --on tier=db --env production"}},
		{"other, script, pattern", script, "", []string{"--on", "db-*", "--yes"}, 2, nil, []string{"--env production"}},
		{"other, --no-input", person, "", []string{"--on", "tier=db", "--yes", "--no-input"}, 2, nil, []string{"--env production"}},
		{"other, --yes does not pick it", person, "\n", []string{"--on", "tier=db", "--yes"}, 1, nil, []string{"only in production (2 hosts). Use it?"}},
		{"other, --yes and a yes", person, "y\n", []string{"--on", "tier=db", "--yes"}, 0, tags("environment=production,tier=db"), nil},

		// Matches in several environments.
		{"several, script", script, "", []string{"--on", "tier=web", "--yes"}, 2, nil, []string{
			"Error: tier=web matches hosts in several environments: production 2, staging 1.",
			"Why:   no environment is chosen, and nothing can be asked. Nothing ran.",
			"Next:  machinarchy run --on tier=web --env production"}},
		{"several with default, script", script, "", []string{"--on", "tier=mix", "--yes"}, 2, nil, []string{"default 1, staging 1"}},
		{"all, script", script, "", []string{"--on", "all", "--yes"}, 2, nil, []string{"default 3, production 4, staging 2"}},
		{"pattern, script", script, "", []string{"--on", "web-*", "--yes"}, 2, nil, []string{"production 2, staging 1"}},
		{"several, picks one", person, "2\ny\n", []string{"--on", "tier=web"}, 0, tags("environment=staging,tier=web"), []string{"1) production (2 hosts)", "3) all of them (3 hosts)", "[test · staging]"}},
		{"several, picks one, pattern", person, "1\ny\n", []string{"--on", "web-*"}, 0, names("web-01", "web-02"), []string{"[test · production]"}},
		{"several, picks all", person, "3\ny\n", []string{"--on", "tier=web"}, 0, tags("tier=web"), []string{"production 2, staging 1", "[test · all environments]"}},
		{"several, Enter picks nothing", person, "\n\n\n", []string{"--on", "tier=web"}, 1, nil, []string{"Choose: "}},
		{"several, --yes does not pick", person, "\n\n\n", []string{"--on", "tier=web", "--yes"}, 1, nil, []string{"Run where?"}},
		{"several, input ends", person, "", []string{"--on", "tier=web", "--yes"}, 1, nil, nil},
		{"all, picks all, types the count", person, "4\n9\n", []string{"--on", "all"}, 0, &api.TargetRule{All: true}, []string{`Type "9" to run it`}},
		{"except leaves one env", script, "", []string{"--on", "tier=mix", "--except", "mix-02", "--yes"}, 0,
			&api.TargetRule{Selector: "environment=default,tier=mix", Exclude: []string{"mix-02"}}, nil},

		// Nothing anywhere, and a dry run.
		{"nowhere", script, "", []string{"--on", "tier=none", "--yes"}, clierr.ExitNotFound, nil, []string{"no hosts match tier=none in any environment"}},
		{"dry run", script, "", []string{"--on", "tier=web", "--dry-run"}, 2, nil, []string{"several environments"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := newRunFake(envFleet()...)
			got := runCLI(t, fake, runCfg{terminal: c.person, stdin: c.stdin}, append(append([]string{"run"}, c.args...), "--", "uptime")...)
			if got.code != c.code {
				t.Errorf("exit = %d, want %d", got.code, c.code)
			}
			switch {
			case c.rule == nil && fake.submitCount() != 0:
				t.Errorf("sent %+v", fake.submits)
			case c.rule != nil && (fake.submitCount() != 1 || fmt.Sprint(fake.submits[0].Targets) != fmt.Sprint(*c.rule)):
				t.Errorf("sent %+v, want %+v", fake.submits, *c.rule)
			case c.rule != nil && fake.submits[0].ExpectTargetsHash == "":
				t.Error("the run is not bound to the hosts shown")
			}
			for _, want := range c.stderr {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr lacks %q", want)
				}
			}
			if t.Failed() {
				t.Logf("%s%s", got.stdout, got.stderr)
			}
		})
	}
}

// A host found by name in a protected environment still needs that name.
func TestRunByNameKeepsTheProtectedEnvGuard(t *testing.T) {
	cfg := runCfg{protected: []string{"production"}}
	fake := newRunFake(envFleet()...)
	if got := runCLI(t, fake, cfg, "run", "--on", "web-01", "--yes", "--", "uptime"); got.code != clierr.ExitUsage || fake.submitCount() != 0 ||
		!strings.Contains(got.stderr, "--confirm-env production") {
		t.Fatalf("--yes alone = %+v", got)
	}
	if got := runCLI(t, fake, cfg, "run", "--on", "web-01", "--yes", "--confirm-env", "production", "--", "uptime"); got.code != 0 || fake.submitCount() != 1 {
		t.Fatalf("--confirm-env = %+v", got)
	}

	cfg.terminal, cfg.stdin = true, "y\n"
	if got := runCLI(t, fake, cfg, "run", "--on", "tier=db", "--", "uptime"); got.code == 0 || fake.submitCount() != 1 || !strings.Contains(got.stderr, "Type its name") {
		t.Fatalf("a picked protected env must ask for its name: %+v", got)
	}
}

// Groups follow the table too: the environment narrows the group.
func TestRunGroupWithNoEnvChosen(t *testing.T) {
	fake := newRunFake(envFleet()...)
	fake.groups = map[string]string{"databases": "tier=db"}
	got := runCLI(t, fake, runCfg{}, "run", "--group", "databases", "--yes", "--", "uptime")
	if got.code != clierr.ExitUsage || fake.submitCount() != 0 || !strings.Contains(got.stderr, "machinarchy run --group databases --env production") {
		t.Fatalf("group in a script = %+v", got)
	}
	got = runCLI(t, fake, runCfg{terminal: true, stdin: "y\n"}, "run", "--group", "databases", "--", "uptime")
	if got.code != 0 || fake.submits[0].Targets.Selector != "environment=production" || !slices.Equal(fake.submits[0].Targets.Groups, []string{"databases"}) {
		t.Fatalf("group on a terminal = %+v %+v", got, fake.submits)
	}
}

// "no hosts match" says where it looked and where the hosts are.
func TestNoHostsMatchSaysWhereTheyAre(t *testing.T) {
	for _, c := range []struct {
		on   string
		want []string
	}{
		{"tier=db", []string{`no hosts match in environment "staging"`, "production 2", "--env production"}},
		{"db-*", []string{`matches no host in env "staging"`, "production 2", "--env production"}},
		{"db-01", []string{`"db-01" is not in env "staging"`, "production 1", "--env production"}},
		{"tier=none", []string{`no hosts match in environment "staging"`, "machinarchy hosts"}},
	} {
		fake := newRunFake(envFleet()...)
		got := runCLI(t, fake, runCfg{}, "run", "--env", "staging", "--on", c.on, "--yes", "--", "uptime")
		if got.code != clierr.ExitNotFound || fake.submitCount() != 0 {
			t.Errorf("%s = %+v", c.on, got)
		}
		for _, want := range c.want {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("%s: stderr lacks %q:\n%s", c.on, want, got.stderr)
			}
		}
	}

	// A token limited to staging: its server shows neither the other hosts nor
	// the other environments, so nothing about them may be said.
	hosts := slices.DeleteFunc(envFleet(), func(h api.Host) bool { return h.Metadata.EnvironmentID != envStaging })
	fake := newRunFake(hosts...)
	fake.envs = []api.Environment{{ID: envStaging, Name: "staging"}}
	for _, args := range [][]string{{"--env", "staging", "--on", "tier=db"}, {"--on", "tier=db"}, {"--on", "db-01"}} {
		got := runCLI(t, fake, runCfg{}, append(append([]string{"run"}, args...), "--yes", "--", "uptime")...)
		if got.code != clierr.ExitNotFound || strings.Contains(got.stderr, "production") {
			t.Errorf("%v = %+v", args, got)
		}
	}
}

// homeFake is a runFake that can also say who is signed in.
type homeFake struct{ *runFake }

func (homeFake) Me(context.Context) (*api.User, error) {
	return &api.User{ID: 1, Username: "maxim"}, nil
}
func (homeFake) Sessions(context.Context) ([]api.Session, error) { return nil, nil }
func (homeFake) Logout(context.Context) error                    { return nil }
func (homeFake) RevokeSession(context.Context, string) error     { return nil }
func (homeFake) RevokeSessions(context.Context) error            { return nil }

// The command that home suggests works as printed, also in a script.
func TestHomeSuggestsARunThatWorks(t *testing.T) {
	ready := []api.Condition{{Type: "Ready", Status: "True", Reason: "Ready"}}
	untagged := func(hosts []api.Host) []api.Host {
		for i := range hosts {
			hosts[i].Metadata.Labels = nil
		}

		return hosts
	}
	next := regexp.MustCompile(`Next:  machinarchy (run .*)`)
	for _, c := range []struct {
		name  string
		hosts []api.Host
		args  []string
		want  string
	}{
		{"default only", fleet("app", 2, envDefault), nil, "run --on tier=app -- uptime"},
		{"one other env", fleet("web", 2, envProduction), nil, "run --on tier=web --env production -- uptime"},
		{"several envs", envFleet(), nil, "run --on tier=app -- uptime"},
		{"a tag in several envs", append(fleet("web", 2, envProduction), managedHost("h-9", "web-09", envStaging, "", map[string]string{"tier": "web"})), nil, "run --on tier=web --env production -- uptime"},
		{"a tag in default and another", envFleet()[len(envFleet())-2:], nil, "run --on tier=mix --env default -- uptime"},
		{"no tags, one other env", untagged(fleet("web", 2, envStaging)), nil, "run --on all --env staging -- uptime"},
		{"no tags, several envs", untagged(envFleet()), nil, "run --on all --env default -- uptime"},
		{"no environment", fleet("old", 2, 0), nil, "run --on old-01 -- uptime"},
		{"too many for one run", fleet("web", 201, envDefault), nil, "run --on web-01 -- uptime"},
		{"env typed for this call", envFleet(), []string{"--env", "staging"}, "run --on tier=mix --env staging -- uptime"},
		{"any typed for this call", envFleet(), []string{"--env", "any"}, "run --on tier=app --env any -- uptime"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for i := range c.hosts {
				c.hosts[i].Status.Conditions = ready
			}
			fake := newRunFake(c.hosts...)
			cfg := runCfg{client: homeFake{fake}}
			home := runCLI(t, fake, cfg, c.args...)
			found := next.FindStringSubmatch(home.stdout)
			if found == nil || found[1] != c.want || strings.Contains(strings.SplitN(home.stdout, "\n", 2)[0], "none") {
				t.Fatalf("home = %+v, want %q", home, c.want)
			}
			if got := runCLI(t, fake, cfg, append([]string{"--yes"}, strings.Fields(found[1])...)...); got.code != 0 || fake.submitCount() != 1 {
				t.Fatalf("%s = %+v", found[1], got)
			}
		})
	}
}
