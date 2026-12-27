package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// stagingToken is a token that can only import, and only in staging.
func (f *envFixture) stagingToken(id int) domain.Principal {
	token := f.operator
	token.APITokenID, token.TokenOnly = id, domain.TokenOnlyImport
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	return token
}

// hostedConfiguration is the ID of the configuration that the owner's file brought.
func hostedConfiguration(t *testing.T, f *envFixture) resource.ID {
	t.Helper()
	configuration, err := f.service.GetConfiguration(context.Background(), f.owner, "hidden-config")
	if err != nil {
		t.Fatal(err)
	}
	return configuration.ID
}

// wantSilence fails when a text names something outside staging.
func wantSilence(t *testing.T, what string, answer any, err error) {
	t.Helper()
	text := asJSON(answer)
	if err != nil {
		text += err.Error()
	}
	var refused *ImportRefusedError
	if errors.As(err, &refused) {
		text += asJSON(refused.Mistakes)
	}
	for _, name := range []string{"production", "hidden"} {
		if strings.Contains(text, name) {
			t.Errorf("%s names %s: %s", what, name, text)
		}
	}
}

func TestImportWithATokenOfOneEnvironment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	token := f.stagingToken(11)

	// What stands outside of staging, made by an owner.
	mustImport(t, f.managedFixture, f.owner, importRequest(`name: hidden-import
envs: [{name: production}]
hosts: [{name: hidden-host, address: 192.0.2.70, env: production}]
templates: [{name: hidden-template, program: df}]
configs: [{name: hidden-config, file: nginx.yaml}]
assignments: [{name: hidden-assignment, config: hidden-config, env: production, targets: tier=web, maxTargets: 5}]
`))
	mustImport(t, f.managedFixture, f.owner, oneFile("name: hidden-env\nenvs: [{name: hidden-place}]\n"))
	// This one was made by hand, so it belongs to no import.
	loose := detect(hostedConfiguration(t, f), 1, 5)
	loose.Targets = domain.TargetRule{Selector: "environment=production"}
	if _, err := f.service.CreateConfigAssignment(ctx, f.operator, "hidden-loose", loose, ""); err != nil {
		t.Fatal(err)
	}
	schedule := scheduleSpec([]string{"uptime"})
	schedule.Targets, schedule.MaxTargets = &domain.TargetRule{Selector: "environment=staging"}, 50
	if _, err := f.service.CreateSchedule(ctx, f.operator, "hidden-schedule", schedule, ""); err != nil {
		t.Fatal(err)
	}

	// Hosts and assignments of staging, with a configuration that is there.
	text := "name: mine\nhosts: [{name: mine-1, address: 192.0.2.71, env: staging, tags: {tier: web}}]\n" +
		"assignments: [{name: mine-web, config: CONFIG, env: staging, targets: tier=web, maxTargets: 5}]\n"
	saved := mustImport(t, f.managedFixture, token, oneFile(strings.Replace(text, "CONFIG", "hidden-config", 1)))
	if !slices.Equal(actions(saved), []string{"new host mine-1", "new assignment mine-web"}) {
		t.Errorf("lines = %v", actions(saved))
	}
	if len(saved.Afterwards) != 1 || saved.Afterwards[0].Name != "" || !slices.Equal(saved.Afterwards[0].Hosts, []string{"mine-1"}) {
		t.Errorf("afterwards = %+v, want a schedule without its name", saved.Afterwards)
	}

	// What belongs to no environment is refused, and it is the same answer
	// whether it exists or not.
	for _, kind := range []string{"envs: [{name: NAME, description: other}]", "templates: [{name: NAME, program: df}]", "configs: [{name: NAME, file: nginx.yaml}]"} {
		var answers []string
		for _, name := range []string{"hidden-template", "hidden-config", "production", "zz-not-there"} {
			mistakes := refusedImport(t, f.managedFixture, token, importRequest("name: x\n"+strings.Replace(kind, "NAME", name, 1)+"\n"))
			answers = append(answers, strings.ReplaceAll(asJSON(mistakes), name, "NAME"))
			wantMistake(t, mistakes, 2, "in the whole workspace")
		}
		if slices.Sort(answers); len(slices.Compact(answers)) != 1 {
			t.Errorf("%s: the answers tell what exists: %v", kind, answers)
		}
	}
	// An environment of its own, as it is, may stand in the file. It stays outside.
	if list := mustImport(t, f.managedFixture, token, oneFile("name: own\nenvs: [{name: staging}]\n")); list.Changes {
		t.Errorf("list = %+v", list)
	}
	wantMistake(t, refusedImport(t, f.managedFixture, token, oneFile("name: own\nenvs: [{name: staging, protected: true}]\n")), 2, "in the whole workspace")

	// Names near to hidden ones, and hidden things under their own name.
	for what, wrong := range map[string]string{
		"a config":               strings.Replace(text, "CONFIG", "hidden-confi", 1),
		"an environment":         "name: x\nhosts: [{name: a, address: 192.0.2.72, env: productio}]\n",
		"an access entry":        "name: x\nhosts: [{name: a, address: 192.0.2.72, env: staging, access: deplo}]\n",
		"another assignment":     "name: x\nassignments: [{name: hidden-assignment, config: hidden-config, env: staging, targets: tier=web, maxTargets: 7, mode: enforce}]\n",
		"another import":         "name: hidden-import\nhosts: [{name: a, address: 192.0.2.72, env: staging}]\n",
		"an import of only envs": "name: hidden-env\nhosts: [{name: a, address: 192.0.2.72, env: staging}]\n",
		"another host":           "name: x\nhosts: [{name: hidden-host, address: 192.0.2.72, env: staging}]\n",
	} {
		_, err := saveImport(f.managedFixture, token, oneFile(wrong))
		if err == nil {
			t.Errorf("%s was accepted", what)
		}
		var refused *ImportRefusedError
		if errors.As(err, &refused) {
			for i := range refused.Mistakes { // what the file itself says is no news
				for _, own := range []string{`"hidden-confi"`, `"productio"`, `"hidden-import"`, `"hidden-env"`, "hidden-assignment", "hidden-host"} {
					refused.Mistakes[i].Message = strings.ReplaceAll(refused.Mistakes[i].Message, own, "")
					refused.Mistakes[i].Thing = strings.ReplaceAll(refused.Mistakes[i].Thing, own, "")
				}
			}
		}
		wantSilence(t, what, nil, err)
	}

	wantMistake(t, refusedImport(t, f.managedFixture, token, oneFile("name: x\nassignments: [{name: hidden-loose, config: hidden-config, env: staging, targets: tier=web, maxTargets: 7}]\n")),
		2, "this name is taken")
	taken := oneFile("name: x\nhosts: [{name: hidden-host, address: 192.0.2.72, env: staging}]\n")
	wantMistake(t, refusedImport(t, f.managedFixture, token, taken), 2, "this name is taken")
	wantMistake(t, refusedImport(t, f.managedFixture, f.owner, taken), 2, "there is a host with this name in production")

	readsOnlyItsImports(t, f, token)
}

