package hostaccess_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
)

type agentProfiles struct {
	profile  *resource.AccessProfile
	revision resource.AccessProfileRevision
}

func (p agentProfiles) GetAccessProfile(context.Context, domain.WorkspaceID, resource.ID) (*resource.AccessProfile, error) {
	return p.profile, nil
}
func (p agentProfiles) GetAccessProfileRevision(context.Context, domain.WorkspaceID, resource.ID, uint64) (*resource.AccessProfileRevision, error) {
	return &p.revision, nil
}

type agentBinding struct {
	agent *resource.Agent
	err   error
}

func (b agentBinding) HostAgent(context.Context, domain.WorkspaceID, string) (*resource.Agent, error) {
	return b.agent, b.err
}

// sshForbidden fails the test if an agent host is ever contacted over SSH.
type sshForbidden struct{ t *testing.T }

func (c sshForbidden) Verify(context.Context, *resource.Host, *resource.AccessProfileRevision) error {
	c.t.Error("an agent host was verified over SSH")
	return errors.New("ssh")
}
func TestAgentHostReadyFollowsItsAgent(t *testing.T) {
	now := time.Now()
	profile, revision, err := resource.NewAccessProfile(1, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(1, 0, "agent-0", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	revoked := now.Add(-time.Minute)
	sharedAt, longAgo := now.Add(-time.Minute), now.Add(-time.Hour)
	cases := []struct {
		name      string
		bindings  *agentBinding
		ready     resource.ConditionStatus
		reason    string
		reachable resource.ConditionStatus
	}{
		{"gateway disabled", nil, resource.ConditionFalse, "AgentGatewayDisabled", resource.ConditionUnknown},
		{"not enrolled", &agentBinding{err: resource.ErrHostNotBound}, resource.ConditionFalse, "AgentNotEnrolled", resource.ConditionUnknown},
		{"store error", &agentBinding{err: errors.New("database is locked")}, resource.ConditionFalse, "AgentBindingUnavailable", resource.ConditionFalse},
		{"lease expired", &agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(-time.Second)}}, resource.ConditionFalse, "AgentDisconnected", resource.ConditionFalse},
		{"wrong clock", &agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(-time.Minute), ClockOff: -5 * time.Minute,
			ClockOffAt: &sharedAt}}, resource.ConditionFalse, "AgentClockWrong", resource.ConditionFalse},
		{"clock was wrong long ago", &agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(-time.Hour), ClockOff: -5 * time.Minute,
			ClockOffAt: &longAgo}}, resource.ConditionFalse, "AgentDisconnected", resource.ConditionFalse},
		{"revoked", &agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(time.Hour), RevokedAt: &revoked}}, resource.ConditionFalse, "AgentDisconnected", resource.ConditionFalse},
		{"two machines", &agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(time.Hour), SharedSince: &sharedAt,
			Address: "203.0.113.9", OtherAddress: "198.51.100.1"}}, resource.ConditionFalse, "AgentOnTwoMachines", resource.ConditionTrue},
		{"connected", &agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(time.Hour)}}, resource.ConditionTrue, "AgentConnected", resource.ConditionTrue},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var options []hostaccess.Option
			if c.bindings != nil {
				options = append(options, hostaccess.WithAgentBindings(*c.bindings))
			}
			reconciler, err := hostaccess.NewAccessChecker(agentProfiles{profile, revision}, sshForbidden{t}, options...)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := reconciler.ReconcileHost(context.Background(), host)
			if err != nil {
				t.Fatal(err)
			}
			ready, reachable := observed.Conditions[0], observed.Conditions[1]
			if ready.Type != "Ready" || ready.Status != c.ready || ready.Reason != c.reason || reachable.Status != c.reachable {
				t.Fatalf("conditions = %+v", observed.Conditions)
			}
			// Since when and where, in an order that stays when the other renews.
			want := "since " + sharedAt.UTC().Format(time.RFC3339) + ", at 198.51.100.1 and 203.0.113.9;"
			if c.reason == "AgentClockWrong" && !strings.Contains(ready.Message, "5m0s behind") {
				t.Fatalf("message = %q, want how far the clock is off", ready.Message)
			}
			if c.reason == "AgentOnTwoMachines" && !strings.Contains(ready.Message, want) {
				t.Fatalf("message = %q, want %q in it", ready.Message, want)
			}
		})
	}
}

// Right after the server started nobody is called gone: the agents had no
// time to come back (roadmap 161.6).
func TestAgentHostIsNotCalledGoneRightAfterAStart(t *testing.T) {
	now := time.Now()
	profile, revision, err := resource.NewAccessProfile(1, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(1, 0, "agent-0", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	gone := agentBinding{agent: &resource.Agent{ID: "a1", LeaseExpiresAt: now.Add(-time.Second)}}
	before := []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "AgentConnected"}}
	for _, c := range []struct {
		name  string
		until time.Time
		had   []resource.Condition
		want  string
	}{
		{"was ready, just started", now.Add(time.Minute), before, "AgentConnected"},
		{"was ready, started long ago", now.Add(-time.Minute), before, "AgentDisconnected"},
		{"never looked at", now.Add(time.Minute), nil, "AgentDisconnected"},
	} {
		reconciler, err := hostaccess.NewAccessChecker(agentProfiles{profile, revision}, sshForbidden{t},
			hostaccess.WithAgentBindings(gone), hostaccess.WithAgentGrace(c.until))
		if err != nil {
			t.Fatal(err)
		}
		looked := *host
		looked.Status.Conditions = c.had
		observed, err := reconciler.ReconcileHost(context.Background(), &looked)
		if err != nil {
			t.Fatal(err)
		}
		if got := resource.ReadyReason(observed.Conditions); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
