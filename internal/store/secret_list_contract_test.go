package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// The pages of a workspace's secrets hold each one once, by name, and neither
// a page nor a cursor reaches another workspace.
func testSecretListPages(t *testing.T, f *fixture) {
	ctx := context.Background()
	s, err := secrets.New(f.stores.Secrets, &secrets.LocalProvider{KeyID: "kek", Key: []byte("0123456789abcdef0123456789abcdef")}, allowResolution{})
	if err != nil {
		t.Fatal(err)
	}
	s.SetPinChecker(f.stores.ResourceProfiles)
	owner := domain.Principal{UserID: 1, WorkspaceID: f.newWorkspace(t, "secret-list-workspace"), Role: domain.RoleOwner}
	other := domain.Principal{UserID: 1, WorkspaceID: f.newWorkspace(t, "secret-list-other"), Role: domain.RoleOwner}
	create := func(p domain.Principal, name string) secrets.Metadata {
		t.Helper()
		m, err := s.Create(ctx, p, secrets.Input{Name: name, Purpose: secrets.PurposeOperation, Value: "value"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	var want []string
	for i := range 5 {
		want = append(want, create(owner, fmt.Sprintf("list %d", i)).ID)
	}
	foreign := create(other, "list 2b").ID
	if err := s.Delete(ctx, owner, want[3]); err != nil { // retired secrets are listed too
		t.Fatal(err)
	}
	for _, limit := range []int{1, 2, 4, 5, secrets.MaxListLimit} {
		var got []string
		for cursor, first := "", true; first || cursor != ""; first = false {
			page, next, err := s.List(ctx, owner, cursor, limit)
			if err != nil || len(page) == 0 || len(page) > limit {
				t.Fatalf("limit %d after %q = %d secrets, %v", limit, cursor, len(page), err)
			}
			for _, m := range page {
				got = append(got, m.ID)
			}
			cursor = next
		}
		if !slices.Equal(got, want) {
			t.Errorf("limit %d listed %v, want %v", limit, got, want)
		}
	}
	for name, call := range map[string]func() error{
		"another workspace's cursor": func() error { _, _, err := s.List(ctx, owner, foreign, 10); return err },
		"unknown cursor":             func() error { _, _, err := s.List(ctx, owner, "missing", 10); return err },
		"no limit":                   func() error { _, _, err := s.List(ctx, owner, "", 0); return err },
		"limit too high":             func() error { _, _, err := s.List(ctx, owner, "", secrets.MaxListLimit+1); return err },
	} {
		if err := call(); !errors.Is(err, secrets.ErrInvalid) {
			t.Errorf("%s = %v, want ErrInvalid", name, err)
		}
	}
}
