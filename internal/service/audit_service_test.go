package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type auditFakeStore struct {
	events       []domain.AuditEvent
	err          error
	listCalls    int
	gotWorkspace domain.WorkspaceID
	gotFilter    domain.AuditFilter
	verifyCalls  int
	pruneCalls   int
	gotPrune     domain.AuditPruneRequest
}

func (f *auditFakeStore) PruneAudit(_ context.Context, workspaceID domain.WorkspaceID, req domain.AuditPruneRequest, _ time.Time) (*domain.AuditCheckpoint, error) {
	f.pruneCalls++
	f.gotWorkspace, f.gotPrune = workspaceID, req
	if f.err != nil {
		return nil, f.err
	}
	return &domain.AuditCheckpoint{ID: 1, LastEventID: req.BeforeID - 1, LastHash: req.ArchiveHeadHash, EventsRemoved: req.ArchiveCount}, nil
}

func (f *auditFakeStore) ListAuditEvents(_ context.Context, workspaceID domain.WorkspaceID, filter domain.AuditFilter) ([]domain.AuditEvent, error) {
	f.listCalls++
	f.gotWorkspace, f.gotFilter = workspaceID, filter
	return f.events, f.err
}

func (f *auditFakeStore) VerifyAuditChain(_ context.Context, workspaceID domain.WorkspaceID) (*domain.AuditVerification, error) {
	f.verifyCalls++
	f.gotWorkspace = workspaceID
	if f.err != nil {
		return nil, f.err
	}
	return &domain.AuditVerification{Valid: true, Events: len(f.events), HeadHash: domain.AuditGenesisHash}, nil
}

func TestAuditServiceRequiresAHumanOwner(t *testing.T) {
	t.Parallel()
	denied := map[string]domain.Principal{
		"operator":     {UserID: 3, WorkspaceID: 7, Role: domain.RoleOperator},
		"reader":       {UserID: 2, WorkspaceID: 7, Role: domain.RoleReader},
		"api token":    {UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner, APITokenID: 9},
		"no user":      {WorkspaceID: 7, Role: domain.RoleOwner},
		"no workspace": {UserID: 1, Role: domain.RoleOwner},
		"no role":      {UserID: 1, WorkspaceID: 7},
	}
	for name, principal := range denied {
		t.Run(name, func(t *testing.T) {
			store := &auditFakeStore{}
			svc, err := NewAuditService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.List(context.Background(), principal, domain.AuditFilter{}); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("List() error = %v, want ErrPermissionDenied", err)
			}
			if _, err := svc.Verify(context.Background(), principal); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("Verify() error = %v, want ErrPermissionDenied", err)
			}
			valid := domain.AuditPruneRequest{BeforeID: 5, ArchiveCount: 4, ArchiveHeadHash: strings.Repeat("a", 64)}
			if _, err := svc.Prune(context.Background(), principal, valid); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("Prune() error = %v, want ErrPermissionDenied", err)
			}
			if store.listCalls != 0 || store.verifyCalls != 0 || store.pruneCalls != 0 {
				t.Error("a denied caller must never reach the store")
			}
		})
	}
}

func TestAuditServiceListAndVerifyUseTheCallersWorkspace(t *testing.T) {
	t.Parallel()
	store := &auditFakeStore{events: []domain.AuditEvent{{ID: 2}, {ID: 1}}}
	svc, _ := NewAuditService(store, nil)
	owner := domain.Principal{UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner}

	events, err := svc.List(context.Background(), owner, domain.AuditFilter{Limit: domain.MaxAuditPageSize * 10, Action: " host.created "})
	if err != nil || len(events) != 2 {
		t.Fatalf("List() = %v, %v", events, err)
	}
	if store.gotWorkspace != 7 || store.gotFilter.Limit != domain.MaxAuditPageSize || store.gotFilter.Action != "host.created" {
		t.Errorf("store saw workspace %d filter %+v; the workspace must come from the principal and the filter must be normalized", store.gotWorkspace, store.gotFilter)
	}

	result, err := svc.Verify(context.Background(), owner)
	if err != nil || !result.Valid || result.Events != 2 || store.gotWorkspace != 7 {
		t.Fatalf("Verify() = %+v, %v", result, err)
	}
}

