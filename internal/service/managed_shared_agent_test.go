package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Something new that is asked for a host whose agent identity two machines use
// is refused at once and says why (ADR-134 §2).
func TestNothingNewForAHostTwoMachinesClaim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	s.agents = f.stores.Agents // the fixture has no agent gateway
	profile, err := s.CreateAccessProfile(ctx, f.owner, "agent", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.CreateHost(ctx, f.owner, "web-01", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID, ProfileRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	hash := resource.HashEnrollmentToken("token-for-web-01")
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, resource.EnrollmentToken{ID: "enr-web-01", Hash: hash, HostID: string(host.Metadata.ID),
		CreatedBy: f.owner.UserID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte("web-01"))
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: "agent-web-01", Hostname: "web-01", OS: "linux", Architecture: "amd64",
		PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now},
		"req-1", resource.Enrollment{TokenHash: hash}); err != nil {
		t.Fatal(err)
	}
	ask := func() error {
		_, err := s.SubmitOperationForRule(ctx, f.owner, domain.TargetRule{All: true}, "",
			TaskRequest{Task: resource.TaskSpec{Name: "system.facts"}})
		return err
	}
	if err := ask(); err != nil {
		t.Fatalf("run while one machine has the identity = %v", err)
	}
	// Two machines pass over each other's leases.
	for i, named := range []string{"L0", "L0", "L1", "L2"} {
		at := now.Add(time.Duration(i+1) * time.Second)
		if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: "agent-web-01", NamedLeaseID: named,
			SharedWindow: 2 * time.Minute, LeaseID: []string{"L1", "L2", "L3", "L4"}[i], ExpiresAt: at.Add(time.Minute), Now: at}); err != nil {
			t.Fatal(err)
		}
	}
	err = ask()
	if !errors.Is(err, resource.ErrAgentOnTwoMachines) || !strings.Contains(err.Error(), "web-01") {
		t.Fatalf("run while two machines have the identity = %v", err)
	}
	// Everything that asks goes through the same place; it stays an invalid
	// resource for those that decide by that (schedules, rollouts).
	if !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("refusal is not an invalid resource: %v", err)
	}
}
