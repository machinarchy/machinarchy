package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func newHostRelationship(t *testing.T, workspaceID domain.WorkspaceID, from, to resource.HostRelationshipEnd) *resource.HostRelationship {
	t.Helper()
	relationship, err := resource.NewHostRelationship(workspaceID, from, to, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return relationship
}

func createHostIn(t *testing.T, f *fixture, name string) *resource.Host {
	t.Helper()
	host, err := resource.NewHost(1, 0, name, nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	return host
}

func (f *fixture) auditCount(t *testing.T, action string) int {
	t.Helper()
	var count int
	if err := f.stores.DB.QueryRowContext(context.Background(), f.pick(`SELECT COUNT(*) FROM audit_events WHERE action=?`,
		`SELECT COUNT(*) FROM audit_events WHERE action=$1`), action).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func testHostRelationships(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.HostRelationshipRepository)
	web, db, cache := createHostIn(t, f, "web-1"), createHostIn(t, f, "db-1"), createHostIn(t, f, "cache-1")
	end := func(host *resource.Host, service string) resource.HostRelationshipEnd {
		return resource.HostRelationshipEnd{HostID: host.Metadata.ID, Service: service}
	}
	list := func(workspaceID domain.WorkspaceID, host resource.ID) []resource.HostRelationship {
		t.Helper()
		found, err := repository.ListHostRelationships(ctx, workspaceID, host, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}

	first := newHostRelationship(t, 1, end(web, "shop.service"), end(db, "postgresql.service"))
	if err := repository.CreateHostRelationship(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got := list(1, db.Metadata.ID); len(got) != 1 || got[0].ID != first.ID || got[0].From != first.From || got[0].To != first.To || got[0].CreatedBy != 1 {
		t.Fatalf("relationships of db-1 = %+v", got)
	}

	// The same pair is refused; the reverse direction is another relationship.
	if err := repository.CreateHostRelationship(ctx, newHostRelationship(t, 1, first.From, first.To)); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("the same pair again = %v", err)
	}
	if err := repository.CreateHostRelationship(ctx, newHostRelationship(t, 1, first.To, first.From)); err != nil {
		t.Fatalf("the reverse = %v", err)
	}
	other := newHostRelationship(t, 1, end(web, ""), end(cache, ""))
	if err := repository.CreateHostRelationship(ctx, other); err != nil {
		t.Fatal(err)
	}

	// Both ends must be Hosts of the workspace.
	missing := resource.HostRelationshipEnd{HostID: mustID(t)}
	if err := repository.CreateHostRelationship(ctx, newHostRelationship(t, 1, end(web, ""), missing)); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("an unknown Host = %v", err)
	}
	elsewhere := f.newWorkspace(t, "elsewhere")
	if err := repository.CreateHostRelationship(ctx, newHostRelationship(t, elsewhere, end(web, ""), end(db, ""))); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("Hosts of another workspace = %v", err)
	}
	if got := list(elsewhere, ""); len(got) != 0 {
		t.Fatalf("another workspace sees %+v", got)
	}
	if err := repository.DeleteHostRelationship(ctx, elsewhere, first.ID); !errors.Is(err, resource.ErrHostRelationshipNotFound) {
		t.Fatalf("delete from another workspace = %v", err)
	}

	// Pages follow ID order.
	all := list(1, "")
	if len(all) != 3 || all[0].ID >= all[1].ID || all[1].ID >= all[2].ID {
		t.Fatalf("all = %+v", all)
	}
	if page, err := repository.ListHostRelationships(ctx, 1, "", all[0].ID, 1); err != nil || len(page) != 1 || page[0].ID != all[1].ID {
		t.Fatalf("second page = %+v, %v", page, err)
	}

	if err := repository.DeleteHostRelationship(ctx, 1, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := repository.DeleteHostRelationship(ctx, 1, other.ID); !errors.Is(err, resource.ErrHostRelationshipNotFound) {
		t.Fatalf("delete again = %v", err)
	}

	// Deleting a Host deletes those naming it at either end, each audited.
	kept := newHostRelationship(t, 1, end(web, ""), end(cache, ""))
	if err := repository.CreateHostRelationship(ctx, kept); err != nil {
		t.Fatal(err)
	}
	stored, err := f.stores.ResourceHosts.GetHost(ctx, 1, db.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.DeleteHost(ctx, 1, db.Metadata.ID, stored.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	if got := list(1, ""); len(got) != 1 || got[0].ID != kept.ID {
		t.Fatalf("after db-1 was deleted = %+v", got)
	}
	if created, deleted := f.auditCount(t, domain.AuditHostRelationshipCreated), f.auditCount(t, domain.AuditHostRelationshipDeleted); created != 4 || deleted != 3 {
		t.Fatalf("audit events: %d created, %d deleted; want 4 and 3", created, deleted)
	}
}

func testHostRelationshipLimitRace(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.HostRelationshipRepository)
	hub, spoke := createHostIn(t, f, "hub"), createHostIn(t, f, "spoke")
	next := func(i int) *resource.HostRelationship {
		return newHostRelationship(t, 1, resource.HostRelationshipEnd{HostID: spoke.Metadata.ID, Service: fmt.Sprintf("s%d.service", i)},
			resource.HostRelationshipEnd{HostID: hub.Metadata.ID})
	}
	for i := range resource.MaxHostRelationshipsPerHost - 1 {
		if err := repository.CreateHostRelationship(ctx, next(i)); err != nil {
			t.Fatal(err)
		}
	}
	racing := []*resource.HostRelationship{next(1000), next(1001)}
	errs := make([]error, len(racing))
	var wg sync.WaitGroup
	for i := range racing {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = repository.CreateHostRelationship(ctx, racing[i])
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), resource.ErrHostRelationshipHostLimit) {
		t.Fatalf("two writes for the last place = %v, %v; want one refused", errs[0], errs[1])
	}
}