func TestAuditServiceRejectsBadFiltersAndPropagatesStoreErrors(t *testing.T) {
	t.Parallel()
	store := &auditFakeStore{}
	svc, _ := NewAuditService(store, nil)
	owner := domain.Principal{UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner}

	if _, err := svc.List(context.Background(), owner, domain.AuditFilter{Limit: -1}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("negative limit error = %v, want ErrInvalidInput", err)
	}
	if store.listCalls != 0 {
		t.Error("an invalid filter must not reach the store")
	}
	store.err = errors.New("database is down")
	if _, err := svc.List(context.Background(), owner, domain.AuditFilter{}); err == nil {
		t.Error("store errors must be returned")
	}
	if _, err := svc.Verify(context.Background(), owner); err == nil {
		t.Error("store errors must be returned from Verify")
	}
	if _, err := NewAuditService(nil, nil); err == nil {
		t.Error("a nil store must be rejected")
	}
}

func TestAuditServicePruneValidatesAndScopes(t *testing.T) {
	t.Parallel()
	owner := domain.Principal{UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner}
	hash := strings.Repeat("A", 64)
	for name, req := range map[string]domain.AuditPruneRequest{
		"no cutoff":     {ArchiveCount: 1, ArchiveHeadHash: hash},
		"first event":   {BeforeID: 1, ArchiveCount: 1, ArchiveHeadHash: hash},
		"no count":      {BeforeID: 5, ArchiveHeadHash: hash},
		"short hash":    {BeforeID: 5, ArchiveCount: 1, ArchiveHeadHash: "abc"},
		"non-hex hash":  {BeforeID: 5, ArchiveCount: 1, ArchiveHeadHash: strings.Repeat("z", 64)},
		"negative cuts": {BeforeID: -3, ArchiveCount: 1, ArchiveHeadHash: hash},
	} {
		store := &auditFakeStore{}
		svc, _ := NewAuditService(store, nil)
		if _, err := svc.Prune(context.Background(), owner, req); !errors.Is(err, domain.ErrInvalidInput) || store.pruneCalls != 0 {
			t.Errorf("%s: error = %v, store calls = %d; want ErrInvalidInput and no store call", name, err, store.pruneCalls)
		}
	}

	store := &auditFakeStore{}
	svc, _ := NewAuditService(store, nil)
	if _, err := svc.Prune(context.Background(), owner, domain.AuditPruneRequest{BeforeID: 5, ArchiveCount: 4, ArchiveHeadHash: hash}); err != nil {
		t.Fatalf("Prune() error = %v", err)
	}
	if store.gotWorkspace != 7 || store.gotPrune.ArchiveHeadHash != strings.ToLower(hash) {
		t.Errorf("store saw workspace %d request %+v; want the caller's workspace and a lower-case hash", store.gotWorkspace, store.gotPrune)
	}

	failing := &auditFakeStore{err: domain.ErrAuditArchiveMismatch}
	svc, _ = NewAuditService(failing, nil)
	if _, err := svc.Prune(context.Background(), owner, domain.AuditPruneRequest{BeforeID: 5, ArchiveCount: 4, ArchiveHeadHash: hash}); !errors.Is(err, domain.ErrAuditArchiveMismatch) {
		t.Errorf("mismatch error = %v, want ErrAuditArchiveMismatch", err)
	}
}

type fakeGuard struct{ err error }

func (g fakeGuard) CheckAnchorFresh(context.Context, domain.WorkspaceID) error { return g.err }

func TestAuditServicePruneWaitsForAFreshAnchor(t *testing.T) {
	t.Parallel()
	owner := domain.Principal{UserID: 1, WorkspaceID: 7, Role: domain.RoleOwner}
	req := domain.AuditPruneRequest{BeforeID: 5, ArchiveCount: 4, ArchiveHeadHash: strings.Repeat("a", 64)}
	for name, tc := range map[string]struct {
		guard      domain.AnchorGuard
		err        error
		wantStale  bool
		wantPruned int
	}{
		"no guard":       {nil, nil, false, 1},
		"fresh":          {fakeGuard{}, nil, false, 1},
		"stale":          {fakeGuard{domain.ErrAuditAnchorStale}, nil, true, 0},
		"guard unusable": {fakeGuard{errors.New("db down")}, nil, false, 0},
	} {
		store := &auditFakeStore{}
		svc, _ := NewAuditService(store, tc.guard)
		_, err := svc.Prune(context.Background(), owner, req)
		if errors.Is(err, domain.ErrAuditAnchorStale) != tc.wantStale || store.pruneCalls != tc.wantPruned {
			t.Errorf("%s: err = %v, prune calls = %d, want stale=%v prunes=%d", name, err, store.pruneCalls, tc.wantStale, tc.wantPruned)
		}
	}
}
