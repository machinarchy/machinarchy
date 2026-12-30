package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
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
	now := time.Now().UTC().Truncate(time.Microsecond)
	f, _, claim := newAgentHost(t, now)
	s := f.service
	ask := func() error {
		_, err := s.SubmitOperationForRule(ctx, f.owner, domain.TargetRule{All: true}, "",
			TaskRequest{Task: resource.TaskSpec{Name: "system.facts"}})
		return err
	}
	if err := ask(); err != nil {
		t.Fatalf("run while one machine has the identity = %v", err)
	}
	claim()
	err := ask()
	if !errors.Is(err, resource.ErrAgentOnTwoMachines) || !strings.Contains(err.Error(), "web-01") {
		t.Fatalf("run while two machines have the identity = %v", err)
	}
	// Everything that asks goes through the same place; it stays an invalid
	// resource for those that decide by that (schedules, rollouts).
	if !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("refusal is not an invalid resource: %v", err)
	}
}

// newAgentHost is a fixture with the host web-01 whose agent enrolled at now.
// claim makes two machines pass over each other's leases, a second apart.
func newAgentHost(t *testing.T, now time.Time) (*managedFixture, *resource.Host, func()) {
	t.Helper()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	// The fixture has no agent gateway.
	s.agents, s.agentTrust = f.stores.Agents, f.stores.Agents
	profile, err := s.CreateAccessProfile(ctx, f.owner, "agent", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.CreateHost(ctx, f.owner, "web-01", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID, ProfileRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	hash := resource.HashEnrollmentToken("token-for-web-01")
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, resource.EnrollmentToken{ID: "enr-web-01", Hash: hash, HostID: string(host.Metadata.ID),
		CreatedBy: f.owner.UserID, CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte("web-01"))
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: "agent-web-01", Hostname: "web-01", OS: "linux", Architecture: "amd64",
		PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now},
		"req-1", resource.Enrollment{TokenHash: hash}); err != nil {
		t.Fatal(err)
	}
	claim := func() {
		t.Helper()
		for i, named := range []string{"L0", "L0", "L1", "L2"} {
			at := now.Add(time.Duration(i+1) * time.Second)
			if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: "agent-web-01", NamedLeaseID: named,
				SharedWindow: 2 * time.Minute, LeaseID: []string{"L1", "L2", "L3", "L4"}[i], ExpiresAt: at.Add(time.Minute), Now: at}); err != nil {
				t.Fatal(err)
			}
		}
	}

	return f, host, claim
}

// Only an owner in a login session settles a shared identity, against the host
// as they saw it, and only once one machine is alone (ADR-134 §3).
func TestOnlyAnOwnerInASessionSettlesASharedIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	trust := func(f *managedFixture, p domain.Principal, host *resource.Host, revision uint64) error {
		_, err := f.service.TrustAgentIdentity(ctx, p, host.Metadata.ID, "agent-web-01", "", revision)
		return err
	}
	current := func(f *managedFixture, host *resource.Host) uint64 {
		t.Helper()
		got, err := f.service.HostService.hosts.GetHost(ctx, f.owner.WorkspaceID, host.Metadata.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Metadata.Revision
	}

	f, host, claim := newAgentHost(t, now)
	claim()
	if err := trust(f, f.owner, host, current(f, host)); !errors.Is(err, resource.ErrAgentOnTwoMachines) {
		t.Fatalf("trust while both are there = %v", err)
	}

	// Two machines twelve minutes ago, one alone since.
	f, host, claim = newAgentHost(t, now.Add(-12*time.Minute))
	claim()
	lease := "L4"
	for i, at := 0, now.Add(-12*time.Minute+50*time.Second); !at.After(now); i, at = i+1, at.Add(50*time.Second) {
		next := fmt.Sprintf("A%d", i)
		if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: "agent-web-01", NamedLeaseID: lease,
			SharedWindow: 2 * time.Minute, LeaseID: next, ExpiresAt: at.Add(time.Minute), Now: at}); err != nil {
			t.Fatal(err)
		}
		lease = next
	}
	revision := current(f, host)
	token, operator := f.owner, f.owner
	token.APITokenID = 7
	operator.Role = domain.RoleOperator
	for name, p := range map[string]domain.Principal{"API token": token, "operator": operator} {
		if err := trust(f, p, host, revision); err == nil || !strings.Contains(err.Error(), "owner") {
			t.Errorf("trust by %s = %v", name, err)
		}
	}
	if err := trust(f, f.owner, host, revision+1); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("trust of another revision = %v", err)
	}
	if err := trust(f, f.owner, host, revision); err != nil {
		t.Fatalf("trust = %v", err)
	}
	if err := trust(f, f.owner, host, current(f, host)); !errors.Is(err, resource.ErrAgentNotShared) {
		t.Fatalf("trust again = %v", err)
	}
}
