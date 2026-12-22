package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func configPolicyDocument(limit int) []byte {
	return fmt.Appendf(nil, "rules:\n  - {id: targets, check: max_targets, limit: %d}\n", limit)
}

// A revision keeps its mode beside the document, and one stored before modes
// existed only reports (ADR-092 §1, §7).
func TestConfigPolicyMode(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service

		created, err := s.CreateConfigPolicy(ctx, f.owner, "limits", configPolicyDocument(20))
		if err != nil {
			t.Fatal(err)
		}
		enforcing := append([]byte("mode: enforce\n"), configPolicyDocument(20)...)
		if published, err := s.PublishConfigPolicyRevision(ctx, f.owner, created.ID, 1, enforcing); err != nil || published.Mode != resource.ConfigPolicyEnforce {
			t.Fatalf("publish = %+v, %v", published, err)
		}
		for number, want := range map[uint64]string{1: resource.ConfigPolicyReport, 2: resource.ConfigPolicyEnforce} {
			if got, err := s.GetConfigPolicyRevision(ctx, f.reader, "limits", number); err != nil || got.Mode != want {
				t.Errorf("revision %d = %+v, %v, want mode %s", number, got, err, want)
			}
		}
		unknown := append([]byte("mode: warn\n"), configPolicyDocument(20)...)
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, created.ID, 2, unknown); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("unknown mode = %v", err)
		}
	})
}

func TestConfigPolicyRevisions(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service

		created, err := s.CreateConfigPolicy(ctx, f.owner, "limits", configPolicyDocument(20))
		if err != nil || created.LatestRevision != 1 {
			t.Fatalf("create = %+v, %v", created, err)
		}
		first, err := s.GetConfigPolicyRevision(ctx, f.reader, "limits", 1)
		if err != nil || !strings.Contains(string(first.Document), `"limit":20`) || len(first.SHA256) != 64 {
			t.Fatalf("first = %+v, %v", first, err)
		}
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, created.ID, 1, configPolicyDocument(5)); err != nil {
			t.Fatal(err)
		}
		// A new revision leaves the older one readable and unchanged.
		kept, err := s.GetConfigPolicyRevision(ctx, f.reader, "limits", 1)
		if err != nil || string(kept.Document) != string(first.Document) || kept.SHA256 != first.SHA256 {
			t.Fatalf("revision 1 after publishing = %+v, %v", kept, err)
		}
		if got, err := s.GetConfigPolicy(ctx, f.reader, string(created.ID)); err != nil || got.LatestRevision != 2 {
			t.Fatalf("policy = %+v, %v", got, err)
		}
		if page, err := s.ListConfigPolicyRevisions(ctx, f.reader, "limits", 0, 10); err != nil || len(page.Items) != 2 || page.Items[0].Document != nil {
			t.Fatalf("revisions = %+v, %v", page, err)
		}
		if page, err := s.ListConfigPolicies(ctx, f.reader, "", 10); err != nil || len(page.Items) != 1 {
			t.Fatalf("list = %+v, %v", page, err)
		}

		// Only an owner's session writes: not an operator, a reader or a token
		// of an owner.
		token := f.owner
		token.APITokenID = 7
		for who, principal := range map[string]domain.Principal{"operator": f.operator, "reader": f.reader, "owner token": token, "nobody": {}} {
			for call, err := range map[string]error{
				"create":  second(s.CreateConfigPolicy(ctx, principal, "other", configPolicyDocument(1))),
				"publish": second(s.PublishConfigPolicyRevision(ctx, principal, created.ID, 2, configPolicyDocument(1))),
				"delete":  s.DeleteConfigPolicy(ctx, principal, created.ID, 2),
			} {
				if !errors.Is(err, domain.ErrPermissionDenied) {
					t.Errorf("%s %s = %v", who, call, err)
				}
			}
		}
		if _, err := s.GetConfigPolicy(ctx, domain.Principal{}, "limits"); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("nobody reads = %v", err)
		}

		elsewhere := f.owner
		elsewhere.WorkspaceID++
		for name, err := range map[string]error{
			"get":      second(s.GetConfigPolicy(ctx, elsewhere, string(created.ID))),
			"revision": second(s.GetConfigPolicyRevision(ctx, elsewhere, "limits", 1)),
			"publish":  second(s.PublishConfigPolicyRevision(ctx, elsewhere, created.ID, 2, configPolicyDocument(1))),
			"delete":   s.DeleteConfigPolicy(ctx, elsewhere, created.ID, 2),
		} {
			if !errors.Is(err, resource.ErrConfigPolicyNotFound) {
				t.Errorf("other workspace %s = %v", name, err)
			}
		}

		for name, c := range map[string]struct{ err, want error }{
			"unknown revision": {second(s.GetConfigPolicyRevision(ctx, f.owner, "limits", 3)), resource.ErrConfigPolicyRevisionNotFound},
			"same name":        {second(s.CreateConfigPolicy(ctx, f.owner, "limits", configPolicyDocument(1))), resource.ErrAlreadyExists},
			"bad name":         {second(s.CreateConfigPolicy(ctx, f.owner, "Bad Name", configPolicyDocument(1))), domain.ErrInvalidInput},
			"invalid rules":    {second(s.CreateConfigPolicy(ctx, f.owner, "broken", configPolicyDocument(0))), domain.ErrInvalidInput},
			"invalid publish":  {second(s.PublishConfigPolicyRevision(ctx, f.owner, created.ID, 2, configPolicyDocument(0))), domain.ErrInvalidInput},
			"stale publish":    {second(s.PublishConfigPolicyRevision(ctx, f.owner, created.ID, 1, configPolicyDocument(1))), resource.ErrConflict},
			"stale delete":     {s.DeleteConfigPolicy(ctx, f.owner, created.ID, 1), resource.ErrConflict},
		} {
			if !errors.Is(c.err, c.want) {
				t.Errorf("%s = %v, want %v", name, c.err, c.want)
			}
		}

		for i := 1; i < resource.MaxConfigPolicies; i++ {
			if _, err := s.CreateConfigPolicy(ctx, f.owner, fmt.Sprintf("policy-%d", i), configPolicyDocument(1)); err != nil {
				t.Fatalf("policy %d: %v", i, err)
			}
		}
		if _, err := s.CreateConfigPolicy(ctx, f.owner, "one-too-many", configPolicyDocument(1)); !errors.Is(err, resource.ErrConfigPolicyLimit) {
			t.Fatalf("over the limit = %v", err)
		}
		if err := s.DeleteConfigPolicy(ctx, f.owner, created.ID, 2); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetConfigPolicy(ctx, f.owner, "limits"); !errors.Is(err, resource.ErrConfigPolicyNotFound) {
			t.Errorf("after delete = %v", err)
		}
		// Deleting frees a place and the name.
		if _, err := s.CreateConfigPolicy(ctx, f.owner, "limits", configPolicyDocument(1)); err != nil {
			t.Fatalf("create after delete: %v", err)
		}

		for action, want := range map[string]int{domain.AuditConfigPolicyCreated: resource.MaxConfigPolicies + 1,
			domain.AuditConfigPolicyPublished: 1, domain.AuditConfigPolicyDeleted: 1} {
			if got := len(auditActions(t, f, action)); got != want {
				t.Errorf("%s events = %d, want %d", action, got, want)
			}
		}
	})
}
