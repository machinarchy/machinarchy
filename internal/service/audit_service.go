package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type auditService struct {
	store domain.AuditStore
	guard domain.AnchorGuard
}

var _ domain.AuditService = (*auditService)(nil)

// NewAuditService creates the owner-only audit trail reader.
//
// guard may be nil; when set, a prune is refused while it reports the external
// anchor stale (ADR-063).
func NewAuditService(store domain.AuditStore, guard domain.AnchorGuard) (domain.AuditService, error) {
	if store == nil {
		return nil, errors.New("audit service requires an audit store")
	}
	return &auditService{store: store, guard: guard}, nil
}

// authorizeAuditRead allows only human sessions whose role carries audit:read
// (owners). The route layer enforces the same rule; repeating it keeps the
// service safe if it is reused from another entry point.
func authorizeAuditRead(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 ||
		principal.APITokenID != 0 || !principal.Role.Allows(domain.PermissionAuditRead) {
		return domain.ErrPermissionDenied
	}
	return nil
}

func (s *auditService) List(ctx context.Context, principal domain.Principal, filter domain.AuditFilter) ([]domain.AuditEvent, error) {
	if ctx == nil {
		return nil, errors.New("audit list context is required")
	}
	if err := authorizeAuditRead(principal); err != nil {
		return nil, err
	}
	filter, err := domain.NormalizeAuditFilter(filter)
	if err != nil {
		return nil, err
	}
	return s.store.ListAuditEvents(ctx, principal.WorkspaceID, filter)
}

func (s *auditService) Verify(ctx context.Context, principal domain.Principal) (*domain.AuditVerification, error) {
	if ctx == nil {
		return nil, errors.New("audit verify context is required")
	}
	if err := authorizeAuditRead(principal); err != nil {
		return nil, err
	}
	result, err := s.store.VerifyAuditChain(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("verify audit chain: %w", err)
	}
	return result, nil
}

func (s *auditService) Prune(ctx context.Context, principal domain.Principal, req domain.AuditPruneRequest) (*domain.AuditCheckpoint, error) {
	if ctx == nil {
		return nil, errors.New("audit prune context is required")
	}
	if err := authorizeAuditRead(principal); err != nil {
		return nil, err
	}
	if err := domain.ValidateAuditPrune(req); err != nil {
		return nil, err
	}
	req.ArchiveHeadHash = strings.ToLower(req.ArchiveHeadHash)
	if s.guard != nil {
		if err := s.guard.CheckAnchorFresh(ctx, principal.WorkspaceID); err != nil {
			if errors.Is(err, domain.ErrAuditAnchorStale) {
				return nil, err
			}
			return nil, fmt.Errorf("check audit anchor: %w", err)
		}
	}
	actor := domain.AuditActor{UserID: principal.UserID, Source: "api"}
	if prior, ok := domain.AuditActorFrom(ctx); ok {
		actor = prior
	}
	checkpoint, err := s.store.PruneAudit(domain.WithAuditActor(ctx, actor), principal.WorkspaceID, req, time.Now())
	if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, domain.ErrAuditArchiveMismatch) {
		return nil, err // the message tells the owner what to fix
	}
	if err != nil {
		return nil, fmt.Errorf("prune audit trail: %w", err)
	}
	return checkpoint, nil
}
