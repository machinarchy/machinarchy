package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// configNamed finds the configuration that an assignment brings: one of this
// file, or one that is there already. Nil after a mistake.
func (r *importRun) configNamed(assignment importfile.Assignment) (*importedConfig, error) {
	name := assignment.Config
	if found := r.configs[name]; found != nil || name == "" {
		return found, nil
	}
	if slices.ContainsFunc(r.file.Configs, func(config importfile.Config) bool { return config.Name == name }) {
		return nil, nil // its own line says why it is not there
	}
	configuration, err := r.reader.configurations.GetConfiguration(r.ctx, r.principal.WorkspaceID, name)
	if err == nil && configuration.Name == name {
		return &importedConfig{id: configuration.ID, latest: configuration.LatestRevision}, nil
	}
	if err != nil && !errors.Is(err, resource.ErrConfigurationNotFound) {
		return nil, err
	}
	var names []string
	for _, config := range r.file.Configs {
		names = append(names, config.Name)
	}
	if !r.principal.Scoped() { // such a token does not learn which there are
		page, err := r.reader.configurations.ListConfigurations(r.ctx, r.principal.WorkspaceID, "", resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		for _, there := range page {
			names = append(names, there.Name)
		}
	}
	r.wrong(assignment.Place, "config", "there is no configuration %q%s", name, r.didYouMean(name, names))
	return nil, nil
}

func (r *importRun) saveAssignments() error {
	for _, assignment := range r.file.Assignments {
		if err := r.saveAssignment(assignment); err != nil {
			return err
		}
	}
	return nil
}

func (r *importRun) saveAssignment(assignment importfile.Assignment) error {
	at := assignment.Place
	environment := r.env(at, assignment.Env)
	config, err := r.configNamed(assignment)
	if err != nil {
		return err
	}
	current, err := r.reader.configurations.GetConfigAssignment(r.ctx, r.principal.WorkspaceID, assignment.Name)
	if errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		current, err = nil, nil
	}
	if err != nil || environment == nil || config == nil || assignment.MaxTargets == 0 ||
		(!assignment.Targets.All && len(assignment.Targets.Names)+len(assignment.Targets.Terms) == 0) {
		return err // what is missing is said already
	}

	var spec resource.ConfigAssignmentSpec
	var taken []string
	if current != nil {
		var ok bool
		taken, ok, err = r.assignmentBelongs(at, environment, current)
		if err != nil || !ok {
			return err
		}
		spec = current.ConfigAssignmentSpec
		spec.ConfirmEnvironment = slices.Clone(spec.ConfirmEnvironment)
	}
	_, inFile := r.configs[assignment.Config]
	switch {
	case assignment.Revision > 0:
		spec.Revision = assignment.Revision
	case inFile || current == nil || current.ConfigurationID != config.id:
		spec.Revision = config.latest
	}
	spec.ConfigurationID = config.id
	rule := importfile.Rule(environment.Name, assignment.Targets, assignment.Except)
	if current != nil {
		same, err := r.sameRule(environment, assignment, current.Targets)
		if err != nil {
			return err
		}
		if same {
			rule = current.Targets
		}
	}
	spec.Targets, spec.MaxTargets = rule, assignment.MaxTargets
	if at.Has("mode") {
		spec.Mode = assignment.Mode
	}
	if at.Has("maxBatchSize") {
		spec.MaxBatchSize = assignment.MaxBatchSize
	}
	if at.Has("localConvergence") {
		if spec.LocalConvergence = assignment.LocalConvergence; !spec.LocalConvergence {
			spec.LocalIntervalSeconds, spec.LocalWindowSeconds = 0, 0
		}
	}
	if at.Has("localIntervalSeconds") {
		spec.LocalIntervalSeconds = assignment.LocalIntervalSeconds
	}
	if at.Has("localWindowSeconds") {
		spec.LocalWindowSeconds = assignment.LocalWindowSeconds
	}
	if err := spec.Validate(); err != nil {
		return r.refuse(at, "", err)
	}

	line := ImportLine{Kind: ImportAssignment, Name: assignment.Name, Env: environment.Name}
	if current != nil {
		line.base = fmt.Sprint(current.ID, current.ResourceVersion)
		line.What = assignmentChanges(current.ConfigAssignmentSpec, spec, assignment)
		if len(line.What) == 0 {
			r.rules = append(r.rules, importedRule{name: assignment.Name, rule: spec.Targets, mode: spec.Mode, spec: spec})
			r.unchanged(line, taken)
			return nil
		}
		line.What = append(line.What, taken...)
	}
	return r.storeAssignment(assignment, environment, current, spec, line)
}

