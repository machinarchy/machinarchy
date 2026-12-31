package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// HostPrepareService turns a look at Hosts into the change of their root
// executor (ADR-133).
type HostPrepareService struct {
	rules          *runRules
	targets        *targetResolver
	builder        *operationBuilder
	reader         *configReader
	configurations resource.ConfigurationRepository
	operations     resource.ApplicationOperationStore
	approvers      *approverRule
}

// HostPrepareRequest says what a preparation should do. The lists come from the
// look and the lines of assignments from the server, never from the caller.
type HostPrepareRequest struct {
	// LookID is a finished executor.look.
	LookID resource.ID
	// HostIDs are some of its Hosts; empty means all of them.
	HostIDs []resource.ID
	// AccessProfileID is the Access Profile whose login has sudo.
	AccessProfileID resource.ID
	// Assignments, by ID or name, whose lines each Host they match gets.
	Assignments []string
	Allow       []string
	Drop        []string
	// DropUnused takes out the lines from assignments that no assignment of the
	// Host needs any more.
	DropUnused bool
	Remove     bool
	Reason     string
}

// HostPreparation is what a preparation would do, and the Operation that waits
// to do it when it was asked for.
type HostPreparation struct {
	resource.PrepareInput
	// UsersWithUnknownGroups are accounts that may lose groups only the Host
	// knows. Each such group also needs a line: config.apply group NAME.
	UsersWithUnknownGroups []string            `json:"usersWithUnknownGroups,omitempty"`
	Operation              *resource.Operation `json:"operation,omitempty"`
}

// PrepareHosts makes an executor.prepare that waits for another owner, or for
// the only owner to confirm it. With
// validateOnly it only says what that would do.
func (s *HostPrepareService) PrepareHosts(ctx context.Context, principal domain.Principal, request HostPrepareRequest, validateOnly bool) (*HostPreparation, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || principal.APITokenID != 0 || !principal.Role.Allows(domain.PermissionRunsElevate) {
		return nil, domain.ErrPermissionDenied
	}
	if err := checkPrepareRequest(request); err != nil {
		return nil, err
	}
	looks, hostIDs, err := s.looked(ctx, principal, request)
	if err != nil {
		return nil, err
	}
	if err := s.checkHostsForOne(ctx, principal, len(hostIDs)); err != nil {
		return nil, err
	}
	targets, logins, err := s.hostTargets(ctx, principal, hostIDs)
	if err != nil {
		return nil, err
	}
	access, err := s.sudoAccess(ctx, principal, request.AccessProfileID)
	if err != nil {
		return nil, err
	}
	out := &HostPreparation{PrepareInput: resource.PrepareInput{Profile: request.AccessProfileID, Access: access, Look: request.LookID, Remove: request.Remove}}
	needs, err := s.assignmentLines(ctx, principal, request.Assignments, hostIDs)
	if err != nil {
		return nil, err
	}
	out.Assignments, out.UsersWithUnknownGroups = needs.assignments, needs.usersWithUnknownGroups
	var needed map[resource.ID]map[string]bool
	if request.DropUnused {
		if needed, err = s.neededLines(ctx, principal, hostIDs); err != nil {
			return nil, err
		}
	}
	for _, line := range request.Drop {
		if !slices.ContainsFunc(hostIDs, func(id resource.ID) bool { return resource.ParseAllowFile(looks[id].List).Has(line) }) {
			return nil, fmt.Errorf("%w: no list of these hosts has the line %q", domain.ErrInvalidInput, line)
		}
	}
	for _, id := range hostIDs {
		file := resource.ParseAllowFile(looks[id].List)
		add := slices.Clone(needs.lines[id])
		for _, line := range request.Allow {
			add = append(add, resource.AllowLine{Line: line, From: resource.AllowFromPerson})
		}
		list, err := resource.NewPrepareList(looks[id], add, linesToDrop(file, request, needed[id]), request.Remove)
		if err != nil {
			return nil, fmt.Errorf("host %s: %w", s.hostName(ctx, principal, id), err)
		}
		list.Login = logins[id]
		out.addList(id, list)
	}
	operation, err := s.newPreparation(ctx, principal, targets, out.PrepareInput, request.Reason)
	if err != nil {
		return nil, err
	}
	if validateOnly {
		return out, nil
	}
	if err := s.operations.CreateOperation(ctx, operation); err != nil {
		return nil, err
	}
	out.Operation = operation
	return out, nil
}

