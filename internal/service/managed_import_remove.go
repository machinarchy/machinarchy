package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// What a removal does with a thing of the import.
const (
	RemovalGoes  = "goes"
	RemovalStays = "stays"
)

// ImportRemovalRequest asks for the list of a removal, or for the removal.
type ImportRemovalRequest struct {
	// ValidateOnly makes the list and removes nothing.
	ValidateOnly bool
	// ConfirmEnvironment names the protected environments that may be changed.
	ConfirmEnvironment []string
	// ExpectHash is the hash of the list that was looked at. A removal needs it.
	ExpectHash string
}

// ImportRemovalLine is one thing that belongs to the import.
type ImportRemovalLine struct {
	Action string `json:"action" enums:"goes,stays"`
	Kind   string `json:"kind" enums:"env,host,template,config,assignment"`
	Name   string `json:"name"`
	// Env is the environment of a host or an assignment.
	Env string `json:"env,omitempty"`
	// Why says why a thing stays.
	Why string `json:"why,omitempty"`
	// base is the state that the line was made from.
	base string
}

// ImportRemoval is the list of a removal.
type ImportRemoval struct {
	Name         string              `json:"name"`
	ValidateOnly bool                `json:"validateOnly"`
	Lines        []ImportRemovalLine `json:"lines"`
	// ConfirmEnvironment names the protected environments that things go from:
	// the removal needs all of them.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	// Hash stands for the list and for the state that it was made from.
	Hash string `json:"hash"`
}

// ImportRemovalChangedError refuses a removal because something changed since
// the list was made. Nothing was removed. List is how it is now.
type ImportRemovalChangedError struct{ List *ImportRemoval }

func (e *ImportRemovalChangedError) Error() string {
	return "something changed since the list was made, so nothing was removed; look at the new list"
}

// Unwrap marks the refusal as a conflict.
func (e *ImportRemovalChangedError) Unwrap() error { return resource.ErrConflict }

// ImportRunningError refuses a removal because of runs that have not ended.
type ImportRunningError struct{ Hosts []string }

func (e *ImportRunningError) Error() string {
	return "a run on " + strings.Join(e.Hosts, ", ") + " has not ended; wait for it or cancel it. Nothing was removed"
}

// Remove takes a whole import back (ADR-128 §6): what it brought goes, what was
// there before it and what something else uses stays, and the import itself is
// gone. All of it or nothing. It needs the right to delete each thing. No
// server is reached.
func (s *ImportService) Remove(ctx context.Context, principal domain.Principal, ref string, request ImportRemovalRequest) (*ImportRemoval, error) {
	if err := errors.Join(authorizeHostWrite(principal), s.mayRead(principal), notLimited(principal)); err != nil {
		return nil, err
	}
	if s.inOneStep == nil || s.reader.configurations == nil {
		return nil, errNoImports
	}
	if !request.ValidateOnly && request.ExpectHash == "" {
		return nil, errImportNeedsAList
	}
	result, err := s.runRemoval(ctx, principal, ref, request)
	if request.ValidateOnly || !removalChanged(err) {
		return result, err
	}
	// Somebody was faster. The new list says what there is now.
	request.ValidateOnly = true
	if result, err = s.runRemoval(ctx, principal, ref, request); err != nil {
		return nil, err
	}
	result.ValidateOnly = false
	return nil, &ImportRemovalChangedError{List: result}
}

func removalChanged(err error) bool {
	return gone(err) || errors.Is(err, resource.ErrConflict) || errors.Is(err, resource.ErrConfigurationInUse) ||
		errors.Is(err, domain.ErrEnvironmentInUse) || errors.Is(err, domain.ErrEnvironmentNotFound)
}

