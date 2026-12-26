package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func oneFile(text string) ImportRequest {
	return ImportRequest{File: importfile.File{Name: "x.yaml", Text: text}}
}

func hostLine(name, more string) string {
	return fmt.Sprintf("  - {name: %s, address: '192.0.2.9:%d', env: staging, access: none%s}\n", name, 1000+len(name)*7+int(name[len(name)-1]), more)
}

func TestImportNumbers(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		first := importRequest(importShop)
		if saved := mustImport(t, f, f.owner, first); saved.Number != 1 || !saved.Changes {
			t.Fatalf("saved = %+v", saved)
		}
		if again := mustImport(t, f, f.owner, first); again.Number != 1 || again.Changes {
			t.Errorf("again = %+v", again)
		}
		// The largest number of kept files, and two more.
		for i := 2; i <= resource.KeptImportFiles+2; i++ {
			next := importRequest(importShop)
			next.Files[1].Text = fmt.Sprint("the text of number ", i, "\n")
			if saved := mustImport(t, f, f.operator, next); saved.Number != uint64(i) {
				t.Fatalf("number %d = %+v", i, saved)
			}
		}
		numbers, err := f.service.ListImportNumbers(ctx, f.reader, "shop", 0, 0)
		if err != nil || len(numbers.Items) != resource.KeptImportFiles+2 {
			t.Fatalf("numbers = %+v, %v", numbers, err)
		}
		if newest := numbers.Items[0]; newest.Number != 12 || newest.CreatedBy.UserID != f.operator.UserID || newest.New != 0 || newest.Changed != 2 || newest.CreatedAt.IsZero() {
			t.Errorf("newest = %+v", newest)
		}
		page, err := f.service.ListImportNumbers(ctx, f.reader, "shop", 12, 1)
		if err != nil || len(page.Items) != 1 || page.Items[0].Number != 11 || page.NextCursor != "11" {
			t.Errorf("page = %+v, %v", page, err)
		}
		for number, gone := range map[uint64]bool{1: true, 2: true, 3: false, 12: false} {
			detail, err := f.service.GetImportNumber(ctx, f.owner, "shop", number)
			if err != nil || detail.FileGone != gone || (detail.File == nil) != gone {
				t.Fatalf("number %d = %+v, %v", number, detail, err)
			}
			if !gone && (detail.File.Text != importShop || detail.Files[1].Text != fmt.Sprint("the text of number ", number, "\n") || len(detail.Lines) != 6) {
				t.Errorf("number %d = %+v", number, detail)
			}
		}
		hidden, err := f.service.GetImportNumber(ctx, f.reader, "shop", 12)
		if err != nil || !hidden.TextHidden || hidden.File != nil || hidden.Files != nil || hidden.Lines != nil {
			t.Errorf("for a reader = %+v, %v", hidden, err)
		}
		if found := columnsWith(t, f.stores, "the text of number 12"); len(found) != 0 {
			t.Errorf("the text stands in %v", found)
		}

		detail, err := f.service.GetImport(ctx, f.reader, "shop")
		if err != nil || len(detail.Things) != 6 || detail.Latest.Number != 12 {
			t.Fatalf("detail = %+v, %v", detail, err)
		}
		if _, err := f.service.GetImport(ctx, f.owner, "none"); !errors.Is(err, resource.ErrImportNotFound) {
			t.Errorf("an unknown import = %v", err)
		}
		list, err := f.service.ListImports(ctx, f.reader, "", 0)
		if err != nil || len(list.Items) != 1 || list.Items[0].Name != "shop" {
			t.Errorf("imports = %+v, %v", list, err)
		}
	})
}