// checkHostsForOne refuses, before anything waits, what the only owner could
// not confirm (ADR-133 §5).
func (s *HostPrepareService) checkHostsForOne(ctx context.Context, principal domain.Principal, hosts int) error {
	if hosts <= resource.MaxPrepareHostsAlone || s.approvers.memberGrants == nil {
		return nil
	}
	owners, _, err := s.approvers.memberGrants.CountOwners(ctx, principal.WorkspaceID)
	if err != nil {
		return fmt.Errorf("count the owners: %w", err)
	}
	if owners == 1 {
		return fmt.Errorf("%w: with one owner, one run prepares at most %d hosts", domain.ErrInvalidInput, resource.MaxPrepareHostsAlone)
	}
	return nil
}

// linesToDrop returns the lines of one Host's file that the request takes out.
// One that is missing there is gone already.
func linesToDrop(file resource.AllowFile, request HostPrepareRequest, needed map[string]bool) []string {
	drop := slices.DeleteFunc(slices.Clone(request.Drop), func(line string) bool { return !file.Has(line) })
	if !request.DropUnused {
		return drop
	}
	for _, line := range file.FromAssignments() {
		if !needed[line] && !slices.Contains(drop, line) {
			drop = append(drop, line)
		}
	}
	return drop
}

func checkPrepareRequest(request HostPrepareRequest) error {
	invalid := func(why string) error { return fmt.Errorf("%w: %s", domain.ErrInvalidInput, why) }
	changes := len(request.Assignments)+len(request.Allow)+len(request.Drop) > 0 || request.DropUnused
	switch {
	case request.LookID.Validate() != nil:
		return invalid("lookId names no finished executor.look")
	case request.AccessProfileID.Validate() != nil:
		return invalid("accessProfileId is required: the Access Profile whose login has sudo")
	case request.Remove && changes:
		return invalid("remove takes no lines and no assignments")
	case len(request.Allow) > resource.MaxPrepareLines || len(request.Drop) > resource.MaxPrepareLines || len(request.Assignments) > resource.MaxPrepareLines:
		return invalid(fmt.Sprintf("one run takes at most %d lines", resource.MaxPrepareLines))
	}
	return nil
}

// addList adds the change of one Host, beside those that are the same.
func (p *HostPreparation) addList(id resource.ID, list resource.PrepareList) {
	for i := range p.Lists {
		other := &p.Lists[i]
		if other.Login == list.Login && other.Service == list.Service && other.BeforeSum == list.BeforeSum && other.AfterSum == list.AfterSum &&
			slices.Equal(other.Add, list.Add) && slices.Equal(other.Drop, list.Drop) {
			other.Hosts = append(other.Hosts, id)
			return
		}
	}
	list.Hosts = []resource.ID{id}
	p.Lists = append(p.Lists, list)
}

