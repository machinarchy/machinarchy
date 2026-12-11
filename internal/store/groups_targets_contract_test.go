package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
)

// Preview, submit and the Host list resolve groups the same way on every
// engine (ADR-071 §2, §3, §7).
func testHostGroupTargets(t *testing.T, f *fixture) {
	ctx := context.Background()
	secretService, err := secrets.New(f.stores.Management, &secrets.LocalProvider{KeyID: "k", Key: []byte("0123456789abcdef0123456789abcdef")},
		secrets.DenyAllResolutionAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := service.NewManagedResourceService(service.ManagedResourceDeps{Hosts: f.stores.ResourceHosts, Profiles: f.stores.ResourceProfiles,
		Operations: f.stores.Operations, ExecutionPolicy: func() domain.ExecutionPolicy { return domain.ExecutionPolicy{Enabled: true, AllowAny: true} }, Secrets: secretService})
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: f.member(t, "owner", domain.RoleOwner).ID, WorkspaceID: 1, Role: domain.RoleOwner}
	secret, err := secretService.Create(ctx, owner, secrets.Input{Name: "ssh", Purpose: secrets.PurposeSSHCredential, Value: "value"})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := app.CreateAccessProfile(ctx, owner, "deploy", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword,
		Credential: resource.SecretReference{ID: secret.ID, Version: secret.CurrentVersion}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[string]*resource.Host{}
	for name, labels := range map[string]map[string]string{
		"web-1":   {"tier": "web"},
		"web-2":   {"tier": "web", "zone": "a"},
		"db-1":    {"tier": "db"},
		"cache-1": {"tier": "cache"},
	} {
		host, err := app.CreateHost(ctx, owner, name, labels,
			resource.HostSpec{AccessProfileID: profile.ID, AccessTarget: resource.HostAccessTarget{Endpoint: name + ".example.test:22"}})
		if err != nil {
			t.Fatal(err)
		}
		hosts[name] = host
	}
	facts := f.stores.Operations.(resource.HostFactsRepository)
	packages := f.stores.Operations.(resource.HostPackagesRepository)
	collected := time.Now().UTC().Add(-time.Minute)
	for name, arch := range map[string]string{"web-1": "amd64", "db-1": "arm64"} {
		if err := facts.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: 1, HostID: hosts[name].Metadata.ID, CollectedAt: collected,
			OSPlatform: "linux", Architecture: arch, LogicalCPUs: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for name, inventory := range map[string]struct {
		installed string
		truncated bool
	}{"web-1": {installed: "nginx"}, "db-1": {installed: "postgresql"}, "cache-1": {installed: "redis", truncated: true}} {
		if err := packages.SaveHostPackages(ctx, resource.HostPackages{WorkspaceID: 1, HostID: hosts[name].Metadata.ID, CollectedAt: collected,
			Manager: "dpkg", Truncated: inventory.truncated,
			Packages: []resource.HostPackage{{Name: inventory.installed, Version: "1", Architecture: "amd64"}}}); err != nil {
			t.Fatal(err)
		}
	}
	groups := map[string]*resource.HostGroup{}
	define := func(name, selector string, includes ...string) {
		t.Helper()
		group, err := app.CreateHostGroup(ctx, owner, name, resource.HostGroupSpec{Selector: selector, Includes: includes})
		if err != nil {
			t.Fatalf("create group %s: %v", name, err)
		}
		groups[name] = group
	}
	define("web", "tier=web")
	define("db", "tier=db")
	define("left", "", "web")
	define("right", "", "web", "db")
	define("diamond", "", "left", "right")
	define("by-name", "name=cache-*")
	define("not-amd64", "facts.arch!=amd64")
	define("no-nginx", "!facts.package.nginx")
	define("nginx", "facts.package.nginx")

	names := func(list []resource.Host) string {
		out := make([]string, len(list))
		for i := range list {
			out[i] = list[i].Metadata.Name
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	preview := func(rule domain.TargetRule) *resource.HostTargetSet {
		t.Helper()
		set, err := app.PreviewTargets(ctx, owner, rule)
		if err != nil {
			t.Fatalf("preview %+v: %v", rule, err)
		}
		return set
	}
	for _, tc := range []struct {
		groups   []string
		selector string
		want     string
	}{
		{groups: []string{"web"}, want: "web-1,web-2"},
		{groups: []string{string(groups["db"].ID), "web"}, want: "db-1,web-1,web-2"},
		{groups: []string{"diamond"}, want: "db-1,web-1,web-2"},
		// One member's labels must not drop another member's Hosts.
		{groups: []string{"db", "by-name"}, want: "cache-1,db-1"},
		{groups: []string{"diamond"}, selector: "zone=a", want: "web-2"},
		{groups: []string{"diamond", "by-name"}, selector: "tier!=web", want: "cache-1,db-1"},
		// Unknown facts and incomplete inventories satisfy no negation...
		{groups: []string{"not-amd64"}, want: "db-1"},
		{groups: []string{"no-nginx"}, want: "db-1"},
		// ...but another branch may still bring the Host in.
		{groups: []string{"no-nginx", "by-name"}, want: "cache-1,db-1"},
		{groups: []string{"nginx", "not-amd64"}, want: "db-1,web-1"},
		{groups: []string{"diamond"}, selector: "facts.package.nginx", want: "web-1"},
	} {
		rule := domain.TargetRule{Groups: tc.groups, Selector: tc.selector}
		set := preview(rule)
		again := preview(rule)
		if names(set.Matched) != tc.want || !slices.Equal(set.Groups, tc.groups) || again.TargetsHash != set.TargetsHash ||
			names(again.Matched) != tc.want {
			t.Errorf("%v %q = %s, want %s", tc.groups, tc.selector, names(set.Matched), tc.want)
		}
		if len(tc.groups) == 1 {
			var listed []resource.Host
			query := service.HostQuery{Group: tc.groups[0], Selector: tc.selector, Limit: 1}
			for {
				page, err := app.ListHosts(ctx, owner, query)
				if err != nil {
					t.Fatalf("list %v: %v", tc.groups, err)
				}
				listed = append(listed, page.Items...)
				if page.NextCursor == "" {
					break
				}
				query.After = resource.ID(page.NextCursor)
			}
			if names(listed) != tc.want {
				t.Errorf("list %v %q = %s, want %s", tc.groups, tc.selector, names(listed), tc.want)
			}
		}
	}

	run := service.TaskRequest{Task: resource.ExecTask([]string{"true"}, false, 60), Concurrency: 1}
	rule := domain.TargetRule{Groups: []string{"diamond"}, Include: []string{"cache-1"}, Exclude: []string{"web-1"}}
	set := preview(rule)
	if names(set.Matched) != "cache-1,db-1,web-2" || names(set.Excluded) != "web-1" {
		t.Fatalf("include and exclude = %s / %s", names(set.Matched), names(set.Excluded))
	}
	operation, err := app.SubmitOperationForRule(ctx, owner, rule, set.TargetsHash, run)
	if err != nil {
		t.Fatal(err)
	}
	var submitted, previewed []resource.ID
	for _, target := range operation.Spec.Targets {
		submitted = append(submitted, target.HostID)
	}
	for _, host := range set.Matched {
		previewed = append(previewed, host.Metadata.ID)
	}
	slices.Sort(submitted)
	slices.Sort(previewed)
	if !slices.Equal(submitted, previewed) {
		t.Fatalf("submitted %v, previewed %v", submitted, previewed)
	}

	unknown := domain.TargetRule{Groups: []string{"web", "nope"}, Include: []string{"db-1"}}
	if _, err := app.PreviewTargets(ctx, owner, unknown); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("preview of an unknown group = %v", err)
	}
	if _, err := app.SubmitOperationForRule(ctx, owner, unknown, "", run); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("submit to an unknown group = %v", err)
	}
	if _, err := app.ListHosts(ctx, owner, service.HostQuery{Group: "nope"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("list of an unknown group = %v", err)
	}

	// An edit that changes the set breaks a submission bound to the preview.
	if _, err := app.UpdateHostGroup(ctx, owner, groups["db"].ID, 1, resource.HostGroupSpec{Selector: "tier=none"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SubmitOperationForRule(ctx, owner, rule, set.TargetsHash, run); !errors.Is(err, resource.ErrTargetsChanged) {
		t.Fatalf("submit after a group edit = %v", err)
	}

	// A cycle written past the checks fails the resolution; it does not loop.
	// #nosec G202 -- generated IDs.
	if _, err := f.stores.DB.ExecContext(ctx, `INSERT INTO host_group_includes(workspace_id,group_id,included_id) VALUES(1,'`+
		string(groups["web"].ID)+`','`+string(groups["diamond"].ID)+`')`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.PreviewTargets(ctx, owner, rule); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("preview of a stored cycle = %v", err)
	}
	if _, err := app.ListHosts(ctx, owner, service.HostQuery{Group: "diamond"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("list of a stored cycle = %v", err)
	}
}
