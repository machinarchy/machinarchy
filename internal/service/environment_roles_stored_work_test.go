package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Changing or stopping saved work needs rights where that work acts today,
// not where a new definition would act (ADR-112 §2).
func TestStoredScheduleChangesNeedRightsWhereItActs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	prod, err := s.CreateSchedule(ctx, f.operator, "prod", scheduleSpec([]string{"echo", "hi"}, f.productionHost), "")
	if err != nil {
		t.Fatal(err)
	}
	staged := scheduleSpec([]string{"echo", "hi"}, f.stagingHost)
	_, err = s.UpdateSchedule(ctx, f.member, prod.ID, prod.Revision, staged, "")
	wantMissing(t, "update of a production schedule", err, "production")
	_, err = s.EnableSchedule(ctx, f.member, prod.ID, prod.Revision, nil)
	wantMissing(t, "enable of a production schedule", err, "production")
	_, err = s.DisableSchedule(ctx, f.member, prod.ID, prod.Revision)
	wantMissing(t, "disable of a production schedule", err, "production")
	wantMissing(t, "delete of a production schedule", s.DeleteSchedule(ctx, f.member, prod.ID, prod.Revision), "production")
	if !errors.Is(s.DeleteSchedule(ctx, f.reader, prod.ID, prod.Revision), domain.ErrPermissionDenied) {
		t.Fatal("a reader deleted a schedule")
	}
	again, err := s.GetSchedule(ctx, f.owner, string(prod.ID))
	if err != nil || again.Revision != prod.Revision || !again.Enabled || again.RunsAs.UserID != f.operator.UserID {
		t.Fatalf("schedule after the refusals = %+v, %v", again, err)
	}

	// A rule is judged by the hosts it matches now.
	rule := domain.TargetRule{All: true}
	wide := scheduleSpec([]string{"echo", "hi"})
	wide.Targets, wide.MaxTargets = &rule, 10
	all, err := s.CreateSchedule(ctx, f.owner, "all", wide, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DisableSchedule(ctx, f.member, all.ID, all.Revision); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("disable of a schedule over every environment = %v", err)
	}

	// Workspace operators and owners are unchanged.
	if _, err = s.DisableSchedule(ctx, f.operator, prod.ID, prod.Revision); err != nil {
		t.Fatalf("workspace operator = %v", err)
	}
}

func TestStoredScheduleOfTheMemberStaysTheirs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	spec := scheduleSpec([]string{"echo", "hi"}, f.stagingHost)
	mine, err := s.CreateSchedule(ctx, f.member, "mine", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	if mine, err = s.UpdateSchedule(ctx, f.member, mine.ID, mine.Revision, spec, ""); err != nil {
		t.Fatalf("update = %v", err)
	}
	if mine, err = s.DisableSchedule(ctx, f.member, mine.ID, mine.Revision); err != nil {
		t.Fatalf("disable = %v", err)
	}
	if mine, err = s.EnableSchedule(ctx, f.member, mine.ID, mine.Revision, nil); err != nil {
		t.Fatalf("enable = %v", err)
	}

	// A rule that comes to match production too: the saver can still narrow or
	// stop it; a colleague with the same role cannot.
	_, err = s.SetHostLabels(ctx, f.owner, f.stagingHost, mustRevision(t, f, f.stagingHost), map[string]string{"tier": "web"})
	if err != nil {
		t.Fatal(err)
	}
	rule := domain.TargetRule{Selector: "tier=web"}
	ruleSpec := scheduleSpec([]string{"echo", "hi"})
	ruleSpec.Targets, ruleSpec.MaxTargets = &rule, 5
	byRule, err := s.CreateSchedule(ctx, f.member, "by-rule", ruleSpec, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetHostLabels(ctx, f.owner, f.productionHost, mustRevision(t, f, f.productionHost), map[string]string{"tier": "web"}); err != nil {
		t.Fatal(err)
	}
	other := f.member
	other.UserID++
	_, err = s.DisableSchedule(ctx, other, byRule.ID, byRule.Revision)
	wantMissing(t, "a colleague stopping a rule that reaches production", err, "production")
	if _, err = s.UpdateSchedule(ctx, f.member, byRule.ID, byRule.Revision, spec, ""); err != nil {
		t.Fatalf("the saver narrowing it = %v", err)
	}

	// After its host was deleted the saver can still stop and delete it.
	host, err := s.GetHost(ctx, f.owner, f.stagingHost)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteHost(ctx, f.owner, f.stagingHost, host.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	if mine, err = s.DisableSchedule(ctx, f.member, mine.ID, mine.Revision); err != nil {
		t.Fatalf("disable after the host was deleted = %v", err)
	}
	if err = s.DeleteSchedule(ctx, f.member, mine.ID, mine.Revision); err != nil {
		t.Fatalf("delete after the host was deleted = %v", err)
	}
}

func TestStoredAssignmentChangesNeedRightsWhereItActs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	configuration, err := s.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	prodSpec := detect(configuration.ID, 1, 5)
	prodSpec.Targets = domain.TargetRule{Selector: "environment=production"}
	prod, err := s.CreateConfigAssignment(ctx, f.operator, "prod-motd", prodSpec, "")
	if err != nil {
		t.Fatal(err)
	}
	stagingSpec := prodSpec
	stagingSpec.Targets = domain.TargetRule{Selector: "environment=staging"}
	_, err = s.UpdateConfigAssignment(ctx, f.member, prod.ID, prod.ResourceVersion, stagingSpec, "")
	wantMissing(t, "update of a production assignment", err, "production")
	wantMissing(t, "delete of a production assignment", s.DeleteConfigAssignment(ctx, f.member, prod.ID, prod.ResourceVersion), "production")
	if _, err = s.GetConfigAssignment(ctx, f.owner, string(prod.ID)); err != nil {
		t.Fatalf("assignment after the refusals = %v", err)
	}

	mine, err := s.CreateConfigAssignment(ctx, f.member, "staging-motd", stagingSpec, "")
	if err != nil {
		t.Fatal(err)
	}
	if mine, err = s.UpdateConfigAssignment(ctx, f.member, mine.ID, mine.ResourceVersion, stagingSpec, ""); err != nil {
		t.Fatalf("update of their own = %v", err)
	}
	if err = s.DeleteHost(ctx, f.owner, f.stagingHost, mustRevision(t, f, f.stagingHost)); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteConfigAssignment(ctx, f.member, mine.ID, mine.ResourceVersion); err != nil {
		t.Fatalf("delete of their own after the host was deleted = %v", err)
	}
	if err = s.DeleteConfigAssignment(ctx, f.operator, prod.ID, prod.ResourceVersion); err != nil {
		t.Fatalf("workspace operator = %v", err)
	}
}
