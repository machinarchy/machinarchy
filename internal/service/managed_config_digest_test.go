package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestConfigurationRevisionByDigest(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		created, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("one"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// One, two, one again: two revisions share a digest.
		for i, content := range []string{"two", "one"} {
			if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, uint64(i+1), configDocument(content), nil, nil, false); err != nil {
				t.Fatal(err)
			}
		}
		read := func(number uint64) *resource.ConfigurationRevision {
			t.Helper()
			revision, err := s.GetConfigurationRevision(ctx, f.operator, "motd", number)
			if err != nil {
				t.Fatal(err)
			}
			return revision
		}
		for number, want := range map[uint64]uint64{1: 3, 2: 2, 3: 3} {
			wanted := read(number)
			got, err := s.GetConfigurationRevisionByDigest(ctx, f.operator, "motd", "sha256:"+wanted.SHA256)
			if err != nil || got.Number != want || string(got.Document) != string(wanted.Document) {
				t.Fatalf("digest of revision %d = %+v, %v, want revision %d", number, got, err, want)
			}
		}

		// A digest is looked up in the one Configuration only.
		other, err := s.CreateConfiguration(ctx, f.operator, "other", configDocument("three"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		digest := "sha256:" + read(1).SHA256
		if _, err := s.GetConfigurationRevisionByDigest(ctx, f.operator, string(other.ID), digest); !errors.Is(err, resource.ErrConfigurationRevisionNotFound) {
			t.Fatalf("digest of another configuration = %v", err)
		}
		if _, err := s.GetConfigurationRevisionByDigest(ctx, f.operator, "motd", digest[:19]); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("shortened digest = %v", err)
		}

		// A stored document that no longer has its digest is refused.
		parsed, err := resource.ParseConfigurationDocument(configDocument("four"))
		if err != nil {
			t.Fatal(err)
		}
		altered := resource.NewConfigurationRevision(f.operator.WorkspaceID, other.ID, 2, parsed, f.operator.UserID, time.Now())
		altered.Document = read(2).Document
		if err := s.configReader.configurations.PublishConfigurationRevision(ctx, altered); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetConfigurationRevisionByDigest(ctx, f.operator, "other", "sha256:"+parsed.SHA256); !errors.Is(err, resource.ErrConfigurationRevisionDigest) || got != nil {
			t.Fatalf("altered document = %+v, %v", got, err)
		}
	})
}