func (s *ImportService) runRemoval(ctx context.Context, principal domain.Principal, ref string, request ImportRemovalRequest) (*ImportRemoval, error) {
	named, err := s.getImport(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	var result *ImportRemoval
	err = s.inOneStep(ctx, "import removal", func(ctx context.Context) error {
		run := &importRemoval{ImportService: s, principal: principal, result: &ImportRemoval{Name: named.Name, ValidateOnly: request.ValidateOnly, Lines: []ImportRemovalLine{}}}
		// It holds the import until the transaction ends. One that is gone
		// meanwhile is made anew by it, and undone with the transaction.
		if run.imported, err = s.imports.LockImport(ctx, principal.WorkspaceID, named.Name); err != nil {
			return err
		}
		if run.imported.ID != named.ID {
			return resource.ErrImportNotFound
		}
		if err := run.all(domain.WithAuditImport(ctx, run.imported.Name, run.imported.Latest.Number)); err != nil {
			return err
		}
		result = run.result
		if request.ValidateOnly {
			return errOnlyLooked
		}
		if result.Hash != request.ExpectHash {
			return resource.ErrConflict
		}
		if missing := without(result.ConfirmEnvironment, request.ConfirmEnvironment); len(missing) > 0 {
			return &domain.ProtectedEnvironmentError{Names: missing}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errOnlyLooked) {
		return nil, err
	}
	return result, nil
}

// importRemoval is one import on its way out, inside the transaction. As for an
// import, the list is made by doing the work.
type importRemoval struct {
	*ImportService
	principal domain.Principal
	imported  *resource.Import
	result    *ImportRemoval
	envs      map[string]*domain.Environment
	// things are those that the import brought and that are still there.
	things  map[string][]string // IDs by kind
	running []string            // hosts with a run that has not ended
}

func (r *importRemoval) all(ctx context.Context) error {
	var err error
	if r.envs, err = r.environmentsByName(ctx, r.principal); err != nil {
		return err
	}
	// The services ask for the names of protected environments themselves. Here
	// all of them are asked for together, once the list is known.
	var every []string
	for _, environment := range r.envs {
		every = append(every, environment.Name)
	}
	ctx = domain.WithConfirmedEnvironments(ctx, every)
	if err := r.sort(ctx); err != nil {
		return err
	}
	// What uses something goes before what it uses.
	for _, step := range []func(context.Context) error{r.assignmentsGo, r.configsGo, r.templatesGo, r.hostsGo, r.envsGo} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	if len(r.running) > 0 {
		slices.Sort(r.running)
		return &ImportRunningError{Hosts: r.running}
	}
	slices.SortFunc(r.result.Lines, func(a, b ImportRemovalLine) int {
		return compareImportLines(ImportLine{Kind: a.Kind, Name: a.Name, Env: a.Env}, ImportLine{Kind: b.Kind, Name: b.Name, Env: b.Env})
	})
	slices.Sort(r.result.ConfirmEnvironment)
	r.result.Hash = r.digest()
	stayed := 0
	for _, line := range r.result.Lines {
		if line.Action == RemovalStays {
			stayed++
		}
	}
	return r.imports.RemoveImport(ctx, r.imported, len(r.result.Lines)-stayed, stayed)
}

// sort lists what was there before the import, and keeps the rest to go.
func (r *importRemoval) sort(ctx context.Context) error {
	things, err := r.imports.ListImportThings(ctx, r.principal.WorkspaceID, r.imported.ID)
	if err != nil {
		return err
	}
	r.things = map[string][]string{}
	for _, thing := range things {
		now, err := r.findThing(ctx, r.principal, r.envs, thingKey{thing.Kind, thing.ID})
		switch {
		case err != nil:
			return err
		case now == nil: // deleted by hand
		case thing.Existed:
			r.line(ImportRemovalLine{Kind: thing.Kind, Name: now.name, Why: "it was there before the import", base: thing.ID}, now.environment)
		default:
			r.things[thing.Kind] = append(r.things[thing.Kind], thing.ID)
		}
	}
	return nil
}

// line adds a thing to the list: it stays when there is a reason, and goes
// otherwise. What goes from a protected environment needs its name.
func (r *importRemoval) line(line ImportRemovalLine, environmentID int) {
	line.Action = RemovalGoes
	if line.Why != "" {
		line.Action = RemovalStays
	}
	for _, environment := range r.envs {
		if environmentID == 0 || environment.ID != environmentID {
			continue
		}
		if line.Kind != ImportEnv {
			line.Env = environment.Name
		}
		if line.Action == RemovalGoes && environment.Protected && !slices.Contains(r.result.ConfirmEnvironment, environment.Name) {
			r.result.ConfirmEnvironment = append(r.result.ConfirmEnvironment, environment.Name)
		}
	}
	r.result.Lines = append(r.result.Lines, line)
}

func (r *importRemoval) assignmentsGo(ctx context.Context) error {
	if len(r.things[ImportAssignment]) == 0 {
		return nil
	}
	steps, err := r.workflowSteps(ctx)
	if err != nil {
		return err
	}
	for _, id := range r.things[ImportAssignment] {
		assignment, err := r.reader.configurations.GetConfigAssignment(ctx, r.principal.WorkspaceID, id)
		if err != nil {
			return err
		}
		now, err := r.findThing(ctx, r.principal, r.envs, thingKey{ImportAssignment, id})
		if err != nil {
			return err
		}
		line := ImportRemovalLine{Kind: ImportAssignment, Name: assignment.Name, base: fmt.Sprint(id, " ", assignment.ResourceVersion)}
		for _, step := range steps {
			if step.Assignment == id || strings.EqualFold(step.Assignment, assignment.Name) {
				line.Why = fmt.Sprintf("the workflow %s uses it", step.workflow)
				break
			}
		}
		if line.Why == "" {
			if err := r.assignments.DeleteConfigAssignment(ctx, r.principal, assignment.ID, assignment.ResourceVersion); err != nil {
				return err
			}
		}
		if now == nil {
			return resource.ErrConflict
		}
		r.line(line, now.environment)
	}
	return nil
}

func (r *importRemoval) configsGo(ctx context.Context) error {
	if len(r.things[ImportConfig]) == 0 {
		return nil
	}
	usedBy := map[resource.ID]string{}
	if err := r.eachAssignment(ctx, func(assignment *resource.ConfigAssignment) {
		usedBy[assignment.ConfigurationID] = assignment.Name
	}); err != nil {
		return err
	}
	for _, id := range r.things[ImportConfig] {
		configuration, err := r.reader.configurations.GetConfiguration(ctx, r.principal.WorkspaceID, id)
		if err != nil {
			return err
		}
		line := ImportRemovalLine{Kind: ImportConfig, Name: configuration.Name, base: fmt.Sprint(id, " ", configuration.LatestRevision)}
		if name := usedBy[configuration.ID]; name != "" {
			line.Why = fmt.Sprintf("the assignment %s uses it", name)
		} else if err := r.secrets.DeleteConfiguration(ctx, r.principal, configuration.ID, configuration.LatestRevision); err != nil {
			return err
		}
		r.line(line, 0)
	}
	return nil
}

// templatesGo removes the templates. Nothing uses one: a run and a schedule
// keep the command that it built.
func (r *importRemoval) templatesGo(ctx context.Context) error {
	for _, id := range r.things[ImportTemplate] {
		if !r.principal.Role.Allows(domain.PermissionRunsExecute) {
			return domain.ErrPermissionDenied
		}
		template, err := r.templates.GetRunTemplate(ctx, r.principal.WorkspaceID, id)
		if err != nil {
			return err
		}
		if err := r.templates.DeleteRunTemplate(ctx, r.principal.WorkspaceID, template.ID); err != nil {
			return err
		}
		r.line(ImportRemovalLine{Kind: ImportTemplate, Name: template.Name, base: fmt.Sprint(id, " ", template.LatestRevision)}, 0)
	}
	return nil
}

func (r *importRemoval) hostsGo(ctx context.Context) error {
	if len(r.things[ImportHost]) == 0 {
		return nil
	}
	var hosts []*resource.Host
	for _, id := range r.things[ImportHost] {
		host, err := r.host.hosts.GetHost(ctx, r.principal.WorkspaceID, resource.ID(id))
		if err != nil {
			return err
		}
		hosts = append(hosts, host)
	}
	why, err := r.usedHosts(ctx, hosts)
	if err != nil {
		return err
	}
	for _, host := range hosts {
		id := host.Metadata.ID
		if why[id] == "" {
			switch err := r.host.DeleteHost(ctx, r.principal, id, host.Metadata.Revision); {
			case errors.Is(err, resource.ErrHostHasRuns):
				r.running = append(r.running, host.Metadata.Name)
			case err != nil:
				return err
			}
		}
		r.line(ImportRemovalLine{Kind: ImportHost, Name: host.Metadata.Name, Why: why[id], base: fmt.Sprint(id, " ", host.Metadata.Revision)}, host.Metadata.EnvironmentID)
	}
	return nil
}

// usedHosts says why hosts stay: something names them, or a host that stays
// depends on them. A rule that only matches a host does not hold it.
func (r *importRemoval) usedHosts(ctx context.Context, hosts []*resource.Host) (map[resource.ID]string, error) {
	why, names := map[resource.ID]string{}, map[resource.ID]string{}
	for _, host := range hosts {
		names[host.Metadata.ID] = host.Metadata.Name
	}
	if err := r.eachRule(ctx, func(user string, rule domain.TargetRule, ids []resource.ID) {
		for id, name := range names {
			if why[id] == "" && (slices.Contains(ids, id) || slices.ContainsFunc(slices.Concat(rule.Include, rule.Exclude), func(entry string) bool {
				entry = strings.TrimSpace(entry)
				return entry == string(id) || strings.EqualFold(entry, name)
			})) {
				why[id] = user + " names it"
			}
		}
	}); err != nil {
		return nil, err
	}
	needs, err := r.relationships(ctx)
	if err != nil {
		return nil, err
	}
	for again := true; again; {
		again = false
		for _, one := range needs {
			from, to := one.From.HostID, one.To.HostID
			if names[to] == "" || why[to] != "" || (names[from] != "" && why[from] == "") {
				continue // not of this import, or it stays already, or both go
			}
			dependent, err := r.host.hosts.GetHost(ctx, r.principal.WorkspaceID, from)
			if err != nil {
				return nil, err
			}
			why[to], again = fmt.Sprintf("the host %s depends on it", dependent.Metadata.Name), true
		}
	}
	return why, nil
}

func (r *importRemoval) relationships(ctx context.Context) ([]resource.HostRelationship, error) {
	var all []resource.HostRelationship
	for after := resource.ID(""); ; {
		page, err := r.host.relationships.ListHostRelationships(ctx, r.principal.WorkspaceID, "", after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		if all = append(all, page...); len(page) < resource.MaxPageSize {
			return all, nil
		}
		after = page[len(page)-1].ID
	}
}

func (r *importRemoval) envsGo(ctx context.Context) error {
	if len(r.things[ImportEnv]) == 0 {
		return nil
	}
	if !r.principal.Role.Allows(domain.PermissionInventoryWrite) {
		return domain.ErrPermissionDenied
	}
	namedBy := map[int]string{}
	if err := r.eachRule(ctx, func(user string, rule domain.TargetRule, _ []resource.ID) {
		selector, err := rule.ParsedSelector()
		for _, environment := range r.envs {
			if err == nil && namedBy[environment.ID] == "" && selector.Names("environment", environment.Name) {
				namedBy[environment.ID] = user + " names it"
			}
		}
	}); err != nil {
		return err
	}
	for _, key := range r.things[ImportEnv] {
		id := parseEnvironmentID(key)
		environment, err := r.environments.GetEnvironmentByID(ctx, r.principal.WorkspaceID, id)
		if err != nil {
			return err
		}
		use, err := r.environments.EnvironmentUse(ctx, r.principal.WorkspaceID, id)
		if err != nil {
			return err
		}
		line := ImportRemovalLine{Kind: ImportEnv, Name: environment.Name, Why: namedBy[id], base: fmt.Sprint(key, " ", environment.Description, " ", environment.Protected)}
		switch {
		case use.Hosts > 0:
			line.Why = "there are hosts in it"
		case use.Members > 0:
			line.Why = "somebody has a role in it"
		case use.Tokens > 0:
			line.Why = "an API token is limited to it"
		}
		if line.Why == "" {
			if err := r.environments.DeleteEnvironment(ctx, r.principal.WorkspaceID, id); err != nil {
				return err
			}
		}
		r.line(line, id)
	}
	return nil
}

func (r *importRemoval) eachAssignment(ctx context.Context, do func(*resource.ConfigAssignment)) error {
	for after := resource.ID(""); ; {
		page, err := r.reader.configurations.ListConfigAssignments(ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for i := range page {
			do(&page[i])
			after = page[i].ID
		}
		if len(page) < resource.MaxPageSize {
			return nil
		}
	}
}

// eachRule calls do with every rule that is still there, and with the hosts
// that a schedule lists. user names what holds the rule.
func (r *importRemoval) eachRule(ctx context.Context, do func(user string, rule domain.TargetRule, hosts []resource.ID)) error {
	if err := r.eachAssignment(ctx, func(assignment *resource.ConfigAssignment) {
		do("the assignment "+assignment.Name, assignment.Targets, nil)
	}); err != nil {
		return err
	}
	for after := resource.ID(""); ; {
		page, err := r.schedules.ListSchedules(ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for i := range page {
			after = page[i].ID
			var rule domain.TargetRule
			if page[i].Spec.Targets != nil {
				rule = *page[i].Spec.Targets
			}
			do("the schedule "+page[i].Name, rule, page[i].Spec.HostIDs)
		}
		if len(page) < resource.MaxPageSize {
			break
		}
	}
	for after := resource.ID(""); ; {
		page, err := r.targets.groups.ListHostGroups(ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for _, group := range page {
			after = group.ID
			do("the group "+group.Name, domain.TargetRule{Selector: group.Selector}, nil)
		}
		if len(page) < resource.MaxPageSize {
			break
		}
	}
	steps, err := r.workflowSteps(ctx)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if step.When != nil {
			do("the workflow "+step.workflow, step.When.HostMatches, nil)
		}
	}
	return nil
}

type namedStep struct {
	resource.WorkflowStep
	workflow string
}

// workflowSteps are the steps of the latest version of every workflow.
func (r *importRemoval) workflowSteps(ctx context.Context) ([]namedStep, error) {
	var steps []namedStep
	for after := resource.ID(""); r.workflows != nil; {
		page, err := r.workflows.ListWorkflows(ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		for i := range page {
			after = page[i].ID
			version, err := r.workflows.GetWorkflowVersion(ctx, r.principal.WorkspaceID, page[i].ID, page[i].LatestVersion)
			if err != nil {
				return nil, err
			}
			parsed, err := resource.ParseWorkflowDocument(version.Document)
			if err != nil {
				return nil, fmt.Errorf("read workflow %s: %w", page[i].Name, err)
			}
			for _, stage := range parsed.Document.Stages {
				for _, step := range stage.Steps {
					steps = append(steps, namedStep{step, page[i].Name})
					for _, undo := range step.Compensate {
						steps = append(steps, namedStep{undo, page[i].Name})
					}
				}
			}
		}
		if len(page) < resource.MaxPageSize {
			break
		}
	}
	return steps, nil
}

func (r *importRemoval) digest() string {
	type based struct {
		ImportRemovalLine
		Base string
	}
	lines := make([]based, len(r.result.Lines))
	for i, line := range r.result.Lines {
		lines[i] = based{line, line.base}
	}
	raw, _ := json.Marshal(struct { //nolint:errcheck // strings, numbers and lists only
		Import  resource.ID
		Latest  uint64
		Lines   []based
		Confirm []string
	}{r.imported.ID, r.imported.Latest.Number, lines, r.result.ConfirmEnvironment})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
