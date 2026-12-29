package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

const importShop = `name: shop
envs:
  - name: staging
    description: For trying things out
hosts:
  - name: web-01
    address: 192.0.2.11
    env: staging
    access: deploy
    tags: {tier: web}
  - name: web-02
    address: 192.0.2.12
    env: staging
    access: none
    tags: {tier: web}
templates:
  - name: disk-space
    program: df
    args: [-h]
configs:
  - name: nginx
    file: nginx.yaml
assignments:
  - name: web-nginx
    config: nginx
    env: staging
    targets: tier=web
    maxTargets: 10
`

const importNginx = `apiVersion: machinarchy.io/config/v1
items:
  - id: conf
    type: file
    spec: {path: /etc/nginx/nginx.conf, contentFile: nginx.conf, mode: "0644"}
`

func importRequest(text string) ImportRequest {
	return ImportRequest{File: importfile.File{Name: "shop.yaml", Text: text}, Files: []importfile.File{
		{Name: "nginx.yaml", Text: importNginx}, {Name: "nginx.conf", Text: "one\ntwo\nthree\n"}}}
}

func importProfile(t *testing.T, f *managedFixture, name string) resource.ID {
	t.Helper()
	secret, err := f.secrets.Create(context.Background(), f.owner, secrets.Input{Name: name + "-import-key", Purpose: secrets.PurposeSSHCredential, Value: "key material"})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := f.service.CreateAccessProfile(context.Background(), f.owner, name, "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Authentication: resource.AuthenticationPrivateKey, Username: "deploy", Enabled: true, Credential: resource.SecretReference{ID: secret.ID, Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return profile.ID
}

// actions are the lines as "new host web-01".
func actions(result *ImportResult) []string {
	var out []string
	for _, line := range result.Lines {
		out = append(out, line.Action+" "+line.Kind+" "+line.Name)
	}
	return out
}

// saveImport asks for the list first, as the CLI does, unless the request has
// a hash.
func saveImport(f *managedFixture, principal domain.Principal, request ImportRequest) (*ImportResult, error) {
	if !request.ValidateOnly && request.ExpectHash == "" {
		look := request
		look.ValidateOnly = true
		list, err := f.service.Import(context.Background(), principal, look)
		if err != nil {
			return nil, err
		}
		request.ExpectHash = list.Hash
	}
	return f.service.Import(context.Background(), principal, request)
}

func mustImport(t *testing.T, f *managedFixture, principal domain.Principal, request ImportRequest) *ImportResult {
	t.Helper()
	result, err := saveImport(f, principal, request)
	var refused *ImportRefusedError
	if errors.As(err, &refused) {
		t.Fatalf("refused: %+v", refused.Mistakes)
	}
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func refusedImport(t *testing.T, f *managedFixture, principal domain.Principal, request ImportRequest) []importfile.Mistake {
	t.Helper()
	_, err := saveImport(f, principal, request)
	var refused *ImportRefusedError
	if !errors.As(err, &refused) || !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	return refused.Mistakes
}

func wantMistake(t *testing.T, mistakes []importfile.Mistake, line int, words string) {
	t.Helper()
	if !slices.ContainsFunc(mistakes, func(m importfile.Mistake) bool {
		return m.Line == line && strings.Contains(m.Thing+": "+m.Message, words)
	}) {
		t.Errorf("no mistake in line %d with %q in %+v", line, words, mistakes)
	}
}

func TestImportListThenSaveThenSame(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		request := importRequest(importShop)

		request.ValidateOnly = true
		list := mustImport(t, f, f.owner, request)
		all := []string{"env staging", "host web-01", "host web-02", "template disk-space", "config nginx", "assignment web-nginx"}
		var fresh, same []string
		for _, thing := range all {
			fresh, same = append(fresh, "new "+thing), append(same, "same "+thing)
		}
		if got := actions(list); !slices.Equal(got, fresh) {
			t.Fatalf("list = %v", got)
		}
		want := []ImportTodo{{Kind: "access", Names: []string{"web-02"}}, {Kind: "trust", Names: []string{"web-01"}},
			{Kind: "prepare", Names: []string{"web-01", "web-02"}, Assignments: []string{"web-nginx"}}, {Kind: "plan", Names: []string{"web-nginx"}}}
		if fmt.Sprint(list.LeftToDo) != fmt.Sprint(want) || len(list.Afterwards) != 0 || list.Hash == "" {
			t.Errorf("list = %+v", list)
		}
		hosts, err := f.service.ListHosts(ctx, f.owner, HostQuery{})
		if err != nil || len(hosts.Items) != 0 {
			t.Fatalf("the list saved hosts: %v, %v", hosts, err)
		}
		if environments, err := f.stores.Environments.ListEnvironments(ctx, f.owner.WorkspaceID); err != nil || len(environments) != 1 {
			t.Fatalf("the list saved an environment: %v, %v", environments, err)
		}
		if again := mustImport(t, f, f.owner, request); again.Hash != list.Hash {
			t.Error("the same list has another hash")
		}

		request.ValidateOnly = false
		if saved := mustImport(t, f, f.owner, request); !slices.Equal(actions(saved), fresh) || saved.Hash != list.Hash {
			t.Fatalf("saved = %v", saved)
		}
		result := mustImport(t, f, f.owner, request)
		if got := actions(result); !slices.Equal(got, same) {
			t.Fatalf("second time = %+v", result.Lines)
		}
		// Another order, other quotes and a comment change nothing, and
		// somebody without a right to change a thing may still name it.
		other := request
		other.File.Text = strings.NewReplacer("name: web-01\n    address: 192.0.2.11", "address: \"192.0.2.11:22\" # the first\n    name: 'web-01'",
			"args: [-h]", "args: [{value: \"-h\"}]", "tier: web}", "\"tier\": 'web'}").Replace(importShop)
		if got := actions(mustImport(t, f, f.operator, other)); !slices.Equal(got, same) {
			t.Fatalf("in other words = %v", got)
		}
	})
}