// looked returns what the look found on each Host that is to be prepared, and
// those Hosts in the order of the look. One that could not be read refuses the
// whole request: a Host is never left out silently.
func (s *HostPrepareService) looked(ctx context.Context, principal domain.Principal, request HostPrepareRequest) (map[resource.ID]resource.ExecutorLook, []resource.ID, error) {
	operation, err := s.operations.GetOperation(ctx, principal.WorkspaceID, request.LookID)
	if err != nil {
		return nil, nil, err
	}
	if operation.Spec.Task.Name != resource.TaskExecutorLook || !operation.IsTerminal() {
		return nil, nil, fmt.Errorf("%w: lookId names no finished executor.look", domain.ErrInvalidInput)
	}
	looks := map[resource.ID]resource.ExecutorLook{}
	var ids []resource.ID
	for _, target := range operation.Status.Targets {
		id := target.Spec.HostID
		if len(request.HostIDs) > 0 && !slices.Contains(request.HostIDs, id) {
			continue
		}
		if target.State != resource.TargetSucceeded || target.Result == nil {
			return nil, nil, fmt.Errorf("%w: the list of host %s was not read; see the result of the look", domain.ErrInvalidInput, target.Spec.DisplayName)
		}
		look, err := resource.ParseExecutorLook(target.Result.Output)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: the look at host %s is no longer stored; look again", domain.ErrInvalidInput, target.Spec.DisplayName)
		}
		looks[id], ids = look, append(ids, id)
	}
	for _, id := range request.HostIDs {
		if !slices.Contains(ids, id) {
			return nil, nil, fmt.Errorf("%w: host %s is not part of that look", domain.ErrInvalidInput, id)
		}
	}
	if len(ids) == 0 || len(ids) > resource.MaxPrepareHosts {
		return nil, nil, fmt.Errorf("%w: one run prepares 1 to %d hosts", domain.ErrInvalidInput, resource.MaxPrepareHosts)
	}
	return looks, ids, nil
}

// hostNeeds is what Hosts need for some assignments.
type hostNeeds struct {
	assignments            []resource.PrepareAssignment
	lines                  map[resource.ID][]resource.AllowLine
	byHost                 map[resource.ID][]resource.PrepareAssignment
	usersWithUnknownGroups []string
}

// assignmentLines returns the lines each Host needs for the named assignments.
// Every assignment has to match one of the Hosts, and every Host one of them.
func (s *HostPrepareService) assignmentLines(ctx context.Context, principal domain.Principal, refs []string, hostIDs []resource.ID) (*hostNeeds, error) {
	out := &hostNeeds{lines: map[resource.ID][]resource.AllowLine{}, byHost: map[resource.ID][]resource.PrepareAssignment{}}
	for _, ref := range refs {
		assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out.assignments, func(other resource.PrepareAssignment) bool { return other.ID == assignment.ID }) {
			continue
		}
		list, hosts, err := s.assignmentNeeds(ctx, principal, assignment)
		if err != nil {
			return nil, err
		}
		used := resource.PrepareAssignment{ID: assignment.ID, Name: assignment.Name, Revision: assignment.Revision}
		reached := false
		for _, id := range hostIDs {
			if !hosts[id] {
				continue
			}
			reached, out.byHost[id] = true, append(out.byHost[id], used)
			for _, line := range list.Lines {
				out.lines[id] = append(out.lines[id], resource.AllowLine{Line: line, From: resource.AllowFromAssignment})
			}
		}
		if !reached {
			return nil, fmt.Errorf("%w: assignment %s matches none of these hosts", domain.ErrInvalidInput, assignment.Name)
		}
		out.assignments = append(out.assignments, used)
		for _, user := range list.UsersWithUnknownGroups {
			if !slices.Contains(out.usersWithUnknownGroups, user) {
				out.usersWithUnknownGroups = append(out.usersWithUnknownGroups, user)
			}
		}
	}
	if len(refs) == 0 {
		return out, nil
	}
	for _, id := range hostIDs {
		if len(out.byHost[id]) == 0 {
			return nil, fmt.Errorf("%w: none of these assignments matches host %s", domain.ErrInvalidInput, s.hostName(ctx, principal, id))
		}
	}
	return out, nil
}

func (s *HostPrepareService) hostName(ctx context.Context, principal domain.Principal, id resource.ID) string {
	host, err := s.builder.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return string(id)
	}
	return host.Metadata.Name
}

// assignmentNeeds returns what the Hosts of an assignment must allow, and which
// Hosts it matches now.
func (s *HostPrepareService) assignmentNeeds(ctx context.Context, principal domain.Principal, assignment *resource.ConfigAssignment) (resource.ConfigAllowList, map[resource.ID]bool, error) {
	parsed, err := s.reader.parsedRevision(ctx, principal.WorkspaceID, assignment)
	if err != nil {
		return resource.ConfigAllowList{}, nil, err
	}
	list, err := parsed.AllowList()
	if err != nil {
		return resource.ConfigAllowList{}, nil, errors.New("read stored configuration revision")
	}
	set, err := s.targets.resolveTargetsFor(ctx, principal, assignment.Targets)
	if err != nil {
		return resource.ConfigAllowList{}, nil, err
	}
	hosts := make(map[resource.ID]bool, len(set.Matched))
	for i := range set.Matched {
		hosts[set.Matched[i].Metadata.ID] = true
	}
	return list, hosts, nil
}

