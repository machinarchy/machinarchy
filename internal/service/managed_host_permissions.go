package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// HostPermissionRequest asks for the lines that Hosts with the agent need in
// their allow list.
type HostPermissionRequest struct {
	HostIDs []resource.ID
	// Assignments, by ID or name. Each has to match one of the Hosts, and each
	// Host one of them.
	Assignments []string
	// Allow are more lines, for every one of the Hosts.
	Allow []string
}

// HostPermissions are the lines somebody pastes as root on the Hosts, with the
// installer of the agent (ADR-135 §5). Handing them out allows nothing yet: the
// controller cannot write them there.
type HostPermissions struct {
	Assignments []resource.PrepareAssignment `json:"assignments"`
	Hosts       []HostPermission             `json:"hosts"`
	// UsersWithUnknownGroups are accounts that may lose groups only the Host
	// knows. Each such group also needs a line: config.apply group NAME.
	UsersWithUnknownGroups []string `json:"usersWithUnknownGroups,omitempty"`
}

// HostPermission is one Host with its lines.
type HostPermission struct {
	HostID resource.ID          `json:"hostId"`
	Name   string               `json:"name"`
	Lines  []resource.AllowLine `json:"lines"`
}

// IssueHostPermissions works out the lines as hosts prepare does, and records
// them before it answers. With validateOnly it records nothing.
func (s *HostPrepareService) IssueHostPermissions(ctx context.Context, principal domain.Principal, request HostPermissionRequest, validateOnly bool) (*HostPermissions, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || principal.APITokenID != 0 || !principal.Role.Allows(domain.PermissionRunsElevate) {
		return nil, domain.ErrPermissionDenied
	}
	if err := checkPermissionRequest(request); err != nil {
		return nil, err
	}
	names, err := s.agentHostNames(ctx, principal, request.HostIDs)
	if err != nil {
		return nil, err
	}
	needs, err := s.assignmentLines(ctx, principal, request.Assignments, request.HostIDs)
	if err != nil {
		return nil, err
	}
	out := &HostPermissions{Assignments: needs.assignments, Hosts: []HostPermission{}, UsersWithUnknownGroups: needs.usersWithUnknownGroups}
	issued := make([]resource.IssuedLines, 0, len(request.HostIDs))
	for _, id := range request.HostIDs {
		add := slices.Clone(needs.lines[id])
		for _, line := range request.Allow {
			add = append(add, resource.AllowLine{Line: line, From: resource.AllowFromPerson})
		}
		// Against an empty list: what the Host has, nobody looked at. A line that
		// stands there already is not added again by the agent.
		list, err := resource.NewPrepareList(resource.NewExecutorLook(true, false, ""), add, nil, false)
		if err != nil {
			return nil, fmt.Errorf("host %s: %w", names[id], err)
		}
		out.Hosts = append(out.Hosts, HostPermission{HostID: id, Name: names[id], Lines: list.Add})
		issued = append(issued, resource.IssuedLines{HostID: id, Details: issuedLinesDetails(list.Add, needs.byHost[id])})
	}
	if validateOnly {
		return out, nil
	}
	if err := s.operations.RecordExecutorLines(ctx, principal.WorkspaceID, issued); err != nil {
		return nil, fmt.Errorf("record the lines: %w", err)
	}
	return out, nil
}

func checkPermissionRequest(request HostPermissionRequest) error {
	invalid := func(why string) error { return fmt.Errorf("%w: %s", domain.ErrInvalidInput, why) }
	switch {
	case len(request.HostIDs) == 0 || len(request.HostIDs) > resource.MaxPrepareHosts:
		return invalid(fmt.Sprintf("name 1 to %d hosts", resource.MaxPrepareHosts))
	case len(request.Assignments) == 0:
		return invalid("name an assignment whose lines the hosts need")
	case len(request.Allow) > resource.MaxPrepareLines || len(request.Assignments) > resource.MaxPrepareLines:
		return invalid(fmt.Sprintf("a host gets at most %d lines at once", resource.MaxPrepareLines))
	}
	for i, id := range request.HostIDs {
		if slices.Contains(request.HostIDs[:i], id) {
			return invalid(fmt.Sprintf("host %s is named twice", id))
		}
	}
	return nil
}