func TestImportChanges(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		mustImport(t, f, f.owner, importRequest(importShop))
		f.execution.Store(&domain.ExecutionPolicy{Enabled: true, AllowAny: true})
		spec := scheduleSpec([]string{"uptime"})
		spec.Targets, spec.MaxTargets = &domain.TargetRule{Selector: "tier=web,name!=web-02"}, 5
		if _, err := f.service.CreateSchedule(ctx, f.owner, "db-dump", spec, ""); err != nil {
			t.Fatal(err)
		}

		request := importRequest(strings.Replace(strings.Replace(strings.Replace(importShop, "access: none\n    tags: {tier: web}", "access: none\n    tags: {tier: web, zone: b}", 1),
			"args: [-h]", "args: [-h, -T]", 1), "maxTargets: 10", "maxTargets: 10\n    mode: enforce", 1))
		request.Files[1].Text = "one\n2\nthree\n"
		result := mustImport(t, f, f.owner, request)
		if got := actions(result); !slices.Equal(got, []string{"same env staging", "same host web-01", "changed host web-02",
			"changed template disk-space", "changed config nginx", "changed assignment web-nginx"}) {
			t.Fatalf("lines = %v", got)
		}
		if changes := result.Lines[4].Changes; !slices.Equal(changes, []string{"-    two", "+    2"}) || !slices.Equal(result.Lines[4].What, []string{"item conf"}) {
			t.Errorf("configuration = %+v", result.Lines[4])
		}
		if changes := result.Lines[3].Changes; !slices.Contains(changes, "+    value: -T") {
			t.Errorf("template = %q", changes)
		}
		if what := result.Lines[5].What; !slices.Equal(what, []string{"version 2 instead of 1", "mode enforce instead of detect"}) {
			t.Errorf("assignment = %q", what)
		}
		if fmt.Sprint(result.Afterwards) != fmt.Sprint([]ImportEffect{{Kind: ImportAssignment, Name: "web-nginx"}}) {
			t.Errorf("afterwards = %+v", result.Afterwards)
		}

		// A schedule and an enforced assignment reach a host that only got a tag.
		text := "name: more\nhosts:\n  - {name: db-01, address: 192.0.2.20, env: staging, access: none}\n"
		if result := mustImport(t, f, f.owner, ImportRequest{File: importfile.File{Name: "a.yaml", Text: text}}); len(result.Afterwards) != 0 {
			t.Errorf("nothing reaches db-01 yet: %+v", result.Afterwards)
		}
		text = strings.Replace(text, "access: none", "access: none, tags: {tier: web}", 1)
		tagged := mustImport(t, f, f.owner, ImportRequest{File: importfile.File{Name: "a.yaml", Text: text}, ValidateOnly: true})
		if fmt.Sprint(tagged.Afterwards) != fmt.Sprint([]ImportEffect{{"schedule", "db-dump", []string{"db-01"}}, {ImportAssignment, "web-nginx", []string{"db-01"}}}) {
			t.Errorf("afterwards = %+v", tagged.Afterwards)
		}
	})
}