func readsOnlyItsImports(t *testing.T, f *envFixture, token domain.Principal) {
	t.Helper()
	ctx := context.Background()
	for _, limit := range []int{0, 1} { // a page is filled from later ones
		page, err := f.service.ListImports(ctx, token, "", limit)
		if err != nil || len(page.Items) != 1 || page.Items[0].Name != "mine" {
			t.Fatalf("imports = %+v, %v", page, err)
		}
		wantSilence(t, "the list of imports", page, nil)
	}
	for _, name := range []string{"hidden-import", "hidden-env", "nope"} {
		_, detail := f.service.GetImport(ctx, token, name)
		_, numbers := f.service.ListImportNumbers(ctx, token, name, 0, 0)
		_, number := f.service.GetImportNumber(ctx, token, name, 1)
		for _, err := range []error{detail, numbers, number} {
			if !errors.Is(err, resource.ErrImportNotFound) {
				t.Errorf("%s = %v", name, err)
			}
		}
	}
	if detail, err := f.service.GetImport(ctx, token, "mine"); err != nil || len(detail.Things) != 2 {
		t.Errorf("its import = %+v, %v", detail, err)
	}
	if number, err := f.service.GetImportNumber(ctx, token, "mine", 1); err != nil || number.File == nil {
		t.Errorf("its file = %+v, %v", number, err)
	}
	other := token
	other.TokenEnvironments = map[int]domain.Role{f.production.ID: domain.RoleOperator}
	if _, err := f.service.GetImport(ctx, other, "mine"); !errors.Is(err, resource.ErrImportNotFound) {
		t.Errorf("a token of production sees it: %v", err)
	}

	// A number from when the import also held something of production keeps its
	// file to itself.
	both := "name: both\nhosts:\n  - {name: both-1, address: 192.0.2.80, env: staging}\n"
	mustImport(t, f.managedFixture, f.owner, oneFile(both+"  - {name: both-2, address: 192.0.2.81, env: production}\n"))
	if _, err := f.service.GetImport(ctx, token, "both"); !errors.Is(err, resource.ErrImportNotFound) {
		t.Errorf("an import of two environments = %v", err)
	}
	mustImport(t, f.managedFixture, f.owner, oneFile(both))
	if number, err := f.service.GetImportNumber(ctx, token, "both", 1); err != nil || !number.TextHidden || number.File != nil || len(number.Lines) != 0 {
		t.Errorf("number 1 = %+v, %v", number, err)
	}
	if number, err := f.service.GetImportNumber(ctx, token, "both", 2); err != nil || !number.TextHidden && strings.Contains(asJSON(number), "production") {
		t.Errorf("number 2 = %+v, %v", number, err)
	}

	// Neither going back nor exporting.
	for _, limited := range []domain.Principal{token, {UserID: token.UserID, WorkspaceID: token.WorkspaceID, Role: domain.RoleOperator, APITokenID: 12, TokenOnly: domain.TokenOnlyImport}} {
		if _, err := f.service.Rollback(ctx, limited, "mine", 1, ImportRequest{ValidateOnly: true}); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("rollback = %v", err)
		}
		if _, err := f.service.Export(ctx, limited, "", false); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("export = %v", err)
		}
	}
}

// A token that can only import has the rights of an operator for each line.
func TestImportWithATokenThatCanOnlyImport(t *testing.T) {
	t.Parallel()
	f := newEnvFixture(t)
	token := f.operator
	token.APITokenID, token.TokenOnly = 13, domain.TokenOnlyImport
	request := importRequest(strings.Replace(importShop, "    access: deploy\n", "", 1))
	result := mustImport(t, f.managedFixture, token, request)
	if len(result.Lines) != 6 {
		t.Errorf("lines = %v", actions(result))
	}
	wantMistake(t, refusedImport(t, f.managedFixture, token, importRequest(importShop)), 9, "only an owner can say")
	secret := ImportRequest{File: importfile.File{Name: "s.yaml", Text: "name: s\nconfigs: [{name: s, file: c.yaml}]\n"},
		Files: []importfile.File{{Name: "c.yaml", Text: string(secretDocument("00000000-0000-4000-8000-000000000000", 1))}}}
	wantMistake(t, refusedImport(t, f.managedFixture, token, secret), 2, "only a signed-in owner")
}
