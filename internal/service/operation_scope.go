package service

import (
	"context"
	"errors"
	"slices"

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

// load reads with one query the environments of the hosts not yet known.
func (h *hostEnvironments) load(ctx context.Context, workspaceID domain.WorkspaceID, ids []resource.ID) error {
	missing := slices.DeleteFunc(slices.Clone(ids), func(id resource.ID) bool {
		_, known := h.cache[id]
		return known
	})
	if len(missing) == 0 {
		return nil
	}
	found, err := h.scope.hosts.HostEnvironments(ctx, workspaceID, missing)
	if err != nil {
		return err
	}
	for _, id := range missing {
		h.cache[id] = nil
		if environment, ok := found[id]; ok {
			h.cache[id] = &environment
		}
	}
	return nil
}

// operationEnvironments returns the environments an Operation's targets are in
// now. It reports false when the Operation is not visible to a scoped token:
// it has no targets, a target's Host is deleted, or any Host is in an
// unlisted environment (ADR-111 §5). Nothing about the hidden part is named.
func (s *OperationService) operationEnvironments(ctx context.Context, principal domain.Principal, hosts *hostEnvironments, op *resource.Operation) ([]int, bool, error) {
	if len(op.Status.Targets) == 0 {
		return nil, false, nil
	}
	ids := make([]resource.ID, len(op.Status.Targets))
	for i := range op.Status.Targets {
		ids[i] = op.Status.Targets[i].Spec.HostID
	}
	if err := hosts.load(ctx, principal.WorkspaceID, ids); err != nil {
		return nil, false, err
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

// mayShowOutput reports whether arguments and output of op may be shown to the
// principal. A scoped token needs the op to be visible (otherwise it does not
// exist for the token).
func (s *OperationService) mayShowOutput(ctx context.Context, principal domain.Principal, op *resource.Operation) (bool, error) {
	err := s.requireOutput(ctx, principal, op)
	if errors.Is(err, domain.ErrPermissionDenied) {
		return false, nil
	}
	return err == nil, err
}

// requireOutput needs runs:execute in the environment of every Host of op, as
// they are now (ADR-131 §2). The refusal names what is missing.
func (s *OperationService) requireOutput(ctx context.Context, principal domain.Principal, op *resource.Operation) error {
	if !principal.Scoped() {
		ids := make([]resource.ID, len(op.Status.Targets))
		for i := range op.Status.Targets {
			ids[i] = op.Status.Targets[i].Spec.HostID
		}
		return requireOnHosts(ctx, s.scope.environments, s.scope.hosts, principal, domain.PermissionRunsExecute, ids)
	}
	environmentIDs, visible, err := s.operationEnvironments(ctx, principal, newHostEnvironments(s.scope), op)
	if err != nil {
		return err
	}
	if !visible {
		return resource.ErrOperationNotFound // other environments do not exist for the token (ADR-111 §5)
	}
	if !mayReadOutput(principal, environmentIDs) {
		return domain.ErrPermissionDenied
	}
	return nil
}
