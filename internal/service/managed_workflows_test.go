package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func workflowDocument(program, argument string) []byte {
	return []byte("apiVersion: machinarchy.io/workflow/v1\nstages:\n  - steps:\n      - id: one\n        kind: run\n        argv: [" +
		program + ", " + argument + "]\n        timeoutSeconds: 60\n        compensate:\n          - {id: undo, kind: run, argv: [" +
		program + ", undo-" + argument + "], timeoutSeconds: 60}\n")
}

func TestWorkflowVersions(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		policy, err := domain.NewExecutionPolicy(true, []string{"echo *"})
		if err != nil {
			t.Fatal(err)
		}
		f.execution.Store(&policy)

		created, err := s.CreateWorkflow(ctx, f.operator, "deploy", workflowDocument("echo", "first"))
		if err != nil || created.LatestVersion != 1 {
			t.Fatalf("create = %+v, %v", created, err)
		}
		first, err := s.GetWorkflowVersion(ctx, f.operator, "deploy", 1)
		if err != nil || !strings.Contains(string(first.Document), "undo-first") || len(first.SHA256) != 64 {
			t.Fatalf("first = %+v, %v", first, err)
		}
		if _, err := s.PublishWorkflowVersion(ctx, f.operator, created.ID, 1, workflowDocument("echo", "second")); err != nil {
			t.Fatal(err)
		}
		// A new version leaves the older one readable and unchanged.
		kept, err := s.GetWorkflowVersion(ctx, f.operator, "deploy", 1)
		if err != nil || string(kept.Document) != string(first.Document) || kept.SHA256 != first.SHA256 {
			t.Fatalf("version 1 after publishing = %+v, %v", kept, err)
		}
		if got, err := s.GetWorkflow(ctx, f.reader, string(created.ID)); err != nil || got.LatestVersion != 2 {
			t.Fatalf("workflow = %+v, %v", got, err)
		}
		if page, err := s.ListWorkflowVersions(ctx, f.reader, "deploy", 0, 10); err != nil || len(page.Items) != 2 ||
			page.Items[0].Document != nil || page.Items[0].SHA256 != "" {
			t.Fatalf("versions = %+v, %v", page, err)
		}
		if page, err := s.ListWorkflows(ctx, f.reader, "", 10); err != nil || len(page.Items) != 1 {
			t.Fatalf("list = %+v, %v", page, err)
		}

		// A reader sees the steps, but no arguments and no digest.
		redacted, err := s.GetWorkflowVersion(ctx, f.reader, "deploy", 1)
		if err != nil || redacted.SHA256 != "" || strings.Contains(string(redacted.Document), "first") {
			t.Fatalf("reader version = %s, %v", redacted.Document, err)
		}
		var shown resource.WorkflowDocument
		if err := json.Unmarshal(redacted.Document, &shown); err != nil || shown.Stages[0].Steps[0].ID != "one" {
			t.Fatalf("reader document = %s, %v", redacted.Document, err)
		}

		for name, err := range map[string]error{
			"reader create":  second(s.CreateWorkflow(ctx, f.reader, "x", workflowDocument("echo", "a"))),
			"reader publish": second(s.PublishWorkflowVersion(ctx, f.reader, created.ID, 2, workflowDocument("echo", "a"))),
			"nobody reads":   second(s.GetWorkflow(ctx, domain.Principal{}, "deploy")),
		} {
			if !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("%s = %v", name, err)
			}
		}
		elsewhere := f.owner
		elsewhere.WorkspaceID++
		for name, err := range map[string]error{
			"get":     second(s.GetWorkflow(ctx, elsewhere, string(created.ID))),
			"version": second(s.GetWorkflowVersion(ctx, elsewhere, "deploy", 1)),
			"publish": second(s.PublishWorkflowVersion(ctx, elsewhere, created.ID, 2, workflowDocument("echo", "a"))),
		} {
			if !errors.Is(err, resource.ErrWorkflowNotFound) {
				t.Errorf("other workspace %s = %v", name, err)
			}
		}
		if _, err := s.GetWorkflowVersion(ctx, f.owner, "deploy", 3); !errors.Is(err, resource.ErrWorkflowVersionNotFound) {
			t.Errorf("unknown version = %v", err)
		}
		if _, err := s.CreateWorkflow(ctx, f.owner, "deploy", workflowDocument("echo", "a")); !errors.Is(err, resource.ErrAlreadyExists) {
			t.Errorf("repeated name = %v", err)
		}
		if _, err := s.PublishWorkflowVersion(ctx, f.owner, created.ID, 1, workflowDocument("echo", "a")); !errors.Is(err, resource.ErrConflict) {
			t.Errorf("stale publish = %v", err)
		}
		// The store refuses a stale number even if the service check is passed.
		parsed, err := resource.ParseWorkflowDocument(workflowDocument("echo", "a"))
		if err != nil {
			t.Fatal(err)
		}
		stale := resource.NewWorkflowVersion(f.owner.WorkspaceID, created.ID, 2, parsed, f.owner.UserID, first.CreatedAt)
		if err := s.WorkflowService.workflows.PublishWorkflowVersion(ctx, stale); !errors.Is(err, resource.ErrConflict) {
			t.Errorf("stale store publish = %v", err)
		}

		// An invalid document, or a command the policy refuses, is not stored.
		if _, err := s.CreateWorkflow(ctx, f.owner, "broken", []byte("stages: []\n")); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("invalid = %v", err)
		}
		if _, err := s.PublishWorkflowVersion(ctx, f.owner, created.ID, 2, workflowDocument("reboot", "now")); !errors.Is(err, domain.ErrExecutionNotAllowed) {
			t.Errorf("program not allowed = %v", err)
		}
		f.execution.Store(&domain.ExecutionPolicy{})
		if _, err := s.CreateWorkflow(ctx, f.owner, "disabled", workflowDocument("echo", "a")); !errors.Is(err, domain.ErrExecutionNotAllowed) {
			t.Errorf("execution disabled = %v", err)
		}
		if got, err := s.GetWorkflow(ctx, f.owner, "deploy"); err != nil || got.LatestVersion != 2 {
			t.Fatalf("after refusals = %+v, %v", got, err)
		}

		published := auditActions(t, f, domain.AuditWorkflowPublished)
		if len(published) != 1 || len(auditActions(t, f, domain.AuditWorkflowCreated)) != 1 {
			t.Fatal("writes are not audited")
		}
		for key, value := range published[0].Details {
			if key != "name" && key != "version" {
				t.Errorf("audit detail %s = %s", key, value)
			}
		}
	})
}