// assignmentBelongs is belongs for an assignment that is there.
func (r *importRun) assignmentBelongs(at importfile.Place, environment *domain.Environment, current *resource.ConfigAssignment) (taken []string, ok bool, err error) {
	if seen, err := r.seesAssignment(current); err != nil {
		return nil, false, err
	} else if !seen {
		r.wrong(at, "name", "this name is taken; use another")
		return nil, false, nil
	}
	return r.belongs(at, ImportAssignment, string(current.ID), nil,
		r.principal.AllowsIn(domain.PermissionInventoryWrite, environment.ID) && r.principal.AllowsIn(domain.PermissionRunsExecute, environment.ID))
}

// seesAssignment reports whether the principal may hear how an assignment is now.
// A token limited to some environments may when it stands in one of them.
func (r *importRun) seesAssignment(current *resource.ConfigAssignment) (bool, error) {
	if !r.principal.Scoped() {
		return true, nil
	}
	environment, err := r.ruleEnvironment(r.ctx, r.principal, r.envs, current.Targets)
	return environment != nil, err
}

// assignmentChanges says in a few words what differs.
func assignmentChanges(before, after resource.ConfigAssignmentSpec, assignment importfile.Assignment) []string {
	var what []string
	if before.ConfigurationID != after.ConfigurationID {
		what = append(what, fmt.Sprintf("config %s, version %d", assignment.Config, after.Revision))
	} else if before.Revision != after.Revision {
		what = append(what, fmt.Sprintf("version %d instead of %d", after.Revision, before.Revision))
	}
	if !reflect.DeepEqual(before.Targets, after.Targets) {
		what = append(what, "targets "+after.Targets.Selector)
	}
	for _, field := range []struct {
		name          string
		before, after any
	}{{"mode", before.Mode, after.Mode}, {"maxTargets", before.MaxTargets, after.MaxTargets}, {"maxBatchSize", before.MaxBatchSize, after.MaxBatchSize},
		{"localConvergence", before.LocalConvergence, after.LocalConvergence}, {"localIntervalSeconds", before.LocalIntervalSeconds, after.LocalIntervalSeconds},
		{"localWindowSeconds", before.LocalWindowSeconds, after.LocalWindowSeconds}} {
		if field.before != field.after {
			what = append(what, fmt.Sprintf("%s %v instead of %v", field.name, field.after, field.before))
		}
	}
	return what
}

func (r *importRun) storeAssignment(assignment importfile.Assignment, environment *domain.Environment, current *resource.ConfigAssignment,
	spec resource.ConfigAssignmentSpec, line ImportLine) error {
	at := assignment.Place
	if !r.inEnv(at, environment, domain.PermissionInventoryWrite, domain.PermissionRunsExecute) {
		return nil
	}
	secrets, err := r.reader.hasSecrets(r.ctx, r.principal.WorkspaceID, spec.ConfigurationID, spec.Revision)
	switch {
	case errors.Is(err, resource.ErrConfigurationRevisionNotFound):
		r.wrong(at, "revision", "the configuration %q has no version %d", assignment.Config, spec.Revision)
		return nil
	case err != nil:
		return err
	case secrets:
		r.wrong(at, "config", "this configuration names a secret, so its assignment cannot come from a file: an owner accepts the exact hosts with  machinarchy assignments create")
		return nil
	}
	set, err := r.targets.resolveTargets(r.ctx, r.principal.WorkspaceID, spec.Targets)
	if err != nil {
		if !errors.Is(err, domain.ErrInvalidInput) && !errors.Is(err, resource.ErrInvalidResource) {
			return err
		}
		return r.refuse(at, "targets", err)
	}
	if len(set.Matched) > spec.MaxTargets {
		r.wrong(at, "maxTargets", "%d servers match, and maxTargets allows %d", len(set.Matched), spec.MaxTargets)
		return nil
	}
	if environment.Protected && !slices.Contains(spec.ConfirmEnvironment, environment.Name) {
		// Whether the name was given is judged once, for the whole import.
		spec.ConfirmEnvironment = append(spec.ConfirmEnvironment, environment.Name)
	}
	spec.WaitForHosts = true
	if current == nil {
		var created *resource.ConfigAssignment
		if created, err = r.assignments.CreateConfigAssignment(r.ctx, r.principal, assignment.Name, spec, ""); err == nil {
			r.join(ImportAssignment, string(created.ID), nil)
		}
		line.Action, line.What = ImportNew, []string{fmt.Sprintf("%s version %d", assignment.Config, spec.Revision)}
	} else {
		_, err = r.assignments.UpdateConfigAssignment(r.ctx, r.principal, current.ID, current.ResourceVersion, spec, "")
		line.Action = ImportChanged
	}
	var environmentRole *domain.EnvironmentRoleError
	switch {
	case errors.As(err, &environmentRole) && r.principal.Scoped():
		r.wrong(at, "", "you may not change this assignment: it also reaches other environments")
		return nil
	case errors.As(err, &environmentRole):
		r.wrong(at, "", "you may not change this assignment: it also reaches %s", strings.Join(environmentRole.Names, ", "))
		return nil
	case errors.Is(err, domain.ErrPermissionDenied):
		r.wrong(at, "", "you may not change this assignment: somebody else saved it, and no host matches it now")
		return nil
	case errors.Is(err, domain.ErrInvalidInput), errors.Is(err, resource.ErrInvalidResource):
		return r.refuse(at, "", err)
	case err != nil:
		return err
	}
	if len(set.Matched) == 0 {
		line.What = append(line.What, "no server matches yet")
	}
	r.rules = append(r.rules, importedRule{name: assignment.Name, rule: spec.Targets, mode: spec.Mode, spec: spec, changed: true, waiting: len(set.Matched) == 0})
	r.line(line)
	return nil
}

