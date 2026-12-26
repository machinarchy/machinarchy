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
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ImportService brings a file in (ADR-128). The list is made by doing the
// work: everything is written in one transaction, which is undone when only
// the list was asked for. So the list and the save cannot say different things.
type ImportService struct {
	inOneStep    func(ctx context.Context, what string, run func(context.Context) error) error
	environments domain.EnvironmentStore
	host         *HostService
	targets      *targetResolver
	scope        *inventoryScope
	reader       *configReader
	secrets      *ConfigurationService
	assignments  *ConfigAssignmentService
	templates    resource.RunTemplateRepository
	schedules    scheduleStore
	executors    resource.HostRootExecutorRepository
	// hostKeyPolicy is that of access entries that choose none.
	hostKeyPolicy resource.HostKeyPolicy
}

// ImportRequest is a file with the files that it names.
type ImportRequest struct {
	File  importfile.File
	Files []importfile.File
	// ValidateOnly makes the list and saves nothing.
	ValidateOnly bool
	// ConfirmEnvironment names the protected environments that may be changed.
	ConfirmEnvironment []string
}

// What a line of the list says about a thing.
const (
	ImportNew     = "new"
	ImportChanged = "changed"
	ImportSame    = "same"
)

// The kinds of things in an import.
const (
	ImportEnv        = "env"
	ImportHost       = "host"
	ImportTemplate   = "template"
	ImportConfig     = "config"
	ImportAssignment = "assignment"
)

// ImportLine is one thing of the file.
type ImportLine struct {
	Action string `json:"action" enums:"new,changed,same"`
	Kind   string `json:"kind" enums:"env,host,template,config,assignment"`
	Name   string `json:"name"`
	// Env is the environment of a host or an assignment.
	Env string `json:"env,omitempty"`
	// What says in a few words what is new or changed.
	What []string `json:"what,omitempty"`
	// Changes are the changed lines of a configuration or a template: "-" stood
	// there before, "+" comes in its place.
	Changes []string `json:"changes,omitempty"`
	// ChangesCut says that there are more changed lines than are sent.
	ChangesCut bool `json:"changesCut,omitempty"`
	// base is the state that the line was made from.
	base string
}

// ImportEffect is something that acts by itself after the save: a schedule, or
// an assignment that is enforced. Hosts are those that it reaches now and did
// not before; without any, the assignment itself changed.
type ImportEffect struct {
	Kind  string   `json:"kind" enums:"schedule,assignment"`
	Name  string   `json:"name"`
	Hosts []string `json:"hosts,omitempty"`
}

// ImportTodo is what is left to do by hand.
type ImportTodo struct {
	// Kind is "access" (hosts without an access entry), "trust" (SSH keys to
	// approve), "prepare" (hosts that are not prepared for configurations) or
	// "plan" (assignments whose plan to look at).
	Kind  string   `json:"kind" enums:"access,trust,prepare,plan"`
	Names []string `json:"names"`
}

// ImportResult is the list of an import.
type ImportResult struct {
	Name         string       `json:"name"`
	ValidateOnly bool         `json:"validateOnly"`
	Lines        []ImportLine `json:"lines"`
	// Afterwards acts by itself, LeftToDo does not.
	Afterwards []ImportEffect `json:"afterwards,omitempty"`
	LeftToDo   []ImportTodo   `json:"leftToDo,omitempty"`
	// ConfirmEnvironment names the protected environments that the import
	// touches: saving it needs all of them.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	Notes              []string `json:"notes,omitempty"`
	// Hash stands for the list and for the state that it was made from.
	Hash string `json:"hash"`
}

// ImportRefusedError holds everything that is wrong with a file. Nothing was
// saved.
type ImportRefusedError struct{ Mistakes []importfile.Mistake }

func (e *ImportRefusedError) Error() string {
	if len(e.Mistakes) == 1 {
		return "1 thing to fix. Nothing was saved."
	}
	return fmt.Sprintf("%d things to fix. Nothing was saved.", len(e.Mistakes))
}

