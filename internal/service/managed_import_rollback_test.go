package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func rollback(t *testing.T, f *managedFixture, principal domain.Principal, to uint64) (list, saved *ImportResult) {
	t.Helper()
	ctx := context.Background()
	list, err := f.service.Rollback(ctx, principal, "shop", to, ImportRequest{ValidateOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	saved, err = f.service.Rollback(ctx, principal, "shop", to, ImportRequest{ExpectHash: list.Hash, ConfirmEnvironment: list.ConfirmEnvironment})
	if err != nil {
		t.Fatal(err)
	}
	return list, saved
}

func TestImportRollback(t *testing.T) { onEngines(t, importRollback) }

func importRollback(t *testing.T, f *managedFixture) {
	ctx := context.Background()
	importProfile(t, f, "deploy")
	commit := &resource.ConfigSource{Repository: "https://git.example.com/ops/shop.git", Commit: strings.Repeat("a", 40), Path: "shop.yaml"}
	first := importRequest(importShop)
	first.Source = commit
	mustImport(t, f, f.owner, first)
	second := importRequest(strings.Replace(importShop, "templates:\n", hostLine("web-03", "")+"templates:\n", 1))
	second.Files[1].Text = "one\n2\nthree\n"
	mustImport(t, f, f.owner, second)

	list, saved := rollback(t, f, f.owner, 1)
	want := []string{"same env staging", "same host web-01", "same host web-02", "same template disk-space", "changed config nginx", "changed assignment web-nginx", "left host web-03"}
	if !slices.Equal(actions(list), want) || list.Number != 3 || !list.Changes || !slices.Equal(actions(saved), want) || saved.Number != 3 {
		t.Fatalf("list %v number %d, saved number %d", actions(list), list.Number, saved.Number)
	}
	revision, err := f.service.GetConfigurationRevision(ctx, f.owner, "nginx", 3)
	if err != nil || !strings.Contains(string(revision.Document), `one\ntwo\nthree`) || revision.Source == nil || revision.Source.Commit != commit.Commit {
		t.Errorf("version 3 = %+v, %v", revision, err)
	}
	numbers, err := f.service.ListImportNumbers(ctx, f.owner, "shop", 0, 0)
	if err != nil || len(numbers.Items) != 3 || numbers.Items[0].Source == nil || numbers.Items[1].Source != nil || numbers.Items[2].Source.Path != "shop.yaml" {
		t.Errorf("numbers = %+v, %v", numbers, err)
	}
	// What came later is still there.
	if id := hostIDNamed(t, f, "web-03"); id == "" {
		t.Error("web-03 is gone")
	}
	// Once more: nothing to do, and no number.
	if list, _ = rollback(t, f, f.owner, 1); list.Changes || list.Number != 3 {
		t.Errorf("again = %+v", list)
	}
}

func TestImportRollbackIsRefused(t *testing.T) {
	f := newManagedFixture(t)
	ctx := context.Background()
	text := strings.ReplaceAll(importShop, "    access: deploy\n", "")
	mustImport(t, f, f.owner, importRequest(text))
	look := ImportRequest{ValidateOnly: true}
	for name, c := range map[string]struct {
		principal domain.Principal
		ref       string
		number    uint64
		request   ImportRequest
		want      error
	}{
		"a reader":            {f.reader, "shop", 1, look, domain.ErrPermissionDenied},
		"an unknown import":   {f.owner, "none", 1, look, resource.ErrImportNotFound},
		"an unknown number":   {f.owner, "shop", 9, look, resource.ErrImportNotFound},
		"number zero":         {f.owner, "shop", 0, look, resource.ErrImportNotFound},
		"a save with no list": {f.owner, "shop", 1, ImportRequest{}, domain.ErrInvalidInput},
	} {
		if _, err := f.service.Rollback(ctx, c.principal, c.ref, c.number, c.request); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := importRequest(text)
	bad.ValidateOnly, bad.Source = true, &resource.ConfigSource{Repository: "https://user:token@git.example.com/x", Commit: strings.Repeat("a", 40), Path: "shop.yaml"}
	if _, err := f.service.Import(ctx, f.owner, bad); !errors.Is(err, domain.ErrInvalidInput) || strings.Contains(err.Error(), "token") {
		t.Errorf("a source with a token: %v", err)
	}
	for i := range resource.KeptImportFiles {
		next := importRequest(text)
		next.Files[1].Text = strings.Repeat("x", i+1) + "\n"
		mustImport(t, f, f.owner, next)
	}
	if _, err := f.service.Rollback(ctx, f.owner, "shop", 1, look); !errors.Is(err, resource.ErrImportFileGone) {
		t.Errorf("a file that is gone: %v", err)
	}
}

func hostIDNamed(t *testing.T, f *managedFixture, name string) resource.ID {
	t.Helper()
	page, err := f.service.ListHosts(context.Background(), f.owner, HostQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range page.Items {
		if host.Metadata.Name == name {
			return host.Metadata.ID
		}
	}
	return ""
}
