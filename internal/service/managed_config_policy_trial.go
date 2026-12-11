package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Testing a revision before publishing it (ADR-092 §6). A test is read-only:
// it stores nothing, creates no plan or Operation and contacts no Host.

// Bounds of the answer of a test. What is left out is still counted.
const (
	maxConfigPolicyTestAssignments = 100
	maxConfigPolicyTestHosts       = resource.MaxPageSize
)

// ConfigPolicyTestResult is what a document that is not published would do to
// the assignments as they are now, if it were enforced.
type ConfigPolicyTestResult struct {
	// Assignments lists those with a violation first, each part by name.
	Assignments []ConfigPolicyTestAssignment `json:"assignments"`
	// TotalAssignments counts every assignment evaluated and MoreAssignments
	// those not listed.
	TotalAssignments int `json:"totalAssignments"`
	MoreAssignments  int `json:"moreAssignments"`
	// BlockedAssignments counts every assignment with a blocked Host, listed
	// or not.
	BlockedAssignments int `json:"blockedAssignments"`
}

// ConfigPolicyTestAssignment is the answer for one assignment.
type ConfigPolicyTestAssignment struct {
	AssignmentID    resource.ID `json:"assignmentId"`
	Name            string      `json:"name"`
	ConfigurationID resource.ID `json:"configurationId"`
	Revision        uint64      `json:"revision"`
	// Violations is empty when the document's scope holds none of the Hosts
	// the assignment matches.
	Violations      []ConfigPolicyTestViolation `json:"violations"`
	TotalViolations int                         `json:"totalViolations"`
	// BlockedHosts are the matched Hosts in scope of a violating document.
	BlockedHosts      []ConfigPolicyTestHost `json:"blockedHosts"`
	TotalBlockedHosts int                    `json:"totalBlockedHosts"`
}

// ConfigPolicyTestViolation names a broken rule of the tested document.
type ConfigPolicyTestViolation struct {
	RuleID string `json:"ruleId"`
	Check  string `json:"check"`
	// ItemID is empty for a rule about the assignment.
	ItemID string `json:"itemId,omitempty"`
}

// ConfigPolicyTestHost is a Host that would be blocked.
type ConfigPolicyTestHost struct {
	HostID resource.ID `json:"hostId"`
	Name   string      `json:"name"`
}

// TestConfigPolicy evaluates a revision document, as it would be published,
// against every assignment: its configuration revision and the Hosts its
// target rule matches now. It needs inventory:read.
func (s *ConfigPolicyService) TestConfigPolicy(ctx context.Context, principal domain.Principal, document []byte) (*ConfigPolicyTestResult, error) {
	if err := s.authorizeConfigPolicyRead(principal); err != nil {
		return nil, err
	}
	if s.configurations == nil {
		return nil, errNoConfigurations
	}
	parsed, err := s.parseConfigPolicy(ctx, principal.WorkspaceID, document)
	if err != nil {
		return nil, err
	}
	revision := &resource.ConfigPolicyRevision{WorkspaceID: principal.WorkspaceID, Document: parsed.Canonical}

	result := &ConfigPolicyTestResult{}
	var violating, passing []ConfigPolicyTestAssignment
	for after := resource.ID(""); ; {
		page, err := s.configurations.ListConfigAssignments(ctx, principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		for i := range page {
			tested, err := s.testConfigPolicyOn(ctx, revision, &page[i])
			if err != nil {
				// Never taken as passing, as a plan never takes it as matching
				// nothing.
				return nil, fmt.Errorf("test assignment %s: %w", page[i].Name, err)
			}
			result.TotalAssignments++
			if tested.TotalBlockedHosts > 0 {
				result.BlockedAssignments++
			}
			if tested.TotalViolations > 0 {
				violating = append(violating, *tested)
			} else {
				passing = append(passing, *tested)
			}
		}
		if len(page) < resource.MaxPageSize {
			break
		}
		after = page[len(page)-1].ID
	}
	byName := func(a, b ConfigPolicyTestAssignment) int { return cmp.Compare(a.Name, b.Name) }
	slices.SortFunc(violating, byName)
	slices.SortFunc(passing, byName)
	result.Assignments = append(append([]ConfigPolicyTestAssignment{}, violating...), passing...)
	if len(result.Assignments) > maxConfigPolicyTestAssignments {
		result.MoreAssignments = len(result.Assignments) - maxConfigPolicyTestAssignments
		result.Assignments = result.Assignments[:maxConfigPolicyTestAssignments]
	}
	return result, nil
}

func (s *ConfigPolicyService) testConfigPolicyOn(ctx context.Context, revision *resource.ConfigPolicyRevision,
	assignment *resource.ConfigAssignment) (*ConfigPolicyTestAssignment, error) {
	configuration, err := s.reader.parsedRevision(ctx, assignment.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	set, err := s.targets.resolveTargets(ctx, assignment.WorkspaceID, assignment.Targets)
	if err != nil {
		return nil, err
	}
	tested := &ConfigPolicyTestAssignment{AssignmentID: assignment.ID, Name: assignment.Name,
		ConfigurationID: assignment.ConfigurationID, Revision: assignment.Revision,
		Violations: []ConfigPolicyTestViolation{}, BlockedHosts: []ConfigPolicyTestHost{}}
	if !revision.Covers(set.Matched) {
		return tested, nil
	}
	found := resource.NewConfigPolicyResult()
	found.Evaluate(&resource.ConfigPolicy{}, revision, configuration.Document.Items, configuration.Review, assignment.ConfigAssignmentSpec)
	if found.TotalViolations == 0 {
		return tested, nil
	}
	tested.TotalViolations = found.TotalViolations
	for _, v := range found.Violations {
		tested.Violations = append(tested.Violations, ConfigPolicyTestViolation{RuleID: v.RuleID, Check: v.Check, ItemID: v.ItemID})
	}
	for i := range set.Matched {
		host := &set.Matched[i]
		if !revision.Covers(set.Matched[i : i+1]) {
			continue
		}
		tested.TotalBlockedHosts++
		if len(tested.BlockedHosts) < maxConfigPolicyTestHosts {
			tested.BlockedHosts = append(tested.BlockedHosts, ConfigPolicyTestHost{HostID: host.Metadata.ID, Name: host.Metadata.Name})
		}
	}
	return tested, nil
}