// sameRule reports whether the stored rule says the same as the file. A rule
// that was made with `--on web-01` names its hosts in another way than one from
// a file, and nothing would change by writing it again.
func (r *importRun) sameRule(environment *domain.Environment, assignment importfile.Assignment, stored domain.TargetRule) (bool, error) {
	env, targets, except, ok, err := r.readRule(stored)
	if err != nil || !ok || !strings.EqualFold(env, environment.Name) {
		return false, err
	}
	fold := func(names []string) []string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = strings.ToLower(name)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	want := assignment.Targets
	return targets.All == want.All && slices.Equal(fold(targets.Names), fold(want.Names)) &&
		slices.Equal(targets.Terms, want.Terms) && slices.Equal(fold(except), fold(assignment.Except)), nil
}

// readRule is ruleWords for this file.
func (r *importRun) readRule(rule domain.TargetRule) (env string, targets importfile.Targets, except []string, ok bool, err error) {
	return r.ruleWords(r.ctx, r.principal, r.envs, rule)
}

// ruleEnvironment is the one environment that a stored rule stands in, as far as
// the principal sees it; nil for any other rule.
func (s *ImportService) ruleEnvironment(ctx context.Context, principal domain.Principal, envs map[string]*domain.Environment, rule domain.TargetRule) (*domain.Environment, error) {
	name, _, _, ok, err := s.ruleWords(ctx, principal, envs, rule)
	if err != nil || !ok {
		return nil, err
	}
	return envs[strings.ToLower(name)], nil
}

// ruleWords turns a stored rule into the words of a file. ok is false for one
// that a file cannot say, such as a rule with groups or for several
// environments.
func (s *ImportService) ruleWords(ctx context.Context, principal domain.Principal, envs map[string]*domain.Environment, rule domain.TargetRule) (env string, targets importfile.Targets, except []string, ok bool, err error) {
	if rule.All || len(rule.Groups) > 0 {
		return "", targets, nil, false, nil
	}
	if len(rule.Include) > 0 {
		if rule.Selector != "" {
			return "", targets, nil, false, nil
		}
		return s.ruleHosts(ctx, principal, envs, rule)
	}
	env, targets, except, ok = importfile.ReadRule(rule)
	if !ok || len(rule.Exclude) == 0 {
		return env, targets, except, ok, nil
	}
	names, ok, err := s.namesOf(ctx, principal, rule.Exclude)
	return env, targets, append(except, names...), ok, err
}

// ruleHosts reads a rule that names its hosts one by one. They must be in one
// environment.
func (s *ImportService) ruleHosts(ctx context.Context, principal domain.Principal, envs map[string]*domain.Environment, rule domain.TargetRule) (env string, targets importfile.Targets, except []string, ok bool, err error) {
	set, err := s.targets.resolveTargetsFor(ctx, principal, domain.TargetRule{Include: rule.Include})
	if err != nil || len(set.UnknownIncludes) > 0 || len(set.Matched) == 0 {
		return "", targets, nil, false, err
	}
	first := set.Matched[0].Metadata.EnvironmentID
	for i := range set.Matched {
		if set.Matched[i].Metadata.EnvironmentID != first {
			return "", targets, nil, false, nil
		}
		targets.Names = append(targets.Names, set.Matched[i].Metadata.Name)
	}
	for _, environment := range envs {
		if environment.ID == first {
			env = environment.Name
		}
	}
	if len(rule.Exclude) > 0 {
		if except, ok, err = s.namesOf(ctx, principal, rule.Exclude); err != nil || !ok {
			return "", targets, nil, false, err
		}
	}
	return env, targets, except, env != "", nil
}

// namesOf gives the names of hosts that a rule lists by ID or name.
func (s *ImportService) namesOf(ctx context.Context, principal domain.Principal, entries []string) ([]string, bool, error) {
	set, err := s.targets.resolveTargetsFor(ctx, principal, domain.TargetRule{Include: entries})
	if err != nil || len(set.UnknownIncludes) > 0 {
		return nil, false, err
	}
	names := make([]string, len(set.Matched))
	for i := range set.Matched {
		names[i] = set.Matched[i].Metadata.Name
	}
	return names, true, nil
}
