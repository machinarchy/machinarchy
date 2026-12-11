package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// parseConfigPolicy reads a submitted document and turns the names in its scope
// into IDs of the workspace (ADR-092 §1).
func (s *ConfigPolicyService) parseConfigPolicy(ctx context.Context, workspaceID domain.WorkspaceID, document []byte) (*resource.ParsedConfigPolicy, error) {
	parsed, err := resource.ParseConfigPolicyDocument(document)
	if err != nil || parsed.Document.Scope == nil {
		return parsed, err
	}
	var scope resource.ConfigPolicyScope
	for _, ref := range parsed.Document.Scope.Environments {
		id, err := s.scope.environmentByRef(ctx, workspaceID, ref)
		if err != nil {
			return nil, err
		}
		scope.Environments = append(scope.Environments, id)
	}
	for _, ref := range parsed.Document.Scope.Hosts {
		id, err := s.scope.hostByRef(ctx, workspaceID, ref)
		if errors.Is(err, resource.ErrHostNotFound) {
			return nil, invalidScope("names a Host that does not exist")
		}
		if err != nil {
			return nil, err
		}
		scope.Hosts = append(scope.Hosts, string(id))
	}
	// Parsing again refuses a Host or environment named twice, as ID and name.
	return parsed.WithScope(scope)
}

// environmentByRef finds one environment of the workspace by ID or name
// (ignoring case) and returns its ID. An ID wins over a name.
func (s *inventoryScope) environmentByRef(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (string, error) {
	if s.environments == nil {
		return "", invalidScope("names environments, which this server does not have")
	}
	list, err := s.environments.ListEnvironments(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	var named []string
	for _, environment := range list {
		id := strconv.Itoa(environment.ID)
		if id == ref {
			return id, nil
		}
		if strings.EqualFold(environment.Name, ref) {
			named = append(named, id)
		}
	}
	switch len(named) {
	case 0:
		return "", invalidScope("names an environment that does not exist")
	case 1:
		return named[0], nil
	default:
		return "", invalidScope("names an environment by a name more than one has; use its ID")
	}
}

func invalidScope(problem string) error {
	return fmt.Errorf("%w: invalid config policy: scope %s", domain.ErrInvalidInput, problem)
}
