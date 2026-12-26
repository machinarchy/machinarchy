package resource

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

var ErrLeaseUnsupported = errors.New("database does not support distributed resource leases")
var ErrLeaseRequired = errors.New("a valid resource lease fence is required")

type HostKeyCursor struct {
	AfterWorkspaceID domain.WorkspaceID
	AfterID          string
	Limit            int
}

type HostKey struct {
	WorkspaceID domain.WorkspaceID
	ID          ID
}

type Lease struct {
	Kind        string
	WorkspaceID domain.WorkspaceID
	ID          string
	Owner       string
	Token       uint64
	ExpiresAt   time.Time
}

type HostKeyLister interface {
	ListHostKeys(context.Context, HostKeyCursor) ([]HostKey, error)
}

type LeaseStore interface {
	AcquireResourceLease(context.Context, Lease, time.Time, time.Duration) (Lease, bool, error)
	RenewResourceLease(context.Context, Lease, time.Time, time.Duration) (Lease, bool, error)
	ReleaseResourceLease(context.Context, Lease) error
}

// LeaseFence names the lease a write is made under; build it with Lease.Fence.
// The owner belongs to it: a released lease starts at the first token again,
// so the token alone does not tell an expired holder from the present one.
type LeaseFence struct {
	Kind        string
	WorkspaceID domain.WorkspaceID
	ID          string
	Owner       string
	Token       uint64
}

// Fence is the fence for writes made under l.
func (l Lease) Fence() LeaseFence {
	return LeaseFence{Kind: l.Kind, WorkspaceID: l.WorkspaceID, ID: l.ID, Owner: l.Owner, Token: l.Token}
}

type leaseFenceContextKey struct{}

func WithLeaseFence(ctx context.Context, fence LeaseFence) context.Context {
	return context.WithValue(ctx, leaseFenceContextKey{}, fence)
}

func LeaseFenceFromContext(ctx context.Context) (LeaseFence, bool) {
	if ctx == nil {
		return LeaseFence{}, false
	}
	fence, ok := ctx.Value(leaseFenceContextKey{}).(LeaseFence)
	return fence, ok
}
