package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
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
	imports      resource.ImportRepository
	executors    resource.HostRootExecutorRepository
	allowLists   resource.HostAllowListRepository
	workflows    resource.WorkflowRepository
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
	// ExpectHash is the hash of the list that was looked at. A save needs it.
	ExpectHash string
	// Source is the commit that the files came from, as the caller says (ADR-090).
	Source *resource.ConfigSource
	// rollbackTo is the number that the files are taken from.
	rollbackTo uint64
}

// What a line of the list says about a thing.
const (
	ImportNew     = "new"
	ImportChanged = "changed"
	ImportSame    = "same"
	// ImportTaken is as the file says already, and becomes a part of the import.
	ImportTaken = "taken"
	// ImportLeft is not in the file any more. It stays, outside the import.
	ImportLeft = "left"
)

// The kinds of things in an import.
const (
	ImportEnv        = resource.ImportKindEnv
	ImportHost       = resource.ImportKindHost
	ImportTemplate   = resource.ImportKindTemplate
	ImportConfig     = resource.ImportKindConfig
	ImportAssignment = resource.ImportKindAssignment
)

// ImportLine is one thing of the file.
type ImportLine struct {
	Action string `json:"action" enums:"new,changed,same,taken,left"`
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
// an assignment that is enforced. Name is empty for a token limited to some
// environments, unless the file names it. Hosts are those that it reaches now and did
// not before; without any, the assignment itself changed.
type ImportEffect struct {
	Kind  string   `json:"kind" enums:"schedule,assignment"`
	Name  string   `json:"name,omitempty"`
	Hosts []string `json:"hosts,omitempty"`
}

// ImportTodo is what is left to do by hand.
type ImportTodo struct {
	// Kind is "access" (hosts without an access entry), "trust" (SSH keys to
	// approve), "prepare" (hosts that are not prepared for configurations) or
	// "plan" (assignments whose plan to look at).
	Kind  string   `json:"kind" enums:"access,trust,prepare,plan"`
	Names []string `json:"names"`
	// The rest is for "prepare" (ADR-133 §8). Assignments are those whose lines
	// hosts of Names lack: prepare each with hosts prepare --for. Agent are the
	// hosts of Names with the agent, where the lines of AgentAssignments are
	// added by hand. Seen says how old the list of a host is that lacks lines;
	// of the other hosts nothing current is known.
	Assignments      []string         `json:"assignments,omitempty"`
	Agent            []string         `json:"agent,omitempty"`
	AgentAssignments []string         `json:"agentAssignments,omitempty"`
	Seen             []ImportHostSeen `json:"seen,omitempty"`
}

// ImportHostSeen is when the allow list of a host was last read or written.
type ImportHostSeen struct {
	Host string    `json:"host"`
	At   time.Time `json:"at"`
}

// ImportResult is the list of an import.
type ImportResult struct {
	Name         string `json:"name"`
	ValidateOnly bool   `json:"validateOnly"`
	// Number is the one that a save gets, or the latest one when there is
	// nothing to save.
	Number uint64 `json:"number"`
	// Changes says that there is something to save: a line that is not "same".
	Changes bool         `json:"changes"`
	Lines   []ImportLine `json:"lines"`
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

// ImportListChangedError refuses a save because something changed since the list
// was made. Nothing was saved. List is how it is now.
type ImportListChangedError struct{ List *ImportResult }

func (e *ImportListChangedError) Error() string {
	return "something changed since the list was made, so nothing was saved; look at the new list"
}

// Unwrap marks the refusal as a conflict.
func (e *ImportListChangedError) Unwrap() error { return resource.ErrConflict }

// errOnlyLooked undoes the transaction of a list.
var errOnlyLooked = errors.New("only the list was asked for")

var (
	errNoImports        = errors.New("this server cannot import files")
	errImportNeedsAList = fmt.Errorf("%w: ask for the list first (validateOnly), and send its hash as expectHash", domain.ErrInvalidInput)
)

// Import makes the list of a file and, unless ValidateOnly, saves it.
func (s *ImportService) Import(ctx context.Context, principal domain.Principal, request ImportRequest) (*ImportResult, error) {
	if err := authorizeHostWrite(principal); err != nil {
		return nil, err
	}
	if s.inOneStep == nil || s.environments == nil || s.reader.configurations == nil {
		return nil, errNoImports
	}
	if !request.ValidateOnly && request.ExpectHash == "" {
		return nil, errImportNeedsAList
	}
	if request.Source != nil {
		if err := request.Source.Validate(); err != nil {
			return nil, err
		}
	}
	result, err := s.run(ctx, principal, request)
	if request.ValidateOnly || !changedMeanwhile(err) {
		return result, err
	}
	// Somebody was faster. The new list says what there is now.
	request.ValidateOnly = true
	if result, err = s.run(ctx, principal, request); err != nil {
		return nil, err
	}
	result.ValidateOnly = false
	return nil, &ImportListChangedError{List: result}
}

// changedMeanwhile reports whether a save met the work of somebody else.
func changedMeanwhile(err error) bool {
	return slices.ContainsFunc([]error{resource.ErrConflict, resource.ErrAlreadyExists, resource.ErrHostNotFound, domain.ErrEnvironmentAlreadyExists},
		func(known error) bool { return errors.Is(err, known) })
}

func (s *ImportService) run(ctx context.Context, principal domain.Principal, request ImportRequest) (*ImportResult, error) {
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
			mistakes: slices.Clone(mistakes), request: request, result: &ImportResult{Name: file.Name, ValidateOnly: request.ValidateOnly, Lines: []ImportLine{}, Notes: file.Notes}}
		if err := run.all(); err != nil {
			return err
		}
		if len(run.mistakes) > 0 {
			return &ImportRefusedError{Mistakes: importfile.Sorted(run.mistakes)}
		}
		result = run.result
		if !request.ValidateOnly {
			if result.Hash != request.ExpectHash {
				return resource.ErrConflict
			}
			if missing := without(result.ConfirmEnvironment, request.ConfirmEnvironment); len(missing) > 0 {
				return &domain.ProtectedEnvironmentError{Names: missing}
			}
		}
		if err := run.remember(); err != nil {
			return err
		}
		if request.ValidateOnly || !result.Changes {
			return errOnlyLooked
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
	searches  int // how often didYouMean looked
	result    *ImportResult

	envs     map[string]*domain.Environment // by lower-case name, as far as the principal sees them
	profiles []resource.AccessProfile
	configs  map[string]*importedConfig // of this file, by name
	// secretProblems says why a configuration cannot name its secrets. The
	// secrets are not part of the transaction, so this was looked at before it.
	secretProblems map[string]error
	request        ImportRequest
	imported       *resource.Import                  // the import of this name
	held           map[thingKey]resource.ImportThing // what belonged to it before
	things         []resource.ImportThing            // what belongs to it from now on
	hosts          []importedHost                    // of this file
	rules          []importedRule                    // of the assignments of this file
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
	spec    resource.ConfigAssignmentSpec
	changed bool
	// waiting says that no host matches yet, so there is nothing to plan.
	waiting bool
}

func (r *importRun) wrong(at importfile.Place, field, format string, args ...any) {
	r.mistakes = append(r.mistakes, at.Mistake(field, format, args...))
}

// refuse is wrong with the words of err. It returns nil: the next line of the
// file is read as well.
func (r *importRun) refuse(at importfile.Place, field string, err error) error {
	r.wrong(at, field, "%s", importfile.Plain(err))
	return nil
}

func ownsAccess(principal domain.Principal) bool { return authorizeProfileOwner(principal) == nil }

func maySetSecrets(principal domain.Principal) bool {
	return authorizeSecretConfiguration(principal) == nil
}

func (r *importRun) line(line ImportLine) { r.result.Lines = append(r.result.Lines, line) }

func (r *importRun) all() error {
	if err := r.start(); err != nil {
		return err
	}
	var err error
	if r.envs, err = r.environmentsByName(r.ctx, r.principal); err != nil {
		return err
	}
	r.configs = map[string]*importedConfig{}
	if r.profiles, err = r.accessProfiles(); err != nil {
		return err
	}
	for _, step := range []func() error{r.mayChangeImport, r.saveEnvs, r.saveHosts, r.saveTemplates, r.saveConfigs, r.saveAssignments, r.leave, r.afterwards, r.leftToDo} {
		if err := step(); err != nil {
			return err
		}
	}
	slices.Sort(r.result.ConfirmEnvironment)
	r.result.Changes = slices.ContainsFunc(r.result.Lines, func(line ImportLine) bool { return line.Action != ImportSame })
	r.result.Number = r.imported.Latest.Number
	if r.result.Changes {
		r.result.Number++
	}
	r.result.Hash = r.digest()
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
	r.wrong(at, "env", "there is no environment %q%s. A new one needs a line under  envs", name, r.didYouMean(name, names))
	return nil
}

// didYouMean looks for the name that was probably meant, for the first mistakes
// only: more are not listed, and each search looks at every name there is.
func (r *importRun) didYouMean(word string, words []string) string {
	if r.searches++; r.searches > importfile.MaxMistakes {
		return ""
	}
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
		r.join(ImportEnv, strconv.Itoa(created.ID), nil)
		r.line(line)
		return nil
	}
	change := domain.EnvironmentChange{ID: current.ID, WorkspaceID: current.WorkspaceID, Name: current.Name, Description: current.Description,
		MayUnprotect: r.principal.Role.Allows(domain.PermissionEnvironmentsUnprotect)}
	line.Name = current.Name
	taken, ok, err := r.belongs(at, ImportEnv, strconv.Itoa(current.ID), nil, r.principal.Role.Allows(domain.PermissionInventoryWrite) && !r.principal.Scoped())
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if description := strings.TrimSpace(env.Description); at.Has("description") && description != current.Description {
		change.Description = description
		line.What = append(line.What, "description")
	}
	if at.Has("protected") && env.Protected != current.Protected {
		change.Protected = &env.Protected
		line.What = append(line.What, map[bool]string{true: "protected", false: "no longer protected"}[env.Protected])
	}
	if len(line.What) == 0 {
		r.unchanged(line, taken)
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
	line.What = append(line.What, taken...)
	r.envs[strings.ToLower(env.Name)] = updated
	r.line(line)
	return nil
}

// digest is the same for the same list made from the same state.
func (r *importRun) digest() string {
	type based struct {
		ImportLine
		Base string
	}
	lines := make([]based, len(r.result.Lines))
	for i, line := range r.result.Lines {
		lines[i] = based{line, line.base}
	}
	raw, _ := json.Marshal(struct { //nolint:errcheck // strings, numbers and lists only
		File    importfile.File
		Files   []importfile.File
		Latest  uint64
		Lines   []based
		Effects []ImportEffect
		Confirm []string
	}{r.request.File, r.request.Files, r.imported.Latest.Number, lines, r.result.Afterwards, r.result.ConfirmEnvironment})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