// neededLines returns, for each Host, every line an assignment that matches it
// needs. An assignment that cannot be read refuses the request: a line must not
// go because of a mistake here.
func (s *HostPrepareService) neededLines(ctx context.Context, principal domain.Principal, hostIDs []resource.ID) (map[resource.ID]map[string]bool, error) {
	const page = 100
	needed := map[resource.ID]map[string]bool{}
	for _, id := range hostIDs {
		needed[id] = map[string]bool{}
	}
	after := resource.ID("")
	for {
		assignments, err := s.configurations.ListConfigAssignments(ctx, principal.WorkspaceID, after, page)
		if err != nil {
			return nil, err
		}
		for i := range assignments {
			list, hosts, err := s.assignmentNeeds(ctx, principal, &assignments[i])
			if err != nil {
				return nil, fmt.Errorf("read what assignment %s needs: %w", assignments[i].Name, err)
			}
			for _, id := range hostIDs {
				for _, line := range list.Lines {
					if hosts[id] {
						needed[id][line] = true
					}
				}
			}
		}
		if len(assignments) < page {
			return needed, nil
		}
		after = assignments[len(assignments)-1].ID
	}
}

// hostTargets captures the Hosts and the login of each one's own Access Profile.
// The approver sees the login, and the Host is refused when it is another one by
// then.
func (s *HostPrepareService) hostTargets(ctx context.Context, principal domain.Principal, hostIDs []resource.ID) ([]resource.OperationTargetSpec,
	map[resource.ID]resource.PrepareLogin, error) {
	definition, err := resource.TaskSpec{Name: resource.TaskExecutorPrepare}.Definition()
	if err != nil {
		return nil, nil, err
	}
	targets, err := s.builder.operationTargetsFor(ctx, principal, hostIDs, definition.Connectors...)
	if err != nil {
		return nil, nil, err
	}
	logins := make(map[resource.ID]resource.PrepareLogin, len(targets))
	for _, target := range targets {
		revision, err := s.builder.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, target.AccessProfileID, target.AccessProfileRevision)
		if err != nil {
			return nil, nil, err
		}
		logins[target.HostID] = resource.PrepareLogin{User: revision.Spec.Username, Profile: revision.ProfileID, Revision: revision.Revision}
	}
	return targets, logins, nil
}

// sudoAccess names the entry with sudo to whoever approves.
func (s *HostPrepareService) sudoAccess(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.PrepareAccess, error) {
	profile, err := s.builder.profiles.GetAccessProfile(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	revision, err := s.builder.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return nil, err
	}
	return &resource.PrepareAccess{Name: profile.Name, User: revision.Spec.Username, Revision: revision.Revision}, nil
}

// newPreparation builds the Operation, held for a decision, without storing it.
func (s *HostPrepareService) newPreparation(ctx context.Context, principal domain.Principal, targets []resource.OperationTargetSpec, input resource.PrepareInput, reason string) (*resource.Operation, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("encode the preparation: %w", err)
	}
	task, err := resource.TaskSpec{Name: resource.TaskExecutorPrepare, Input: raw}.Normalized()
	if err != nil {
		return nil, err
	}
	if err := s.builder.elevateTargets(ctx, principal.WorkspaceID, task, targets); err != nil {
		return nil, err
	}
	if targets[0].AccessProfileRevision != input.Access.Revision {
		return nil, resource.ErrConflict // changed since it was read above
	}
	operation, err := resource.NewOperation(principal.WorkspaceID, actorOf(principal),
		resource.OperationSpec{Targets: targets, Task: task, Reason: strings.TrimSpace(reason)}, s.rules.now())
	if err != nil {
		return nil, err
	}
	ttl := s.rules.approval.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	return operation, operation.RequireApproval(s.rules.now().Add(ttl))
}
