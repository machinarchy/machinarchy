package service

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// removedAtAddress lists a host at the address that is gone when it is read.
type removedAtAddress struct {
	resource.JoinTokenStore
	resource.HostStore
}

func (removedAtAddress) HostsAtAddress(context.Context, domain.WorkspaceID, netip.Addr) ([]resource.HostAtAddress, error) {
	return []resource.HostAtAddress{{ID: "old", TokenID: "token"}}, nil
}

func (removedAtAddress) GetHost(context.Context, domain.WorkspaceID, resource.ID) (*resource.Host, error) {
	return nil, resource.ErrHostNotFound
}

// A full token looks at the hosts at the address before the join does. One
// removed meanwhile is a reason to try again: 404 stops the start script.
func TestFullJoinTokenWhenTheHostAtTheAddressGoes(t *testing.T) {
	t.Parallel()
	s := &JoinTokenService{tokens: removedAtAddress{}, joinHosts: removedAtAddress{}}
	_, err := s.mayAddNoHost(context.Background(), resource.JoinToken{ID: "token"}, nil, netip.MustParseAddr("203.0.113.1"))
	if !errors.Is(err, resource.ErrJoinAddressTaken) || errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("mayAddNoHost = %v, want to try again", err)
	}
}