// agentHostNames returns the names of the Hosts, which all have to use the
// agent. A protected environment has to be confirmed.
func (s *HostPrepareService) agentHostNames(ctx context.Context, principal domain.Principal, ids []resource.ID) (map[resource.ID]string, error) {
	names := make(map[resource.ID]string, len(ids))
	environments := make([]int, 0, len(ids))
	agents := map[resource.ID]bool{}
	for _, id := range ids {
		host, err := s.builder.hosts.GetHost(ctx, principal.WorkspaceID, id)
		if err != nil {
			return nil, err
		}
		profile := host.Spec.AccessProfileID
		agent, known := agents[profile]
		if !known && profile != "" {
			if agent, err = usesAgent(ctx, s.builder.profiles, principal.WorkspaceID, profile); err != nil {
				return nil, err
			}
			agents[profile] = agent
		}
		if !agent {
			return nil, fmt.Errorf("%w: host %s is reached over SSH, so hosts prepare adds its lines", domain.ErrInvalidInput, host.Metadata.Name)
		}
		names[id] = host.Metadata.Name
		environments = append(environments, host.Metadata.EnvironmentID)
	}
	return names, s.builder.scope.guardEnvironments(ctx, principal.WorkspaceID, environments...)
}

const (
	// maxIssuedParts leaves room for the other details of an event.
	maxIssuedParts = 14
	// issuedLineBreak stands between two lines, because an event turns a line
	// break into a space. The SHA-256 is that of the lines with line breaks.
	issuedLineBreak = "; "
)

// issuedLinesDetails says what one Host's lines are: "added" what the assignments
// need, "by_owner" what the owner added to it; the number and the SHA-256 of
// "added_" are of all. An event holds only so many short texts, so many lines are
// spread over several and what does not fit is missing; the assignments with
// their revisions say what those were, so the lines of the owner come first.
func issuedLinesDetails(lines []resource.AllowLine, assignments []resource.PrepareAssignment) map[string]string {
	texts, names := make([]string, len(lines)), make([]string, len(assignments))
	var needed, byOwner []string
	for i, line := range lines {
		texts[i] = line.Line
		if line.From == resource.AllowFromPerson {
			byOwner = append(byOwner, line.Line)
		} else {
			needed = append(needed, line.Line)
		}
	}
	for i, assignment := range assignments {
		names[i] = fmt.Sprintf("%s@%d", assignment.Name, assignment.Revision)
	}
	details := map[string]string{"added_lines": strconv.Itoa(len(lines)), "added_sha256": textSum(strings.Join(texts, "\n"))}
	if from := strings.Join(names, ","); utf8.RuneCountInString(from) <= domain.MaxAuditDetailValue {
		details["assignments"] = from
	} else {
		details["assignments_sha256"] = textSum(from)
	}
	room := maxIssuedParts
	if len(byOwner) > 0 {
		details["by_owner_lines"] = strconv.Itoa(len(byOwner))
		room -= putParts(details, "by_owner", byOwner, room)
	}
	putParts(details, "added", needed, room)
	return details
}

// putParts puts lines under key, key_2 and so on, room of them at most, and says
// how many it used.
func putParts(details map[string]string, key string, lines []string, room int) int {
	var parts []string
	for _, line := range lines {
		last := len(parts) - 1
		switch {
		case last >= 0 && utf8.RuneCountInString(parts[last])+len(issuedLineBreak)+utf8.RuneCountInString(line) <= domain.MaxAuditDetailValue:
			parts[last] += issuedLineBreak + line
		case utf8.RuneCountInString(line) <= domain.MaxAuditDetailValue:
			parts = append(parts, line)
		}
	}
	parts = parts[:min(len(parts), room)]
	for i, part := range parts {
		name := key
		if i > 0 {
			name += "_" + strconv.Itoa(i+1)
		}
		details[name] = part
	}
	return len(parts)
}

func textSum(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