// Unwrap marks the refusal as invalid input.
func (e *ImportRefusedError) Unwrap() error { return domain.ErrInvalidInput }

// errOnlyLooked undoes the transaction of a list.
var errOnlyLooked = errors.New("only the list was asked for")

var errNoImports = errors.New("this server cannot import files")

// Import makes the list of a file and, unless ValidateOnly, saves it.
func (s *ImportService) Import(ctx context.Context, principal domain.Principal, request ImportRequest) (*ImportResult, error) {
	if err := authorizeHostWrite(principal); err != nil {
		return nil, err
	}
	if s.inOneStep == nil || s.environments == nil || s.reader.configurations == nil {
		return nil, errNoImports
	}
	file, mistakes := importfile.Parse(request.File, request.Files)
	problems, err := s.secretProblems(ctx, principal, file)
	if err != nil {
		return nil, err
	}
	var result *ImportResult
	// A file that cannot be read whole is still compared as far as it goes, so
	// that the names of the server are looked at too.
	err = s.inOneStep(ctx, "import", func(ctx context.Context) error {
		run := &importRun{ImportService: s, ctx: ctx, principal: principal, file: file, now: time.Now().UTC(), secretProblems: problems,
			mistakes: slices.Clone(mistakes), result: &ImportResult{Name: file.Name, ValidateOnly: request.ValidateOnly, Lines: []ImportLine{}, Notes: file.Notes}}
		if err := run.all(); err != nil {
			return err
		}
		if len(run.mistakes) > 0 {
			return &ImportRefusedError{Mistakes: importfile.Sorted(run.mistakes)}
		}
		result = run.result
		if request.ValidateOnly {
			return errOnlyLooked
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

func without(names, known []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(known, name) })
}

// importRun is one file on its way into the database, inside the transaction.
type importRun struct {
	*ImportService
	ctx       context.Context //nolint:containedctx // that of the transaction, which the run does not outlive
	principal domain.Principal
	file      *importfile.Import
	now       time.Time
	mistakes  []importfile.Mistake
	result    *ImportResult

	envs     map[string]*domain.Environment // by lower-case name, as far as the principal sees them
	profiles []resource.AccessProfile
	configs  map[string]*importedConfig // of this file, by name
	// secretProblems says why a configuration cannot name its secrets. The
	// secrets are not part of the transaction, so this was looked at before it.
	secretProblems map[string]error
	hosts          []importedHost // of this file
	rules          []importedRule // of the assignments of this file
}

type importedConfig struct {
	id      resource.ID
	latest  uint64
	secrets bool
}

// importedHost is a host of the file before and after. before is nil for a new
// one, and the same as after when nothing changed.
type importedHost struct{ before, after *resource.Host }

type importedRule struct {
	name    string
	rule    domain.TargetRule
	mode    string
	changed bool
}

func (r *importRun) wrong(at importfile.Place, field, format string, args ...any) {
	r.mistakes = append(r.mistakes, at.Mistake(field, format, args...))
}

func (r *importRun) line(line ImportLine) { r.result.Lines = append(r.result.Lines, line) }

func (r *importRun) all() error {
	list, err := r.environments.ListEnvironments(r.ctx, r.principal.WorkspaceID)
	if err != nil {
		return err
	}
	r.envs, r.configs = map[string]*domain.Environment{}, map[string]*importedConfig{}
	for _, environment := range list {
		if r.principal.SeesEnvironment(environment.ID) {
			r.envs[strings.ToLower(environment.Name)] = environment
		}
	}
	if r.profiles, err = r.accessProfiles(); err != nil {
		return err
	}
	for _, step := range []func() error{r.saveEnvs, r.saveHosts, r.saveTemplates, r.saveConfigs, r.saveAssignments, r.afterwards, r.leftToDo} {
		if err := step(); err != nil {
			return err
		}
	}
	slices.Sort(r.result.ConfirmEnvironment)
	r.result.Hash = r.result.digest()
	return nil
}

func (r *importRun) accessProfiles() ([]resource.AccessProfile, error) {
	var all []resource.AccessProfile
	after := resource.ID("")
	for {
		page, err := r.host.profiles.ListAccessProfiles(r.ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		if all = append(all, page...); len(page) < resource.MaxPageSize {
			return all, nil
		}
		after = page[len(page)-1].ID
	}
}

// inWorkspace says that a line needs a right in the whole workspace, as its own
// command does.
func (r *importRun) inWorkspace(at importfile.Place, permission domain.Permission) bool {
	if r.principal.Role.Allows(permission) && !r.principal.Scoped() {
		return true
	}
	r.wrong(at, "", "you may not do this: it needs the role operator in the whole workspace, not only in one environment")
	return false
}

// inEnv is the same for one environment, and asks for the name of a protected
// one.
func (r *importRun) inEnv(at importfile.Place, environment *domain.Environment, permissions ...domain.Permission) bool {
	for _, permission := range permissions {
		if !r.principal.AllowsIn(permission, environment.ID) {
			r.wrong(at, "env", "you may not change anything in %s: it needs the role operator there", environment.Name)
			return false
		}
	}
	r.touch(environment)
	return true
}

func (r *importRun) touch(environment *domain.Environment) {
	if environment.Protected && !slices.Contains(r.result.ConfirmEnvironment, environment.Name) {
		r.result.ConfirmEnvironment = append(r.result.ConfirmEnvironment, environment.Name)
	}
}

// env finds the environment that a line names.
func (r *importRun) env(at importfile.Place, name string) *domain.Environment {
	if name == "" {
		return nil // said already
	}
	if environment := r.envs[strings.ToLower(name)]; environment != nil {
		return environment
	}
	if slices.ContainsFunc(r.file.Envs, func(env importfile.Env) bool { return strings.EqualFold(env.Name, name) }) {
		return nil // its own line says why it is not there
	}
	var names []string
	for _, environment := range r.envs {
		names = append(names, environment.Name)
	}
	slices.Sort(names)
	r.wrong(at, "env", "there is no environment %q%s. A new one needs a line under  envs", name, didYouMean(name, names))
	return nil
}

func didYouMean(word string, words []string) string {
	if near := importfile.Nearest(word, words); near != "" {
		return fmt.Sprintf(". Did you mean %q?", near)
	}
	return ""
}

func (r *importRun) saveEnvs() error {
	for _, env := range r.file.Envs {
		if err := r.saveEnv(env); err != nil {
			return err
		}
	}
	return nil
}

func (r *importRun) saveEnv(env importfile.Env) error {
	at, line := env.Place, ImportLine{Kind: ImportEnv, Name: env.Name}
	current := r.envs[strings.ToLower(env.Name)]
	if current == nil {
		if !r.inWorkspace(at, domain.PermissionInventoryWrite) {
			return nil
		}
		created := &domain.Environment{WorkspaceID: r.principal.WorkspaceID, Name: env.Name, Description: strings.TrimSpace(env.Description), Protected: env.Protected}
		if err := r.environments.CreateEnvironment(r.ctx, created); err != nil {
			return err
		}
		if line.Action = ImportNew; env.Protected {
			line.What = append(line.What, "protected")
		}
		r.envs[strings.ToLower(env.Name)] = created
		r.line(line)
		return nil
	}
	change := domain.EnvironmentChange{ID: current.ID, WorkspaceID: current.WorkspaceID, Name: current.Name, Description: current.Description,
		MayUnprotect: r.principal.Role.Allows(domain.PermissionEnvironmentsUnprotect)}
	line.Name = current.Name
	if description := strings.TrimSpace(env.Description); at.Has("description") && description != current.Description {
		change.Description = description
		line.What = append(line.What, "description")
	}
	if at.Has("protected") && env.Protected != current.Protected {
		change.Protected = &env.Protected
		line.What = append(line.What, map[bool]string{true: "protected", false: "no longer protected"}[env.Protected])
	}
	if len(line.What) == 0 {
		line.Action = ImportSame
		r.line(line)
		return nil
	}
	if !r.inWorkspace(at, domain.PermissionInventoryWrite) {
		return nil
	}
	if change.Protected != nil && !*change.Protected && !change.MayUnprotect {
		r.wrong(at, "protected", "only an owner can take the protection away")
		return nil
	}
	r.touch(current)
	updated, err := r.environments.UpdateEnvironment(r.ctx, change)
	if err != nil {
		return err
	}
	line.Action, line.base = ImportChanged, fmt.Sprint(current.Description, current.Protected)
	r.envs[strings.ToLower(env.Name)] = updated
	r.line(line)
	return nil
}

func (r *importRun) saveTemplates() error {
	for _, template := range r.file.Templates {
		if err := r.saveTemplate(template); err != nil {
			return err
		}
	}
	return nil
}

func (r *importRun) saveTemplate(template importfile.Template) error {
	line := ImportLine{Kind: ImportTemplate, Name: template.Name}
	current, err := r.templates.GetRunTemplate(r.ctx, r.principal.WorkspaceID, template.Name)
	switch {
	case errors.Is(err, resource.ErrRunTemplateNotFound):
		current = nil
	case err != nil:
		return err
	}
	if template.Spec.TimeoutSeconds == 0 {
		return nil // it was not read whole, which is said already
	}
	if current == nil {
		if !r.inWorkspace(template.Place, domain.PermissionRunsExecute) {
			return nil
		}
		created, first, err := resource.NewRunTemplate(r.principal.WorkspaceID, template.Name, template.Spec, r.principal.UserID, r.now)
		if err != nil {
			return r.refuse(template.Place, "", err)
		}
		if err := r.templates.CreateRunTemplate(r.ctx, created, first); err != nil {
			return err
		}
		line.Action, line.What = ImportNew, []string{"runs " + template.Spec.Program}
		r.line(line)
		return nil
	}
	latest, err := r.templates.GetRunTemplateRevision(r.ctx, r.principal.WorkspaceID, current.ID, current.LatestRevision)
	if err != nil {
		return err
	}
	before, err := valueLines(latest.Spec)
	if err != nil {
		return err
	}
	after, err := valueLines(template.Spec)
	if err != nil {
		return err
	}
	if slices.Equal(before, after) {
		line.Action = ImportSame
		r.line(line)
		return nil
	}
	if !r.inWorkspace(template.Place, domain.PermissionRunsExecute) {
		return nil
	}
	next, err := resource.NewRunTemplateRevision(r.principal.WorkspaceID, current.ID, current.LatestRevision+1, template.Spec, r.principal.UserID, r.now)
	if err != nil {
		return r.refuse(template.Place, "", err)
	}
	if err := r.templates.PublishRunTemplateRevision(r.ctx, next); err != nil {
		return err
	}
	line.Action, line.base = ImportChanged, fmt.Sprint(current.LatestRevision)
	line.What = []string{fmt.Sprintf("version %d", next.Number)}
	if readsConfigTexts(r.principal) {
		line.Changes, line.ChangesCut = changedLines(before, after)
	}
	r.line(line)
	return nil
}

func (r *importRun) saveConfigs() error {
	for _, config := range r.file.Configs {
		if err := r.saveConfig(config); err != nil {
			return err
		}
	}
	return nil
}

func (r *importRun) saveConfig(config importfile.Config) error {
	if config.Parsed == nil {
		return nil // its mistakes are said already
	}
	line := ImportLine{Kind: ImportConfig, Name: config.Name}
	current, err := r.reader.configurations.GetConfiguration(r.ctx, r.principal.WorkspaceID, config.Name)
	switch {
	case errors.Is(err, resource.ErrConfigurationNotFound):
		current = nil
	case err != nil:
		return err
	}
	imported := &importedConfig{secrets: len(config.Parsed.SecretRefs) > 0}
	if current == nil {
		if !r.mayPublish(config) {
			return nil
		}
		created, first, err := resource.NewConfiguration(r.principal.WorkspaceID, config.Name, config.Parsed, r.principal.UserID, r.now)
		if err != nil {
			return r.refuse(config.Place, "", err)
		}
		if err := r.reader.configurations.CreateConfiguration(r.ctx, created, first); err != nil {
			return err
		}
		imported.id, imported.latest = created.ID, 1
		r.configs[config.Name] = imported
		line.Action, line.What = ImportNew, []string{countItems(len(config.Parsed.Document.Items))}
		r.line(line)
		return nil
	}
	imported.id, imported.latest = current.ID, current.LatestRevision
	r.configs[config.Name] = imported
	latest, err := r.reader.configurations.GetConfigurationRevision(r.ctx, r.principal.WorkspaceID, current.ID, current.LatestRevision)
	if err != nil {
		return err
	}
	if latest.SHA256 == config.Parsed.SHA256 {
		line.Action = ImportSame
		r.line(line)
		return nil
	}
	if !r.mayPublish(config) {
		return nil
	}
	stored, err := resource.ParseConfigurationDocument(latest.Document)
	if err != nil {
		return errors.New("read stored configuration revision")
	}
	next := resource.NewConfigurationRevision(r.principal.WorkspaceID, current.ID, current.LatestRevision+1, config.Parsed, r.principal.UserID, r.now)
	if err := r.reader.configurations.PublishConfigurationRevision(r.ctx, next); err != nil {
		return err
	}
	imported.latest = next.Number
	line.Action, line.base = ImportChanged, fmt.Sprint(current.LatestRevision)
	before, err := itemTexts(stored)
	if err != nil {
		return err
	}
	after, err := itemTexts(config.Parsed)
	if err != nil {
		return err
	}
	for _, id := range changedItems(before, after) {
		line.What = append(line.What, "item "+id)
	}
	if len(line.What) == 0 {
		line.What = []string{"the order of the items"}
	}
	if readsConfigTexts(r.principal) {
		line.Changes, line.ChangesCut = changedLines(allLines(before), allLines(after))
	}
	r.line(line)
	return nil
}

// secretProblems checks the secrets that the configurations name, for who may
// name any.
func (s *ImportService) secretProblems(ctx context.Context, principal domain.Principal, file *importfile.Import) (map[string]error, error) {
	problems := map[string]error{}
	if !maySetSecrets(principal) {
		return problems, nil
	}
	for _, config := range file.Configs {
		if config.Parsed == nil {
			continue
		}
		for _, ref := range config.Parsed.SecretRefs {
			err := s.secrets.checkItemSecret(ctx, principal, ref)
			if err != nil && !errors.Is(err, domain.ErrInvalidInput) {
				return nil, err
			}
			if err != nil {
				problems[config.Name] = err
			}
		}
	}
	return problems, nil
}

// mayPublish checks the right to store a version.
func (r *importRun) mayPublish(config importfile.Config) bool {
	if !r.inWorkspace(config.Place, domain.PermissionInventoryWrite) {
		return false
	}
	if len(config.Parsed.SecretRefs) == 0 {
		return true
	}
	if !maySetSecrets(r.principal) {
		r.wrong(config.Place, "", "it names a secret, so only a signed-in owner can bring it in, not a token")
		return false
	}
	if err := r.secretProblems[config.Name]; err != nil {
		r.wrong(config.Place, "", "%s", importfile.Plain(err))
		return false
	}
	return true
}

// digest is the same for the same list made from the same state.
func (r *ImportResult) digest() string {
	type based struct {
		ImportLine
		Base string
	}
	lines := make([]based, len(r.Lines))
	for i, line := range r.Lines {
		lines[i] = based{line, line.base}
	}
	raw, _ := json.Marshal(struct { //nolint:errcheck // strings, numbers and lists only
		Name    string
		Lines   []based
		Effects []ImportEffect
		Confirm []string
	}{r.Name, lines, r.Afterwards, r.ConfirmEnvironment})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
