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
	"github.com/machinarchy/machinarchy/internal/secrets"
)

func leftOut(export *ImportExport) (out []string) {
	for _, one := range export.LeftOut {
		out = append(out, one.Kind+" "+one.Name)
	}
	return out
}

func exportFile(t *testing.T, f *managedFixture, name string, folder bool) *ImportExport {
	t.Helper()
	export, err := f.service.Export(context.Background(), f.owner, name, folder)
	if err != nil {
		t.Fatal(err)
	}
	return export
}

// allSame brings an export in again: nothing may differ.
func allSame(t *testing.T, f *managedFixture, export *ImportExport, action string) {
	t.Helper()
	list, err := f.service.Import(context.Background(), f.owner, ImportRequest{File: export.File, Files: export.Files, ValidateOnly: true})
	var refused *ImportRefusedError
	if errors.As(err, &refused) {
		t.Fatalf("refused: %+v\n%s", refused.Mistakes, export.File.Text)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range list.Lines {
		if line.Action != action {
			t.Errorf("%+v\n%s", line, export.File.Text)
		}
	}
	if len(list.Lines) == 0 {
		t.Error("the list is empty")
	}
}

func TestExportThenImportIsTheSame(t *testing.T) { onEngines(t, exportThenImport) }

func exportThenImport(t *testing.T, f *managedFixture) {
	ctx := context.Background()
	importProfile(t, f, "deploy")
	request := importRequest(importShop + `  - name: pinned
    config: nginx
    env: staging
    targets: web-01
    except: web-02
    maxTargets: 2
    mode: enforce
`)
	request.File.Text = strings.Replace(request.File.Text, "    access: deploy\n", "    access: deploy\n    hostKey: SHA256:"+strings.Repeat("A", 43)+"\n", 1)
	mustImport(t, f, f.owner, request)
	// A newer version that no assignment has yet.
	if _, err := f.service.PublishConfigurationRevision(ctx, f.owner, "nginx", 1, []byte(strings.Replace(importNginx, "contentFile: nginx.conf", `content: "new\n"`, 1)), nil, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []bool{false, true} {
		export := exportFile(t, f, "shop", folder)
		allSame(t, f, export, ImportSame)
		if len(export.LeftOut) > 0 || (len(export.Files) > 0) != folder || !strings.Contains(export.File.Text, "revision: 1") {
			t.Errorf("%+v", export)
		}
		if strings.Contains(export.File.Text, "SHA256:") || !strings.Contains(strings.Join(export.Notes, "\n"), "SSH key") {
			t.Errorf("a host key must be left out and named: %v\n%s", export.Notes, export.File.Text)
		}
		for _, file := range append(export.Files, export.File) {
			if strings.Contains(file.Text, "key material") {
				t.Error("the export holds a secret")
			}
		}
	}
	if _, err := f.service.Export(ctx, f.owner, "nothing", false); !errors.Is(err, resource.ErrImportNotFound) {
		t.Errorf("an unknown import: %v", err)
	}
}

// Without a name everything is written, whoever made it, and what a file cannot
// say is named.
func TestExportEverything(t *testing.T) {
	f := newManagedFixture(t)
	ctx := context.Background()
	mustImport(t, f, f.owner, oneFile("name: other\nenvs: [{name: staging}]\nhosts:\n"+hostLine("web-01", "")))
	if _, err := f.service.CreateRunTemplate(ctx, f.owner, "uptime", resource.RunTemplateSpec{Program: "uptime"}); err != nil {
		t.Fatal(err)
	}
	export := exportFile(t, f, "", false)
	if !strings.Contains(export.File.Text, "name: uptime") || !strings.Contains(export.File.Text, "name: web-01") {
		t.Errorf("%s", export.File.Text)
	}
	if !strings.Contains(strings.Join(export.Notes, "\n"), "other") {
		t.Errorf("the notes must name the import that has some of it: %v", export.Notes)
	}
}

func TestExportNamesWhatItLeavesOut(t *testing.T) {
	f := newManagedFixture(t)
	ctx := context.Background()
	mustImport(t, f, f.owner, importRequest(strings.ReplaceAll(importShop, "    access: deploy\n", "")))
	assignment, err := f.service.GetConfigAssignment(ctx, f.owner, "web-nginx")
	if err != nil {
		t.Fatal(err)
	}
	spec := assignment.ConfigAssignmentSpec
	spec.Targets = domain.TargetRule{All: true}
	if _, err := f.service.UpdateConfigAssignment(ctx, f.owner, "web-nginx", assignment.ResourceVersion, spec, ""); err != nil {
		t.Fatal(err)
	}
	export := exportFile(t, f, "shop", false)
	if got := leftOut(export); !slices.Equal(got, []string{"assignment web-nginx"}) || strings.Contains(export.File.Text, "assignments:") {
		t.Errorf("%v\n%s", export.LeftOut, export.File.Text)
	}
	if got := actions(mustLook(t, f, export)); !slices.Contains(got, "left assignment web-nginx") || slices.ContainsFunc(got, func(line string) bool {
		return line != "left assignment web-nginx" && !strings.HasPrefix(line, "same ")
	}) {
		t.Errorf("%v", got)
	}
}

func mustLook(t *testing.T, f *managedFixture, export *ImportExport) *ImportResult {
	t.Helper()
	list, err := f.service.Import(context.Background(), f.owner, ImportRequest{File: export.File, Files: export.Files, ValidateOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// A configuration may name a secret, but its value never stands in the file, and
// the servers that get it are accepted by an owner.
func TestExportWithASecret(t *testing.T) {
	f := newManagedFixture(t)
	ctx := context.Background()
	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: "very secret value"})
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, f, f.owner, ImportRequest{File: importfile.File{Name: "x.yaml", Text: "name: x\nenvs: [{name: staging}]\nhosts:\n" + hostLine("web-01", "") + "configs: [{name: app, file: app.yaml}]\n"},
		Files: []importfile.File{{Name: "app.yaml", Text: string(secretDocument(secret.ID, 1))}}})
	configuration, err := f.service.GetConfiguration(ctx, f.owner, "app")
	if err != nil {
		t.Fatal(err)
	}
	rule := domain.TargetRule{Selector: "environment=staging"}
	set, err := f.service.PreviewTargets(ctx, f.owner, rule)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateConfigAssignment(ctx, f.owner, "app-web", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Targets: rule, MaxTargets: 1}, set.TargetsHash); err != nil {
		t.Fatal(err)
	}
	allSame(t, f, exportFile(t, f, "x", true), ImportSame)
	export := exportFile(t, f, "", true)
	if got := leftOut(export); !slices.Equal(got, []string{"assignment app-web"}) || !strings.Contains(strings.Join(export.Notes, "\n"), "app") {
		t.Errorf("%v %v", export.LeftOut, export.Notes)
	}
	for _, file := range append(export.Files, export.File) {
		if strings.Contains(file.Text, "very secret") {
			t.Error("the export holds the secret")
		}
	}
}

func TestExportRights(t *testing.T) {
	f := newManagedFixture(t)
	ctx := context.Background()
	mustImport(t, f, f.owner, importRequest(strings.ReplaceAll(importShop, "    access: deploy\n", "")))
	if _, err := f.service.Export(ctx, f.reader, "shop", false); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("a viewer: %v", err)
	}
	limited := f.owner
	limited.APITokenID, limited.TokenEnvironments = 7, map[int]domain.Role{1: domain.RoleOperator}
	if _, err := f.service.Export(ctx, limited, "shop", false); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("a token for one environment: %v", err)
	}
}
