package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

func TestDeniedTargetRejected(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	s.targetPolicy = func() netpolicy.Policy { return netpolicy.Policy{AllowedPorts: []uint16{22}} }

	at := func(endpoint string) resource.HostSpec {
		return resource.HostSpec{Presence: resource.PresenceManaged, AccessTarget: resource.HostAccessTarget{Endpoint: endpoint}}
	}
	denied := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, domain.ErrTargetNotAllowed) || !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v, want a denied target", what, err)
		}
	}

	// Register: a denied address or port is not stored.
	for _, endpoint := range []string{"169.254.169.254:22", "10.0.0.5:22", "192.0.2.10:2222"} {
		_, err := s.CreateHost(ctx, f.operator, "bad", nil, at(endpoint))
		denied("create "+endpoint, err)
	}

	// The refusal names the rule's setting and no address.
	for endpoint, setting := range map[string]string{"10.0.0.5:22": "ssh.allowPrivate", "192.0.2.10:2222": "ssh.allowedPorts"} {
		_, err := s.CreateHost(ctx, f.operator, "bad", nil, at(endpoint))
		if err == nil || !strings.Contains(err.Error(), setting) || strings.Contains(err.Error(), "10.0.0.5") {
			t.Errorf("create %s = %v, want it to name %s", endpoint, err, setting)
		}
	}

	// Import: the denied item fails alone, in a dry run too.
	for _, validateOnly := range []bool{true, false} {
		name := "batch-ok"
		result, err := s.CreateHostsBatch(ctx, f.operator, []HostCreate{
			{Name: "batch-bad", Spec: at("127.0.0.1:22")}, {Name: name, Spec: at("192.0.2.11:22")},
		}, validateOnly)
		if err != nil {
			t.Fatal(err)
		}
		if result.Failed != 1 || result.Results[0].Status != BatchInvalid || result.Results[0].ID != "" ||
			result.Results[1].Status == BatchInvalid {
			t.Errorf("batch validateOnly=%v = %+v", validateOnly, result)
		}
	}

	// Update: the stored spec stays as it was.
	host, err := s.CreateHost(ctx, f.operator, "web-1", nil, at("192.0.2.10:22"))
	if err != nil {
		t.Fatal(err)
	}
	denied("update", s.UpdateHost(ctx, f.operator, host.Metadata.ID, host.Metadata.Revision, host.Metadata.Generation, at("127.0.0.1:22")))
	stored, err := s.GetHost(ctx, f.reader, host.Metadata.ID)
	if err != nil || stored.Spec.AccessTarget.Endpoint != "192.0.2.10:22" || stored.Metadata.Revision != host.Metadata.Revision {
		t.Fatalf("host after a refused update = %+v, %v", stored, err)
	}
	page, err := s.ListHosts(ctx, f.reader, HostQuery{})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("stored hosts = %+v, %v; want web-1 and batch-ok", page, err)
	}

	// Agent hosts are never dialed; an unknown profile exempts nothing.
	agent, err := s.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	spec := at("10.0.0.7:22")
	spec.AccessProfileID, spec.ProfileRevision = agent.ID, agent.CurrentRevision
	if _, err := s.CreateHost(ctx, f.owner, "agent-1", nil, spec); err != nil {
		t.Errorf("agent host = %v", err)
	}
	if spec.AccessProfileID, err = resource.NewResourceID(); err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateHost(ctx, f.owner, "ghost", nil, spec)
	denied("create with an unknown profile", err)
}
