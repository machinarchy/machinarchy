package service

import (
	"context"
	"errors"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// hostEnvironments looks up the environment of Hosts once per request.
// A Host that no longer exists maps to false.
type hostEnvironments struct {
	scope *inventoryScope
	cache map[resource.ID]*int
}

func newHostEnvironments(scope *inventoryScope) *hostEnvironments {
	return &hostEnvironments{scope: scope, cache: map[resource.ID]*int{}}
}

func (h *hostEnvironments) of(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (int, bool, error) {
	if known, ok := h.cache[id]; ok {
		if known == nil {
			return 0, false, nil
		}
		return *known, true, nil
	}
	host, err := h.scope.hosts.GetHost(ctx, workspaceID, id)
	if errors.Is(err, resource.ErrHostNotFound) {
		h.cache[id] = nil
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	environmentID := host.Metadata.EnvironmentID
	h.cache[id] = &environmentID
	return environmentID, true, nil
}

// operationEnvironments returns the environments an Operation's targets are in
// now. It reports false when the Operation is not visible to a scoped token:
// it has no targets, a target's Host is deleted, or any Host is in an
// unlisted environment (ADR-111 §5). Nothing about the hidden part is named.
func (s *OperationService) operationEnvironments(ctx context.Context, principal domain.Principal, hosts *hostEnvironments, op *resource.Operation) ([]int, bool, error) {
	if len(op.Status.Targets) == 0 {
		return nil, false, nil
	}
	environmentIDs := make([]int, 0, len(op.Status.Targets))
	for _, target := range op.Status.Targets {
		environmentID, found, err := hosts.of(ctx, principal.WorkspaceID, target.Spec.HostID)
		if err != nil {
			return nil, false, err
		}
		if !found || !principal.SeesEnvironment(environmentID) {
			return nil, false, nil
		}
		environmentIDs = append(environmentIDs, environmentID)
	}
	return environmentIDs, true, nil
}

// mayReadOutput reports whether the principal may run commands in every one of
// the environments, which is what shows arguments and output (AUDIT S-04).
func mayReadOutput(principal domain.Principal, environmentIDs []int) bool {
	for _, id := range environmentIDs {
		if !principal.AllowsIn(domain.PermissionRunsExecute, id) {
			return false
		}
	}
	return true
}

// listVisibleOperations fills a page for a scoped token from later pages of
// the workspace's Operations, so an empty or short page never hides results
// behind a cursor.
func (s *OperationService) listVisibleOperations(ctx context.Context, principal domain.Principal, filter resource.OperationListFilter) (*resource.Page[resource.OperationSummary], error) {
	hosts := newHostEnvironments(s.scope)
	out := &resource.Page[resource.OperationSummary]{Items: []resource.OperationSummary{}}
	for {
		summaries, err := s.operations.ListOperations(ctx, filter)
		if err != nil {
			return nil, err
		}
		for _, summary := range summaries {
			op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, summary.ID)
			if errors.Is(err, resource.ErrOperationNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if _, visible, err := s.operationEnvironments(ctx, principal, hosts, op); err != nil {
				return nil, err
			} else if !visible {
				continue
			}
			out.Items = append(out.Items, summary)
			if len(out.Items) == filter.Limit {
				// The cursor is the last item returned, so the rest of this
				// batch is read again on the next page.
				out.NextCursor = summary.Cursor
				return out, nil
			}
		}
		if len(summaries) < filter.Limit {
			return out, nil
		}
		filter.After = summaries[len(summaries)-1].Cursor
	}
}

// mayShowOutput reports whether arguments and output of op may be shown to the
// principal. A scoped token needs the op to be visible (otherwise it does not
// exist for the token) and runs:execute in every environment it touches.
func (s *OperationService) mayShowOutput(ctx context.Context, principal domain.Principal, op *resource.Operation) (bool, error) {
	if !principal.Scoped() {
		return principal.Role.Allows(domain.PermissionRunsExecute), nil
	}
	environmentIDs, visible, err := s.operationEnvironments(ctx, principal, newHostEnvironments(s.scope), op)
	if err != nil {
		return false, err
	}
	if !visible {
		return false, resource.ErrOperationNotFound // other environments do not exist for the token (ADR-111 §5)
	}
	return mayReadOutput(principal, environmentIDs), nil
}
