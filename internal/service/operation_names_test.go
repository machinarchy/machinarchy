package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// listed returns the only listed run, and fails when its answer holds the
// argument that only some callers may see.
func listed(t *testing.T, f *managedFixture, who domain.Principal, secretShown bool) resource.OperationSummary {
	t.Helper()
	page, err := f.service.ListOperations(context.Background(), who, resource.OperationListFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("list = %+v, %v; want one run", page, err)
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "hunter2") != secretShown {
		t.Fatalf("list = %s, argument shown should be %v", encoded, secretShown)
	}
	return page.Items[0]
}

// A run is named by its command only to who may see its arguments, and its
// starter only to who may list members.
func TestListedRunsAreNamed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 1)
	if _, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("mysql", "-phunter2", "a b")); err != nil {
		t.Fatal(err)
	}
	ownerToken := f.owner
	ownerToken.APITokenID = 9
	host, err := f.service.GetHost(ctx, f.owner, hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	// Operator where the run went, and operator somewhere else (ADR-131 §2).
	lead, elsewhere := f.reader, f.reader
	lead.EnvironmentRoles = map[int]domain.Role{host.Metadata.EnvironmentID: domain.RoleOperator}
	elsewhere.EnvironmentRoles = map[int]domain.Role{host.Metadata.EnvironmentID + 1000: domain.RoleOperator}

	for name, c := range map[string]struct {
		who    domain.Principal
		shown  bool
		person string
	}{
		"owner":             {f.owner, true, "operator"},
		"owner's API token": {ownerToken, true, ""},
		"starter":           {f.operator, true, "operator"},
		"reader":            {f.reader, false, ""},
		"role there":        {lead, true, ""},
		"role elsewhere":    {elsewhere, false, ""},
	} {
		got := listed(t, f, c.who, c.shown)
		title := ""
		if c.shown {
			title = "mysql -phunter2 'a b'"
		}
		if got.Title != title || got.TitleHidden == c.shown || got.CreatedByName != c.person || got.Template != nil {
			t.Errorf("%s: list = %+v; want title %q and person %q", name, got, title, c.person)
		}
		if got.Command != "" || got.CreatedByUsername != "" || got.HostEnvironments != nil {
			t.Errorf("%s: the service passed on what only it may read: %+v", name, got)
		}
	}
}

// Who may not see arguments still learns which template ran.
func TestListedTemplateRunNamesTheTemplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 1)
	if _, err := f.service.CreateRunTemplate(ctx, f.operator, "greet", echoTemplate()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.SubmitFromTemplate(ctx, f.operator, TemplateRunRequest{
		Template: TemplateRun{Ref: "greet", Values: map[string]string{"word": "hunter2"}}, HostIDs: hosts}); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, f, f.operator, true); got.Title != "echo hunter2" || got.Template == nil || got.Template.Name != "greet" {
		t.Errorf("operator: list = %+v", got)
	}
	if got := listed(t, f, f.reader, false); got.Title != "" || !got.TitleHidden || got.Template == nil || got.Template.Name != "greet" {
		t.Errorf("reader: list = %+v", got)
	}
}

// A limited token sees a command only with runs:execute in the environment of
// every host of the run.
func TestListedRunsForALimitedToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	if _, err := f.service.SubmitOperation(ctx, f.owner, []resource.ID{f.stagingHost, f.productionHost}, run("mysql", "-phunter2")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		staging, production domain.Role
		shown               bool
	}{
		"operator in both":         {domain.RoleOperator, domain.RoleOperator, true},
		"reader in one of the two": {domain.RoleOperator, domain.RoleReader, false},
		"reader in the other":      {domain.RoleReader, domain.RoleOperator, false},
		"reader in both":           {domain.RoleReader, domain.RoleReader, false},
	} {
		token := f.owner // the workspace role of a limited token decides nothing
		token.APITokenID = 9
		token.TokenEnvironments = map[int]domain.Role{f.staging.ID: c.staging, f.production.ID: c.production}
		got := listed(t, f.managedFixture, token, c.shown)
		if got.TitleHidden == c.shown {
			t.Errorf("%s: list = %+v, want title shown %v", name, got, c.shown)
		}
		if n := got.Targets[resource.TargetPending]; n != 2 {
			t.Errorf("%s: %d hosts, want 2", name, n)
		}
	}

	// Without a known place for its hosts nothing is shown.
	token := f.owner
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	for _, environments := range [][]int{nil, {0}, {f.staging.ID, 0}, {f.production.ID}} {
		summary := resource.OperationSummary{Command: "mysql -phunter2", HostEnvironments: environments}
		if nameOperation(token, &summary); summary.Title != "" || !summary.TitleHidden {
			t.Errorf("environments %v: summary = %+v", environments, summary)
		}
	}
}
