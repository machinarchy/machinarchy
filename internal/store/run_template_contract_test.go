package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ADR-106 §1, §3: revisions are numbered and never edited, a stale publish is
// refused, deleting removes the template and every write is audited without
// its arguments.
func testRunTemplates(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspace := f.newWorkspace(t, "run-templates")
	other := f.newWorkspace(t, "run-templates-other")
	store := f.stores.Operations.(resource.RunTemplateRepository)
	now := time.Now().UTC()
	argument := "secret-argument"
	spec := resource.RunTemplateSpec{Description: "first", Program: "echo", Args: []resource.RunTemplateArg{{Value: &argument}}}
	template, first, err := resource.NewRunTemplate(workspace, "greet", spec, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRunTemplate(ctx, template, first); err != nil {
		t.Fatal(err)
	}
	again, againFirst, err := resource.NewRunTemplate(workspace, "greet", spec, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRunTemplate(ctx, again, againFirst); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("second template of the name = %v", err)
	}

	spec.Description = "second"
	second, err := resource.NewRunTemplateRevision(workspace, template.ID, 2, spec, 8, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PublishRunTemplateRevision(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishRunTemplateRevision(ctx, second); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale publish = %v", err)
	}
	for _, ref := range []string{"greet", string(template.ID)} {
		got, err := store.GetRunTemplate(ctx, workspace, ref)
		if err != nil || got.LatestRevision != 2 || got.Description != "second" {
			t.Fatalf("GetRunTemplate(%s) = %+v, %v", ref, got, err)
		}
	}
	old, err := store.GetRunTemplateRevision(ctx, workspace, template.ID, 1)
	if err != nil || old.Spec.Description != "first" || *old.Spec.Args[0].Value != argument || old.CreatedBy != 7 {
		t.Fatalf("revision 1 = %+v, %v", old, err)
	}
	if list, err := store.ListRunTemplates(ctx, workspace, "", 10); err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}

	// Nothing of another workspace is reachable.
	if _, err := store.GetRunTemplate(ctx, other, string(template.ID)); !errors.Is(err, resource.ErrRunTemplateNotFound) {
		t.Fatalf("other workspace get = %v", err)
	}
	if _, err := store.GetRunTemplateRevision(ctx, other, template.ID, 1); !errors.Is(err, resource.ErrRunTemplateRevisionNotFound) {
		t.Fatalf("other workspace revision = %v", err)
	}
	if err := store.DeleteRunTemplate(ctx, other, template.ID); !errors.Is(err, resource.ErrRunTemplateNotFound) {
		t.Fatalf("other workspace delete = %v", err)
	}

	if err := store.DeleteRunTemplate(ctx, workspace, template.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetRunTemplateRevision(ctx, workspace, template.ID, 1); !errors.Is(err, resource.ErrRunTemplateRevisionNotFound) {
		t.Fatalf("revision after delete = %v", err)
	}
	if err := store.CreateRunTemplate(ctx, again, againFirst); err != nil {
		t.Fatalf("the name is free after a delete: %v", err)
	}

	events, err := f.stores.Audit.ListAuditEvents(ctx, workspace, domain.AuditFilter{Limit: domain.MaxAuditPageSize})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events {
		if event.TargetType != domain.AuditTargetRunTemplate {
			continue
		}
		counts[event.Action]++
		for key := range event.Details {
			if key != "name" && key != "revision" {
				t.Errorf("%s records %s", event.Action, key)
			}
		}
	}
	if counts[domain.AuditRunTemplateCreated] != 2 || counts[domain.AuditRunTemplatePublished] != 1 || counts[domain.AuditRunTemplateDeleted] != 1 {
		t.Fatalf("audit events = %v", counts)
	}
}
