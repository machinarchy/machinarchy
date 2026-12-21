package service

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ListConfigPlans returns one page of the workspace's plans, newest first. It
// needs what reading one plan needs and shows no Host, item or change.
func (s *ConfigPlanService) ListConfigPlans(ctx context.Context, principal domain.Principal, filter resource.ConfigPlanListFilter) (*resource.Page[resource.ConfigPlanSummary], error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if filter.AssignmentID != "" {
		if err := filter.AssignmentID.Validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid assignment ID", resource.ErrInvalidResource)
		}
	}
	filter.WorkspaceID = principal.WorkspaceID
	filter.Limit = resource.PageLimit(filter.Limit)
	summaries, err := s.configurations.ListConfigPlanSummaries(ctx, filter)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.ConfigPlanSummary]{Items: summaries}
	if len(summaries) == filter.Limit {
		page.NextCursor = summaries[len(summaries)-1].Cursor
	}
	return page, nil
}
