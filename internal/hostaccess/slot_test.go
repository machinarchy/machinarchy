package hostaccess

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// A reserved slot serves the command of its holder, and nobody else, until it
// is released.
func TestReservedSlot(t *testing.T) {
	server := sshtest.Start(t, sshtest.Options{Password: "ssh-test-password"})
	connector, err := NewSSHConnector(&testResolver{}, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}},
		1, 5*time.Second, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	host, revision := testHostAndRevision(t, server.Addr(), server.Fingerprint)
	ctx := context.Background()
	hold, release, err := connector.ReserveSlot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	held := hold(ctx)
	if _, err := connector.RunExecutor(held, host, revision, "op", "true", nil); err != nil {
		t.Fatal(err)
	}
	again, releaseAgain, err := connector.ReserveSlot(held)
	if err != nil {
		t.Fatal(err)
	}
	releaseAgain() // the holder's slot stays
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := connector.RunExecutor(short, host, revision, "op", "true", nil); !errors.Is(err, ErrCapacity) {
		t.Fatalf("without the slot: %v", err)
	}
	release()
	release() // freeing twice frees once
	if _, err := connector.RunExecutor(again(held), host, revision, "op", "true", nil); err != nil {
		t.Fatal(err)
	}
	if len(connector.slots) != 0 {
		t.Fatalf("%d slots still taken", len(connector.slots))
	}
}