// TestImportKnowsWhatIsThere: what was made by hand, with the names of the
// hosts, says the same as the file.
func TestImportKnowsWhatIsThere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	created, err := f.service.CreateConfiguration(ctx, f.owner, "motd", configDocument("hello"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateConfigAssignment(ctx, f.owner, "by-hand", resource.ConfigAssignmentSpec{ConfigurationID: created.ID, Revision: 1, MaxTargets: 1,
		Targets: domain.TargetRule{Include: []string{string(f.stagingHost)}}}, ""); err != nil {
		t.Fatal(err)
	}
	text := "name: x\nassignments:\n  - {name: by-hand, config: motd, env: staging, targets: STAGING-1, maxTargets: 1}\n"
	result := mustImport(t, f.managedFixture, f.member, ImportRequest{File: importfile.File{Name: "x.yaml", Text: text}})
	if got := actions(result); !slices.Equal(got, []string{"taken assignment by-hand"}) {
		t.Errorf("lines = %+v", result.Lines)
	}
}

func TestImportMistakesOfTheServer(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		importProfile(t, f, "deploy")
		text := `name: shop
envs: [{name: staging}]
hosts:
  - {name: web-01, adddress: 192.0.2.11, env: stagin, access: deploy}
  - {name: web-02, address: 192.0.2.12, env: stagin, access: deploy}
  - {name: web-03, address: 192.0.2.13, env: staging, access: deplo}
  - {name: web-04, address: 192.0.2.14, env: staging, tags: {tier: web}, access: none}
  - {name: web-05, address: 192.0.2.15, env: staging, tags: {tier: web}, access: none}
configs: [{name: nginx, file: nginx.yaml}]
assignments:
  - {name: a, config: ngnix, env: staging, targets: all, maxTargets: 3}
  - {name: b, config: nginx, env: staging, targets: tier=web, maxTargets: 1}
  - {name: c, config: nginx, env: staging, targets: tier=web, maxTargets: 5, revision: 7}
`
		mistakes := refusedImport(t, f, f.owner, importRequest(text))
		wantMistake(t, mistakes, 4, "address")
		wantMistake(t, mistakes, 5, `there is no environment "stagin". Did you mean "staging"?`)
		wantMistake(t, mistakes, 6, `there is no access entry "deplo". Did you mean "deploy"?`)
		wantMistake(t, mistakes, 11, `there is no configuration "ngnix". Did you mean "nginx"?`)
		wantMistake(t, mistakes, 12, "2 servers match, and maxTargets allows 1")
		wantMistake(t, mistakes, 13, "no version 7")
		if hosts, err := f.service.ListHosts(context.Background(), f.owner, HostQuery{}); err != nil || len(hosts.Items) != 0 {
			t.Errorf("a refused import saved something: %v, %v", hosts, err)
		}
	})
}