func TestImportLeavesAndTakes(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		envs := "name: a\nenvs: [{name: staging}]\nhosts:\n"
		tagged := envs + hostLine("one", ", tags: {tier: web, zone: b}") + hostLine("two", "")
		mustImport(t, f, f.owner, oneFile(tagged))
		page, err := f.service.ListHosts(ctx, f.owner, HostQuery{})
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("hosts = %+v, %v", page, err)
		}
		one := page.Items[slices.IndexFunc(page.Items, func(h resource.Host) bool { return h.Metadata.Name == "one" })]
		if _, err := f.service.SetHostLabels(ctx, f.owner, one.Metadata.ID, one.Metadata.Revision, map[string]string{"tier": "web", "zone": "b", "mine": "yes"}); err != nil {
			t.Fatal(err)
		}

		// The tag that the import brought goes away with its line, the one that
		// somebody else added stays. A host without a line stays too.
		result := mustImport(t, f, f.owner, oneFile(envs+hostLine("one", ", tags: {tier: web}")))
		if got := actions(result); !slices.Equal(got, []string{"same env staging", "changed host one", "left host two"}) || !slices.Contains(result.Lines[1].What, "without tag zone") {
			t.Fatalf("lines = %+v", result.Lines)
		}
		if result.Lines[2].Env != "staging" {
			t.Errorf("left = %+v", result.Lines[2])
		}
		host, err := f.service.GetHost(ctx, f.owner, one.Metadata.ID)
		if err != nil || fmt.Sprint(host.Metadata.Labels) != "map[mine:yes tier:web]" {
			t.Errorf("tags = %v, %v", host.Metadata.Labels, err)
		}
		if page, _ = f.service.ListHosts(ctx, f.owner, HostQuery{}); len(page.Items) != 2 {
			t.Errorf("a host was deleted: %+v", page.Items)
		}

		// Now it belongs to nothing, so another import can take it, and says so.
		other := "name: b\nhosts:\n" + hostLine("two", "")
		if got := actions(mustImport(t, f, f.owner, oneFile(other))); !slices.Equal(got, []string{"taken host two"}) {
			t.Errorf("taken = %v", got)
		}
		if again := mustImport(t, f, f.owner, oneFile(other)); again.Changes || again.Number != 1 {
			t.Errorf("again = %+v", again)
		}
		detail, err := f.service.GetImport(ctx, f.owner, "b")
		if err != nil || len(detail.Things) != 1 || !detail.Things[0].Existed || detail.Things[0].Env != "staging" {
			t.Errorf("b = %+v, %v", detail, err)
		}
		mistakes := refusedImport(t, f, f.owner, oneFile(tagged))
		wantMistake(t, mistakes, 5, `it belongs to the import "b"`)

		// What is deleted by hand belongs to nothing, and comes back as new.
		if err := f.service.DeleteHost(ctx, f.owner, one.Metadata.ID, host.Metadata.Revision); err != nil {
			t.Fatal(err)
		}
		if got := actions(mustImport(t, f, f.owner, oneFile(envs+hostLine("one", "")))); !slices.Equal(got, []string{"same env staging", "new host one"}) {
			t.Errorf("after a delete = %v", got)
		}
	})
}

func TestImportRefusesAnOldList(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		text := "name: a\nenvs: [{name: staging}]\nhosts:\n" + hostLine("one", ", tags: {tier: web}")
		mustImport(t, f, f.owner, oneFile(text))
		page, err := f.service.ListHosts(ctx, f.owner, HostQuery{})
		if err != nil {
			t.Fatal(err)
		}
		request := oneFile(strings.Replace(text, "tier: web", "tier: db", 1))
		look := request
		look.ValidateOnly = true
		list := mustImport(t, f, f.owner, look)
		if _, err := f.service.SetHostLabels(ctx, f.owner, page.Items[0].Metadata.ID, page.Items[0].Metadata.Revision, map[string]string{"tier": "web", "by": "hand"}); err != nil {
			t.Fatal(err)
		}
		request.ExpectHash = list.Hash
		_, err = f.service.Import(ctx, f.owner, request)
		var changed *ImportListChangedError
		if !errors.As(err, &changed) || !errors.Is(err, resource.ErrConflict) || changed.List.Hash == list.Hash || len(changed.List.Lines) != 2 {
			t.Fatalf("err = %v", err)
		}
		if host, err := f.service.GetHost(ctx, f.owner, page.Items[0].Metadata.ID); err != nil || host.Metadata.Labels["tier"] != "web" {
			t.Errorf("something was saved: %+v, %v", host, err)
		}
		// Another file than the one that was listed.
		request = look
		request.ValidateOnly, request.ExpectHash = false, changed.List.Hash
		request.File.Text = strings.Replace(text, "tier: web", "tier: cache", 1)
		if _, err := f.service.Import(ctx, f.owner, request); !errors.As(err, &changed) {
			t.Errorf("another file = %v", err)
		}
		request.ExpectHash = ""
		if _, err := f.service.Import(ctx, f.owner, request); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("without a list = %v", err)
		}
	})
}

