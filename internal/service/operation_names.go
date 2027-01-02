package service

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ListOperations lists runs, newest first, each with what ran and who asked as
// far as the principal may know.
func (s *OperationService) ListOperations(ctx context.Context, principal domain.Principal, filter resource.OperationListFilter) (*resource.Page[resource.OperationSummary], error) {
	// Whose role differs by environment needs to know where each run went.
	filter.HostEnvironments = principal.Scoped() ||
		!principal.Role.Allows(domain.PermissionRunsExecute) && principal.AllowsSomewhere(domain.PermissionRunsExecute)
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
	if principal.Scoped() || !shown {
		// A Host that is gone reads as environment 0: the workspace role's.
		shown = len(summary.HostEnvironments) > 0 && mayReadOutput(principal, summary.HostEnvironments)
	}
	// Whoever asked an owner for it reads what they asked for.
	asked := summary.Requested && principal.APITokenID == 0 && summary.CreatedBy.APITokenID == 0 && summary.CreatedBy.UserID == principal.UserID
	if shown || asked {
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
