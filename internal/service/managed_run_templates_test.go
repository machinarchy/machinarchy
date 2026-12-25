package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func echoTemplate() resource.RunTemplateSpec {
	return resource.RunTemplateSpec{Description: "say a word", Program: "echo",
		Args: []resource.RunTemplateArg{{Param: &resource.RunTemplateParam{Name: "word", Type: "word", Default: "hello"}}}}
}

func TestRunTemplatePermissions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	if _, err := s.CreateRunTemplate(ctx, f.reader, "greet", echoTemplate()); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("reader create = %v", err)
	}
	created, err := s.CreateRunTemplate(ctx, f.operator, "greet", echoTemplate())
	if err != nil {
		t.Fatal(err)
	}
	// A reader learns that a template exists and no more.
	page, err := s.ListRunTemplates(ctx, f.reader, "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].Description != "say a word" {
		t.Fatalf("reader list = %+v, %v", page, err)
	}
	for name, err := range map[string]error{
		"revision": second(s.GetRunTemplateRevision(ctx, f.reader, "greet", 1)),
		"publish":  second(s.PublishRunTemplateRevision(ctx, f.reader, "greet", 1, echoTemplate())),
		"delete":   s.DeleteRunTemplate(ctx, f.reader, "greet"),
		"run": second(s.SubmitFromTemplate(ctx, f.reader, TemplateRunRequest{
			Template: TemplateRun{Ref: "greet"}, HostIDs: approvalHosts(t, f, 1)})),
	} {
		if !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("reader %s = %v", name, err)
		}
	}
	elsewhere := f.owner
	elsewhere.WorkspaceID++
	if _, err := s.GetRunTemplate(ctx, elsewhere, string(created.ID)); !errors.Is(err, resource.ErrRunTemplateNotFound) {
		t.Fatalf("other workspace get = %v", err)
	}
	if _, err := s.PublishRunTemplateRevision(ctx, f.owner, "greet", 2, echoTemplate()); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale publish = %v", err)
	}
}

func TestRunFromTemplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	hosts := approvalHosts(t, f, 2)
	created, err := s.CreateRunTemplate(ctx, f.operator, "greet", echoTemplate())
	if err != nil {
		t.Fatal(err)
	}
	changed := echoTemplate()
	changed.Program = "printf"
	if _, err := s.PublishRunTemplateRevision(ctx, f.operator, "greet", 1, changed); err != nil {
		t.Fatal(err)
	}

	// The revision the caller saw runs, whatever was published since.
	operation, err := s.SubmitFromTemplate(ctx, f.operator, TemplateRunRequest{HostIDs: hosts,
		Template: TemplateRun{Ref: "greet", Revision: 1, Values: map[string]string{"word": "world"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := resource.RunTemplateRef{ID: created.ID, Name: "greet", Revision: 1}
	if !slices.Equal(operation.Spec.Task.Argv(), []string{"echo", "world"}) || operation.Spec.Concurrency != 2 ||
		operation.Spec.Template == nil || *operation.Spec.Template != want {
		t.Fatalf("operation = %+v", operation.Spec)
	}
	// The reference survives storage and is visible to a reader, the values are not.
	read, err := s.GetOperation(ctx, f.reader, operation.ID)
	if err != nil || read.Spec.Template == nil || *read.Spec.Template != want || read.Spec.Task.Argv() != nil {
		t.Fatalf("reader get = %+v, %v", read, err)
	}

	latest, err := s.SubmitFromTemplate(ctx, f.operator, TemplateRunRequest{HostIDs: hosts[:1], Template: TemplateRun{Ref: "greet"}})
	if err != nil || !slices.Equal(latest.Spec.Task.Argv(), []string{"printf", "hello"}) || latest.Spec.Template.Revision != 2 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}

	for name, request := range map[string]TemplateRunRequest{
		"no target":   {Template: TemplateRun{Ref: "greet"}},
		"bad value":   {HostIDs: hosts, Template: TemplateRun{Ref: "greet", Values: map[string]string{"word": "-rf"}}},
		"no revision": {HostIDs: hosts, Template: TemplateRun{Ref: "greet", Revision: 3}},
		"no template": {HostIDs: hosts, Template: TemplateRun{Ref: "other"}},
	} {
		if _, err := s.SubmitFromTemplate(ctx, f.operator, request); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	limited := echoTemplate()
	limited.Args[0].Param.Allowed = []string{"hello", "bye"}
	if _, err := s.PublishRunTemplateRevision(ctx, f.operator, "greet", 2, limited); err != nil {
		t.Fatal(err)
	}
	other := TemplateRunRequest{HostIDs: hosts, Template: TemplateRun{Ref: "greet", Values: map[string]string{"word": "world"}}}
	if _, err := s.SubmitFromTemplate(ctx, f.operator, other); !errors.Is(err, resource.ErrInvalidResource) {
		t.Errorf("a value outside the list = %v", err)
	}
	// An earlier revision has no list and takes it, as before.
	other.Template.Revision = 1
	if _, err := s.SubmitFromTemplate(ctx, f.operator, other); err != nil {
		t.Errorf("the earlier revision = %v", err)
	}

	// The template grants nothing: the execution policy still decides.
	f.execution.Store(&domain.ExecutionPolicy{})
	if _, err := s.SubmitFromTemplate(ctx, f.operator, TemplateRunRequest{HostIDs: hosts, Template: TemplateRun{Ref: "greet"}}); !errors.Is(err, domain.ErrExecutionNotAllowed) {
		t.Fatalf("run with execution disabled = %v", err)
	}
	if err := s.DeleteRunTemplate(ctx, f.operator, "greet"); err != nil {
		t.Fatal(err)
	}
	if kept, err := s.GetOperation(ctx, f.operator, operation.ID); err != nil || *kept.Spec.Template != want {
		t.Fatalf("operation after delete = %+v, %v", kept, err)
	}
}

// Checking a template gives the refusals of create, to the same callers, and
// leaves nothing behind.
func TestValidateRunTemplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	bad := echoTemplate()
	bad.Args[0].Param.Allowed = []string{"other"}
	noProgram := echoTemplate()
	noProgram.Program = ""
	for name, tc := range map[string]struct {
		principal domain.Principal
		spec      resource.RunTemplateSpec
	}{
		"good": {f.operator, echoTemplate()}, "default not allowed": {f.operator, bad}, "no program": {f.operator, noProgram},
		"reader": {f.reader, echoTemplate()}, "nobody": {domain.Principal{}, echoTemplate()},
	} {
		check, refused := s.ValidateRunTemplate(ctx, tc.principal, tc.spec)
		if page, err := s.ListRunTemplates(ctx, f.owner, "", 10); err != nil || len(page.Items) != 0 {
			t.Fatalf("%s: the check stored something: %+v, %v", name, page, err)
		}
		_, err := s.CreateRunTemplate(ctx, tc.principal, "same-as-create", tc.spec)
		if (err == nil) != (refused == nil) || err != nil && err.Error() != refused.Error() {
			t.Errorf("%s: check = %v, create = %v", name, refused, err)
		}
		if err != nil {
			continue
		}
		if !slices.Equal(check.Parameters, []string{"word"}) {
			t.Errorf("%s: check = %+v", name, check)
		}
		if err := s.DeleteRunTemplate(ctx, f.owner, "same-as-create"); err != nil {
			t.Fatal(err)
		}
	}
}