func TestTwoImportsAtOnce(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		mustImport(t, f, f.owner, oneFile("name: base\nenvs: [{name: staging}]\n"))
		// One name twice, and two names that bring the same host.
		for _, names := range [][2]string{{"same", "same"}, {"first", "second"}} {
			var wait sync.WaitGroup
			errs := make([]error, 2)
			requests := make([]ImportRequest, 2)
			for i := range requests {
				request := oneFile("name: " + names[i] + "\nhosts:\n" + hostLine("h-"+names[0], ""))
				request.ValidateOnly = true
				list := mustImport(t, f, f.owner, request)
				request.ValidateOnly, request.ExpectHash = false, list.Hash
				requests[i] = request
			}
			for i, request := range requests {
				wait.Go(func() { _, errs[i] = f.service.Import(ctx, f.owner, request) })
			}
			wait.Wait()
			saved := 0
			for _, err := range errs {
				if err == nil {
					saved++
				}
			}
			if saved != 1 {
				t.Errorf("%v: %v", names, errs)
			}
		}
	})
}

func TestImportAudit(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		look := importRequest(importShop)
		look.ValidateOnly = true
		mustImport(t, f, f.owner, look)
		if events, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Action: domain.AuditImportSaved}); err != nil || len(events) != 0 {
			t.Fatalf("a list has events: %+v, %v", events, err)
		}
		mustImport(t, f, f.owner, importRequest(importShop))
		events, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		named := map[string]int{}
		for _, event := range events {
			if event.Details["import"] == "shop" && event.Details["import_number"] == "1" {
				named[event.TargetType]++
			}
		}
		for _, target := range []string{domain.AuditTargetEnvironment, domain.AuditTargetResourceHost, domain.AuditTargetRunTemplate,
			domain.AuditTargetConfiguration, domain.AuditTargetAssignment, domain.AuditTargetImport} {
			if named[target] == 0 {
				t.Errorf("no event of %s names the import: %v", target, named)
			}
		}
		if err := f.service.DeleteRunTemplate(ctx, f.owner, "disk-space"); err != nil {
			t.Fatal(err)
		}
		if events, err = f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Action: domain.AuditRunTemplateDeleted}); err != nil || len(events) != 1 || events[0].Details["import"] != "" {
			t.Errorf("by hand = %+v, %v", events, err)
		}
	})
}

// TestImportFileIsForWhoRuns: who may run commands in staging only reads the
// file of an import that holds nothing else, and cannot change another one.
func TestImportFileIsForWhoRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	mustImport(t, f.managedFixture, f.owner, oneFile("name: here\nhosts:\n"+hostLine("one", "")))
	mustImport(t, f.managedFixture, f.owner, oneFile("name: both\nhosts:\n"+hostLine("two", "")+strings.Replace(hostLine("three", ""), "staging", "production", 1)))
	mustImport(t, f.managedFixture, f.owner, oneFile("name: programs\ntemplates: [{name: t, program: df}]\nhosts:\n"+hostLine("four", "")))
	for name, hidden := range map[string]bool{"here": false, "both": true, "programs": true} {
		detail, err := f.service.GetImportNumber(ctx, f.member, name, 1)
		if err != nil || detail.TextHidden != hidden || (detail.File == nil) != hidden || (detail.Lines == nil) != hidden {
			t.Errorf("%s = %+v, %v", name, detail, err)
		}
	}
	mustImport(t, f.managedFixture, f.member, oneFile("name: here\nhosts:\n"+hostLine("one", ", tags: {a: b}")))
	for _, name := range []string{"both", "programs"} {
		mistakes := refusedImport(t, f.managedFixture, f.member, oneFile("name: "+name+"\nhosts:\n"+hostLine("five", "")))
		wantMistake(t, mistakes, 1, "holds things that you may not change")
	}
}
