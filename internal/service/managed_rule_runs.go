package service

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (s *OperationService) SubmitOperationForRule(ctx context.Context, principal domain.Principal, rule domain.TargetRule,
	expectTargetsHash string, request TaskRequest) (*resource.Operation, error) {
	if err := s.builder.rules.MaySubmit(principal, request, false); err != nil {
		return nil, err
	}
	caller := &targetCaller{principal: principal, asks: s.builder.rules.asksAnOwner(principal, request)}
	var ids []resource.ID
	var err error
	if request.SkipUnsupported {
		definition, definitionErr := request.Task.Definition()
		if definitionErr != nil {
			return nil, definitionErr
		}
		if !definition.Command {
			return nil, fmt.Errorf("%w: skipUnsupported is for programs", domain.ErrInvalidInput)
		}
		ids, request.leftOut, err = s.targets.ruleHostsSkipping(ctx, s.builder.profiles, caller, rule, expectTargetsHash)
	} else {
		var set *resource.HostTargetSet
		if set, err = s.targets.ruleSet(ctx, caller, rule, expectTargetsHash, nil); err == nil {
			ids = hostIDsOf(set.Matched)
		}
	}
	if err != nil {
		return nil, s.builder.rules.notGranted(principal, request, false, err)
	}
	return s.SubmitOperation(ctx, principal, ids, request)
}

func (s *targetResolver) ruleHosts(ctx context.Context, principal domain.Principal, rule domain.TargetRule, expectTargetsHash string) ([]resource.ID, error) {
	set, err := s.ruleSet(ctx, &targetCaller{principal: principal}, rule, expectTargetsHash, nil)
	if err != nil {
		return nil, err
	}
	return hostIDsOf(set.Matched), nil
}

func hostIDsOf(hosts []resource.Host) []resource.ID {
	ids := make([]resource.ID, len(hosts))
	for i, host := range hosts {
		ids[i] = host.Metadata.ID
	}
	return ids
}

// ruleSet resolves a rule for a run. adjust, when given, changes the set after
// the caller's rights were checked and before it is held to the expected hash.
func (s *targetResolver) ruleSet(ctx context.Context, caller *targetCaller, rule domain.TargetRule, expectTargetsHash string,
	adjust func(*resource.HostTargetSet) error) (*resource.HostTargetSet, error) {
	principal := caller.principal
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || (!caller.asks && !principal.AllowsSomewhere(domain.PermissionRunsExecute)) {
		return nil, domain.ErrPermissionDenied
	}
	set, err := s.resolveTargetsFor(ctx, principal, rule)
	if err != nil {
		return nil, err
	}
	// The whole rule is refused when one matched host is out of reach, naming
	// its environment; a host is never silently left out of a run.
	matchedEnvironments := make([]int, len(set.Matched))
	for i, host := range set.Matched {
		matchedEnvironments[i] = host.Metadata.EnvironmentID
	}
	if err = caller.requireRun(ctx, s.environments, matchedEnvironments); err != nil {
		return nil, err
	}
	if adjust != nil {
		if err = adjust(set); err != nil {
			return nil, err
		}
	}
	if expectTargetsHash != "" && expectTargetsHash != set.TargetsHash {
		return nil, resource.ErrTargetsChanged
	}
	if len(set.Matched) == 0 {
		if len(set.LeftOut) > 0 {
			return nil, fmt.Errorf("%w: none of the hosts the rule matches can run programs", domain.ErrInvalidInput)
		}
		return nil, fmt.Errorf("%w: the target rule matches no hosts", domain.ErrInvalidInput)
	}
	return set, nil
}
