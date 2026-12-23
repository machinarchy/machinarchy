package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A revision keeps the review its publisher reported (ADR-094 §1).
func TestConfigurationRevisionReview(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		source := &resource.ConfigSource{Repository: "https://git.example/ops.git", Commit: "1111111111111111111111111111111111111111", Path: "motd.yaml"}
		review := &resource.ConfigReview{URL: "https://git.example/ops/pull/42", Approvers: []string{"alice", "bob"}}
		leaky := &resource.ConfigReview{URL: "https://ci:token@git.example/ops/pull/42", Approvers: []string{"alice"}}

		for what, refused := range map[string]struct {
			source *resource.ConfigSource
			review *resource.ConfigReview
		}{"no source": {nil, review}, "a credential": {source, leaky}} {
			if _, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("one"), refused.source, refused.review); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("create with %s = %v", what, err)
			}
		}
		created, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("one"), source, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 1, configDocument("two"), nil, review, false); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("publish with no source = %v", err)
		}

		// The same document is published again to record its review, once.
		reviewed, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 1, configDocument("one"), source, review, true)
		if err != nil || reviewed.Number != 2 {
			t.Fatalf("publish with a review = %+v, %v", reviewed, err)
		}
		for what, again := range map[string]*resource.ConfigReview{"with a review": review, "without one": nil} {
			same, err := s.PublishConfigurationRevision(ctx, f.operator, created.ID, 2, configDocument("one"), source, again, true)
			if err != nil || same.Number != 2 {
				t.Fatalf("unchanged publish %s = %+v, %v", what, same, err)
			}
		}

		events := auditActions(t, f, domain.AuditConfigurationPublished)
		if len(events) != 1 || events[0].Details["review_url"] != review.URL || events[0].Details["review_approvers"] != "alice, bob" {
			t.Errorf("publish events = %+v", events)
		}

		check := func(when string, read func(uint64) (*resource.ConfigurationRevision, error)) {
			t.Helper()
			first, err := read(1)
			if err != nil || first.Review != nil {
				t.Fatalf("%s revision 1 = %+v, %v", when, first, err)
			}
			second, err := read(2)
			if err != nil || second.Review == nil || second.Review.URL != review.URL || !slices.Equal(second.Review.Approvers, review.Approvers) {
				t.Fatalf("%s revision 2 = %+v, %v", when, second, err)
			}
		}
		check("stored", func(number uint64) (*resource.ConfigurationRevision, error) {
			return s.GetConfigurationRevision(ctx, f.operator, "motd", number)
		})
		if err := s.DeleteConfiguration(ctx, f.operator, created.ID, 2); err != nil {
			t.Fatal(err)
		}
		check("after delete", func(number uint64) (*resource.ConfigurationRevision, error) {
			return s.configReader.configurations.GetRecordedRevision(ctx, f.operator.WorkspaceID, created.ID, number)
		})
	})
}

// An enforcing policy can require a review (ADR-094 §3).
func TestConfigPolicyRequiresAReview(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		if _, err := s.CreateConfigPolicy(ctx, f.owner, "reviewed",
			[]byte("mode: enforce\nrules:\n  - {id: two, check: reviewed_revision, minApprovers: 2}\n")); err != nil {
			t.Fatal(err)
		}
		source := &resource.ConfigSource{Repository: "https://git.example/ops.git", Commit: "1111111111111111111111111111111111111111", Path: "motd.yaml"}
		latest := uint64(1)
		// move publishes the same document with the approvers and pins it.
		move := func(approvers ...string) {
			t.Helper()
			revision, err := s.PublishConfigurationRevision(ctx, f.operator, assignment.ConfigurationID, latest, fileDocument("motd"), source,
				&resource.ConfigReview{URL: "https://git.example/ops/pull/42", Approvers: approvers}, false)
			if err != nil {
				t.Fatal(err)
			}
			latest = revision.Number
			spec := assignment.ConfigAssignmentSpec
			spec.Revision = latest
			if assignment, err = s.UpdateConfigAssignment(ctx, f.operator, assignment.ID, assignment.ResourceVersion, spec, ""); err != nil {
				t.Fatal(err)
			}
		}
		apply := func(violations int) error {
			t.Helper()
			plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
			if got := plan.ConfigPolicies.TotalViolations; got != violations {
				t.Fatalf("revision %d: %d violations, want %d", latest, got, violations)
			}
			_, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
			return err
		}

		if err := apply(1); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("apply without a review = %v", err)
		}
		move("alice")
		if err := apply(1); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("apply with one approver = %v", err)
		}
		move("alice", "bob")
		if err := apply(0); err != nil {
			t.Fatalf("apply with two approvers = %v", err)
		}
	})
}
