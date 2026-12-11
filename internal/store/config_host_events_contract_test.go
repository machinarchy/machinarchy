package store_test

import (
	"context"
	"crypto/ed25519"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Enrolment, reconnect and changed facts are Host events that make checked
// assignments candidates for an early check (vision F5).
func testConfigHostEvents(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID // agents live in the default workspace
	owner := f.member(t, "host-events-owner", domain.RoleOwner)
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
	facts := f.stores.Operations.(resource.HostFactsRepository)
	now := time.Now().UTC()

	profile, revision, err := resource.NewAccessProfile(ws, "event-agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(ws, 0, "event-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	events := func(since time.Time) bool {
		t.Helper()
		ids, err := history.ListConfigHostEvents(ctx, ws, since)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, host.Metadata.ID)
	}

	configuration := createConfiguration(t, repository, ws, "event-config")
	assignment, err := resource.NewConfigAssignment(ws, "event-assignment", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Targets: domain.TargetRule{All: true}, MaxTargets: 5}, owner.ID, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	candidate := func(cutoff time.Time) bool {
		t.Helper()
		found, err := history.ListConfigAssignmentsWithEvents(ctx, ws, cutoff, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(found, func(a resource.ConfigAssignment) bool { return a.ID == assignment.ID })
	}
	checked := func(at time.Time) {
		t.Helper()
		entry, err := resource.NewConfigReconciliation(assignment, nil, "none", at)
		if err != nil {
			t.Fatal(err)
		}
		if err := history.RecordConfigReconciliation(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	if candidate(now.Add(time.Hour)) {
		t.Fatal("an assignment never checked is due by its interval, not by events")
	}
	// Checked after it was last changed, with no Host event: nothing to do.
	checked(now.Add(-30 * time.Minute))
	if events(time.Time{}) || candidate(now) {
		t.Fatalf("candidate or event with nothing new")
	}
	// An assignment changed since its latest check, once the cooldown has passed.
	assignment.UpdatedAt = now.Add(-20 * time.Minute)
	if err := repository.UpdateConfigAssignment(ctx, assignment, assignment.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if !candidate(now) || candidate(now.Add(-time.Hour)) {
		t.Fatal("a changed assignment is a candidate only after the cooldown")
	}
	checked(now.Add(-10 * time.Minute))
	if candidate(now) {
		t.Fatal("still a candidate after the check of the change")
	}

	// Enrolment of the Host's agent.
	secret, token, err := resource.NewEnrollmentToken("", 0, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	token.HostID = string(host.Metadata.ID)
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	agent, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: "agent-events", Hostname: "h",
		PublicKey: ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey), LeaseID: "lease",
		LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}, "req-events",
		resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret), Hostname: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if !events(now.Add(-time.Second)) || !candidate(now) {
		t.Fatal("enrolment recorded no event")
	}

	renew := func(at time.Time) {
		t.Helper()
		if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{
			AgentID:    agent.ID,
			LeaseID:    "lease",
			ExpiresAt:  at.Add(time.Minute),
			Now:        at,
			ClientCert: false,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// A renewal in time is not a reconnect; one after the lease ran out is.
	renew(now.Add(30 * time.Second))
	if events(now.Add(time.Second)) {
		t.Fatal("a heartbeat recorded an event")
	}
	renew(now.Add(10 * time.Minute))
	if !events(now.Add(9 * time.Minute)) {
		t.Fatal("a reconnect recorded no event")
	}

	// Facts: the event carries the server's clock, and only a change makes one.
	save := func(at time.Time, cpus int) {
		t.Helper()
		if err := facts.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: ws, HostID: host.Metadata.ID, CollectedAt: at,
			OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: cpus}); err != nil {
			t.Fatal(err)
		}
	}
	wipe := func() {
		t.Helper()
		if _, err := f.raw(t).ExecContext(ctx, `DELETE FROM config_host_events`); err != nil {
			t.Fatal(err)
		}
	}
	wipe()
	save(now.Add(-2*time.Minute), 1)
	if !events(now.Add(-time.Second)) {
		t.Fatal("first facts recorded no event")
	}
	wipe()
	save(now.Add(-time.Minute), 1)
	if events(time.Time{}) {
		t.Fatal("unchanged facts recorded an event")
	}
	save(now, 2)
	if !events(now.Add(-time.Second)) {
		t.Fatal("changed facts recorded no event")
	}
	if ids, err := history.ListConfigHostEvents(ctx, f.newWorkspace(t, "other-events"), time.Time{}); err != nil || len(ids) != 0 {
		t.Fatalf("another workspace's events = %v, %v", ids, err)
	}
}