func TestImportRights(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	importProfile(t, f.managedFixture, "deploy")
	if _, err := f.service.Import(ctx, f.reader, importRequest(importShop)); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a reader = %v", err)
	}

	// An operator may not bind an access entry, and hears nothing about which
	// there are.
	mistakes := refusedImport(t, f.managedFixture, f.operator, importRequest(strings.Replace(importShop, "access: deploy", "access: deplo", 1)))
	wantMistake(t, mistakes, 9, "only an owner can say")
	if strings.Contains(fmt.Sprint(mistakes), "Did you mean") {
		t.Errorf("mistakes = %+v", mistakes)
	}

	key := "name: x\nhosts:\n  - {name: k, address: 192.0.2.30, env: staging, access: none, hostKey: \"SHA256:" + strings.Repeat("A", 43) + "\"}\n"
	wantMistake(t, refusedImport(t, f.managedFixture, f.operator, ImportRequest{File: importfile.File{Name: "k.yaml", Text: key}}), 3, "which SSH key")
	mustImport(t, f.managedFixture, f.owner, ImportRequest{File: importfile.File{Name: "k.yaml", Text: key}, ValidateOnly: true})

	// Who is an operator in staging only may change hosts there and nothing
	// else. All of it is said at once.
	text := `name: x
envs: [{name: new}]
hosts:
  - {name: a, address: 192.0.2.31, env: staging, access: none}
  - {name: b, address: 192.0.2.32, env: production, access: none}
templates: [{name: t, program: df}]
configs: [{name: nginx, file: nginx.yaml}]
`
	mistakes = refusedImport(t, f.managedFixture, f.member, importRequest(text))
	if len(mistakes) != 4 {
		t.Errorf("mistakes = %+v", mistakes)
	}
	for _, line := range []int{2, 6, 7} {
		wantMistake(t, mistakes, line, "in the whole workspace")
	}
	wantMistake(t, mistakes, 5, "you may not change anything in production")

	// A host with an access entry keeps its address, unless an owner moves it:
	// its credential would go to another machine.
	mustImport(t, f.managedFixture, f.owner, importRequest(importShop))
	mistakes = refusedImport(t, f.managedFixture, f.operator, importRequest(strings.Replace(importShop, "192.0.2.11", "192.0.2.99", 1)))
	wantMistake(t, mistakes, 7, "only an owner can change the address")

	// A protected environment is named, and the save needs its name.
	yes := true
	if _, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: f.production.ID, WorkspaceID: f.production.WorkspaceID, Name: "production", Protected: &yes}); err != nil {
		t.Fatal(err)
	}
	request := ImportRequest{File: importfile.File{Name: "p.yaml", Text: "name: p\nhosts: [{name: p, address: 192.0.2.40, env: production, access: none}]\n"}, ValidateOnly: true}
	if list := mustImport(t, f.managedFixture, f.operator, request); !slices.Equal(list.ConfirmEnvironment, []string{"production"}) {
		t.Errorf("list = %+v", list)
	}
	request.ValidateOnly = false
	if _, err := saveImport(f.managedFixture, f.operator, request); !errors.Is(err, domain.ErrProtectedEnvironmentConfirmation) {
		t.Errorf("without the name = %v", err)
	}
	request.ConfirmEnvironment = []string{"production"}
	mustImport(t, f.managedFixture, f.operator, request)

	// Only an owner unprotects.
	mistakes = refusedImport(t, f.managedFixture, f.operator, ImportRequest{File: importfile.File{Name: "p.yaml", Text: "name: p\nenvs: [{name: production, protected: false}]\n"}})
	wantMistake(t, mistakes, 2, "only an owner")
}

func TestImportConfigurationWithSecret(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	request := func(version int) ImportRequest {
		return ImportRequest{File: importfile.File{Name: "x.yaml", Text: "name: x\nconfigs: [{name: app, file: app.yaml}]\n"},
			Files: []importfile.File{{Name: "app.yaml", Text: string(secretDocument(secret.ID, version))}}}
	}
	wantMistake(t, refusedImport(t, f, f.operator, request(1)), 2, "only a signed-in owner")
	wantMistake(t, refusedImport(t, f, tokenOf(f.owner), request(1)), 2, "only a signed-in owner")
	wantMistake(t, refusedImport(t, f, f.owner, request(9)), 2, "a referenced secret version is unavailable")
	mustImport(t, f, f.owner, request(1))
}

func TestChangedLines(t *testing.T) {
	t.Parallel()
	changes, cut := changedLines([]string{"a", "b", "c", "d"}, []string{"a", "x", "c", "d", "e"})
	if !slices.Equal(changes, []string{"-b", "+x", "+e"}) || cut {
		t.Errorf("changes = %q, %v", changes, cut)
	}
	long := make([]string, 3000)
	for i := range long {
		long[i] = fmt.Sprint(i)
	}
	if changes, cut := changedLines(long, []string{"x"}); len(changes) != maxChangedLines || !cut {
		t.Errorf("long: %d, %v", len(changes), cut)
	}
}

// The files that people start from work as they are printed, and a second time
// change nothing.
func TestImportFilesOfTheDocuments(t *testing.T) {
	t.Parallel()
	example, err := os.ReadFile("../cli/commands/imports/example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	adr, err := os.ReadFile("../../docs/adr/ADR-128-one-file-brings-everything-in.md")
	if err != nil {
		t.Fatal(err)
	}
	_, shop, _ := strings.Cut(string(adr), "### 2. ")
	_, shop, _ = strings.Cut(shop, "```yaml\n")
	shop, _, _ = strings.Cut(shop, "```")
	for name, request := range map[string]ImportRequest{
		"--example": {File: importfile.File{Name: "shop.yaml", Text: string(example)}},
		"ADR-128":   importRequest(shop),
	} {
		t.Run(name, func(t *testing.T) {
			f := newManagedFixture(t)
			importProfile(t, f, "deploy")
			first := mustImport(t, f, f.owner, request)
			if len(first.Lines) < 5 || slices.ContainsFunc(first.Lines, func(line ImportLine) bool { return line.Action != ImportNew }) {
				t.Fatalf("lines = %v", actions(first))
			}
			if again := mustImport(t, f, f.owner, request); again.Changes {
				t.Fatalf("a second time = %v", actions(again))
			}
		})
	}
}
