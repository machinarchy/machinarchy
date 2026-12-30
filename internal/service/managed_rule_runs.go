package service

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (s *OperationService) SubmitOperationForRule(ctx context.Context, principal domain.Principal, rule domain.TargetRule,
	expectTargetsHash string, request TaskRequest) (*resource.Operation, error) {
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
		ids, request.leftOut, err = s.targets.ruleHostsSkipping(ctx, s.builder.profiles, principal, rule, expectTargetsHash)
	} else {
		ids, err = s.targets.ruleHosts(ctx, principal, rule, expectTargetsHash)
	}
	if err != nil {
		return nil, err
	}
	return s.SubmitOperation(ctx, principal, ids, request)
}

func (s *targetResolver) ruleHosts(ctx context.Context, principal domain.Principal, rule domain.TargetRule, expectTargetsHash string) ([]resource.ID, error) {
	set, err := s.ruleSet(ctx, principal, rule, expectTargetsHash, nil)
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
func (s *targetResolver) ruleSet(ctx context.Context, principal domain.Principal, rule domain.TargetRule, expectTargetsHash string,
	adjust func(*resource.HostTargetSet) error) (*resource.HostTargetSet, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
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
	if err = requireInEnvironments(ctx, s.environments, principal, domain.PermissionRunsExecute, matchedEnvironments...); err != nil {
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
