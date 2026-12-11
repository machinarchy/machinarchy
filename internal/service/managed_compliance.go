package service

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ListCompliancePacks returns the built-in baseline packs (ADR-093 §1). It
// reads nothing of the workspace.
func (s *ManagedResourceService) ListCompliancePacks(_ context.Context, principal domain.Principal) ([]resource.CompliancePack, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionInventoryRead) {
		return nil, domain.ErrPermissionDenied
	}
	return resource.CompliancePacks(), nil
}
