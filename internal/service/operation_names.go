package service

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ListOperations lists runs, newest first, each with what ran and who asked as
// far as the principal may know.
func (s *OperationService) ListOperations(ctx context.Context, principal domain.Principal, filter resource.OperationListFilter) (*resource.Page[resource.OperationSummary], error) {
	filter.HostEnvironments = principal.Scoped()
	page, err := s.listOperations(ctx, principal, filter)
	if err != nil {
		return nil, err
	}
	for i := range page.Items {
		nameOperation(principal, &page.Items[i])
	}
	return page, nil
}

// nameOperation says what ran to who may see the arguments of the run, by the
// rule of GetOperation (mayShowOutput), and who asked to who may list members.
func nameOperation(principal domain.Principal, summary *resource.OperationSummary) {
	shown := principal.Role.Allows(domain.PermissionRunsExecute)
	if principal.Scoped() {
		shown = len(summary.HostEnvironments) > 0 && mayReadOutput(principal, summary.HostEnvironments)
	}
	if shown {
		summary.Title = summary.Command
	} else {
		summary.TitleHidden = summary.Command != ""
	}
	// The route that lists members refuses API tokens, an owner's too.
	members := principal.APITokenID == 0 && principal.Role.Allows(domain.PermissionMembersManage)
	if members || summary.CreatedBy.UserID == principal.UserID {
		summary.CreatedByName = summary.CreatedByUsername
	}
	summary.Command, summary.CreatedByUsername, summary.HostEnvironments = "", "", nil
}
