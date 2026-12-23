package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestConfigurationRevisionSource(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		source := func(digit string) *resource.ConfigSource {
			return &resource.ConfigSource{Repository: "https://git.example/ops.git", Commit: strings.Repeat(digit, 40), Path: "motd.yaml"}
		}

		leaky := source("1")
		leaky.Repository = "https://ci:token@git.example/ops.git"
		if _, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("one"), leaky, nil); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("create with a credential = %v", err)
		}
		created, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("one"), source("1"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 1, configDocument("two"), leaky, nil, false); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("publish with a credential = %v", err)
		}

		// The same document from a later commit publishes nothing.
		same, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 1, configDocument("one"), source("2"), nil, true)
		if err != nil || same.Number != 1 || *same.Source != *source("1") {
			t.Fatalf("unchanged publish = %+v, %v", same, err)
		}
		changed, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 1, configDocument("two"), source("3"), nil, true)
		if err != nil || changed.Number != 2 {
			t.Fatalf("changed publish = %+v, %v", changed, err)
		}
		// Without ifChanged a repeated document is a revision, as before.
		plain, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 2, configDocument("two"), nil, nil, false)
		if err != nil || plain.Number != 3 || plain.SHA256 != changed.SHA256 {
			t.Fatalf("plain publish = %+v, %v", plain, err)
		}
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 2, configDocument("two"), source("4"), nil, true); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("stale unchanged publish = %v", err)
		}

		want := []*resource.ConfigSource{source("1"), source("3"), nil}
		check := func(when string, read func(uint64) (*resource.ConfigurationRevision, error)) {
			t.Helper()
			for i, expected := range want {
				revision, err := read(uint64(i + 1))
				if err != nil {
					t.Fatalf("%s revision %d: %v", when, i+1, err)
				}
				if got := revision.Source; (got == nil) != (expected == nil) || got != nil && *got != *expected {
					t.Errorf("%s revision %d source = %+v, want %+v", when, i+1, got, expected)
				}
			}
		}
		check("stored", func(number uint64) (*resource.ConfigurationRevision, error) {
			return s.GetConfigurationRevision(ctx, f.operator, "motd", number)
		})
		published := auditActions(t, f, domain.AuditConfigurationPublished)
		commits := map[string]bool{}
		for _, event := range published {
			commits[event.Details["source_commit"]] = true
		}
		if len(published) != 2 || !commits[source("3").Commit] || !commits[""] {
			t.Errorf("publish events = %+v", published)
		}

		if err := s.DeleteConfiguration(ctx, f.operator, created.ID, 3); err != nil {
			t.Fatal(err)
		}
		check("after delete", func(number uint64) (*resource.ConfigurationRevision, error) {
			return s.configReader.configurations.GetRecordedRevision(ctx, f.operator.WorkspaceID, created.ID, number)
		})
	})
}
