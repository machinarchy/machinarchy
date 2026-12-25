package resource

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Bounds of a run template (ADR-106).
const (
	MaxRunTemplateDescriptionBytes = 500
	maxRunTemplateLabelBytes       = 100
	MaxRunTemplateAllowedValues    = 100
)

var (
	ErrRunTemplateNotFound         = errors.New("run template not found")
	ErrRunTemplateRevisionNotFound = errors.New("run template revision not found")

	runTemplateParamName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

// RunTemplate is a named list of immutable numbered revisions (ADR-106 §1).
type RunTemplate struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Name        string             `json:"name"`
	// Description is the latest revision's, the one thing about it a Reader sees.
	Description    string    `json:"description,omitempty"`
	LatestRevision uint64    `json:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt"`
	CreatedBy      int       `json:"createdBy"`
}

// RunTemplateRevision is one revision of a RunTemplate. It is never edited.
type RunTemplateRevision struct {
	TemplateID  ID                 `json:"templateId"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Number      uint64             `json:"number"`
	// Spec is stored sealed, since it holds arguments.
	Spec      RunTemplateSpec `json:"spec"`
	CreatedAt time.Time       `json:"createdAt"`
	CreatedBy int             `json:"createdBy"`
}

// RunTemplateSpec is what a revision fills into a run.
type RunTemplateSpec struct {
	Description string `json:"description,omitempty"`
	// Program is fixed: it is never a parameter.
	Program string           `json:"program"`
	Args    []RunTemplateArg `json:"args,omitempty"`
	// Targets is where a run goes when the caller names no Hosts.
	Targets        *domain.TargetRule `json:"targets,omitempty"`
	TimeoutSeconds int                `json:"timeoutSeconds"`
	Concurrency    int                `json:"concurrency,omitempty"`
	Retry          *RetrySpec         `json:"retry,omitempty"`
}

// RunTemplateArg is exactly one argument: a fixed text or a parameter.
type RunTemplateArg struct {
	Value *string           `json:"value,omitempty"`
	Param *RunTemplateParam `json:"param,omitempty"`
}

// RunTemplateParam is a value the caller gives when the run starts.
type RunTemplateParam struct {
	Name  string `json:"name"`
	Label string `json:"label,omitempty"`
	// Type is an execution policy placeholder: unit, word, int, path or any.
	Type    string `json:"type"`
	Default string `json:"default,omitempty"`
	// Allowed lists the only values a run may give, compared exactly. Without
	// it any value of the type is taken. It limits this template, not a person:
	// whoever may run programs can run the same command without the template.
	Allowed []string `json:"allowed,omitzero"`
}

// checkAllowed refuses a list that is empty, repeats itself, or holds a value
// no run could use. Errors name the parameter, never a value.
func (p RunTemplateParam) checkAllowed() error {
	switch {
	case p.Allowed == nil:
		return nil
	case len(p.Allowed) == 0:
		return invalidRunTemplate("parameter %s: allowed is an empty list; leave it out to take any %s", p.Name, p.Type)
	case len(p.Allowed) > MaxRunTemplateAllowedValues:
		return invalidRunTemplate("parameter %s: allowed may have at most %d values", p.Name, MaxRunTemplateAllowedValues)
	}
	for i, value := range p.Allowed {
		if !domain.MatchArgPlaceholder(p.Type, value) {
			return invalidRunTemplate("parameter %s: allowed value %d is not a valid %s", p.Name, i+1, p.Type)
		}
		// The type any takes text that no argument may hold.
		if !printable(value, domain.MaxRunArgBytes) {
			return invalidRunTemplate("parameter %s: allowed value %d must be at most %d bytes of valid text without control characters", p.Name, i+1, domain.MaxRunArgBytes)
		}
		if slices.Contains(p.Allowed[:i], value) {
			return invalidRunTemplate("parameter %s: allowed value %d is in the list twice", p.Name, i+1)
		}
	}
	if p.Default != "" && !slices.Contains(p.Allowed, p.Default) {
		return invalidRunTemplate("parameter %s: the default is not one of the allowed values", p.Name)
	}
	return nil
}

// RunTemplateRef names the revision an Operation was started from.
type RunTemplateRef struct {
	ID       ID     `json:"id"`
	Name     string `json:"name"`
	Revision uint64 `json:"revision"`
}

// RunTemplateRepository stores run templates and their immutable revisions.
// Every write is audited.
type RunTemplateRepository interface {
	// CreateRunTemplate stores a template with its first revision.
	CreateRunTemplate(ctx context.Context, template *RunTemplate, first *RunTemplateRevision) error
	// PublishRunTemplateRevision adds the revision numbered one above the
	// latest; revision.Number says which. A stale number is ErrConflict.
	PublishRunTemplateRevision(ctx context.Context, revision *RunTemplateRevision) error
	// GetRunTemplate finds a template by ID or name.
	GetRunTemplate(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*RunTemplate, error)
	// ListRunTemplates returns templates ordered by ID, after the given ID.
	ListRunTemplates(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]RunTemplate, error)
	GetRunTemplateRevision(ctx context.Context, workspaceID domain.WorkspaceID, templateID ID, number uint64) (*RunTemplateRevision, error)
	// DeleteRunTemplate removes a template and its revisions. Operations keep
	// the reference they recorded.
	DeleteRunTemplate(ctx context.Context, workspaceID domain.WorkspaceID, templateID ID) error
}

// NewRunTemplate builds a template and its first revision.
func NewRunTemplate(workspaceID domain.WorkspaceID, name string, spec RunTemplateSpec, actor int, now time.Time) (*RunTemplate, *RunTemplateRevision, error) {
	if err := ValidateConfigurationName(name); err != nil {
		return nil, nil, err
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, nil, err
	}
	first, err := NewRunTemplateRevision(workspaceID, id, 1, spec, actor, now)
	if err != nil {
		return nil, nil, err
	}
	template := &RunTemplate{ID: id, WorkspaceID: workspaceID, Name: name, Description: first.Spec.Description,
		LatestRevision: 1, CreatedAt: first.CreatedAt, CreatedBy: actor}
	return template, first, nil
}

// NewRunTemplateRevision checks spec and builds one revision of it.
func NewRunTemplateRevision(workspaceID domain.WorkspaceID, templateID ID, number uint64, spec RunTemplateSpec,
	actor int, now time.Time) (*RunTemplateRevision, error) {
	if spec.TimeoutSeconds == 0 {
		spec.TimeoutSeconds = DefaultTaskTimeoutSeconds
	}
	if err := spec.validate(); err != nil {
		return nil, err
	}
	return &RunTemplateRevision{TemplateID: templateID, WorkspaceID: workspaceID, Number: number, Spec: spec,
		CreatedAt: now.UTC(), CreatedBy: actor}, nil
}

func invalidRunTemplate(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidResource}, args...)...)
}

func (s RunTemplateSpec) validate() error {
	if !printable(s.Description, MaxRunTemplateDescriptionBytes) {
		return invalidRunTemplate("the description must be at most %d bytes without control characters", MaxRunTemplateDescriptionBytes)
	}
	// Every parameter stands in as a valid value, so the fixed parts are
	// checked as a run's are.
	argv := []string{s.Program}
	names := map[string]bool{}
	for i, arg := range s.Args {
		switch {
		case (arg.Value == nil) == (arg.Param == nil):
			return invalidRunTemplate("argument %d must be a value or a param, not both or neither", i+1)
		case arg.Value != nil:
			argv = append(argv, *arg.Value)
		default:
			param := arg.Param
			switch {
			case !runTemplateParamName.MatchString(param.Name):
				return invalidRunTemplate("argument %d: a parameter name is a lowercase letter, then up to 31 of a-z, 0-9 and _", i+1)
			case names[param.Name]:
				return invalidRunTemplate("parameter %s is used twice", param.Name)
			case !printable(param.Label, maxRunTemplateLabelBytes):
				return invalidRunTemplate("parameter %s: the label must be at most %d bytes without control characters", param.Name, maxRunTemplateLabelBytes)
			case !domain.IsArgPlaceholder(param.Type):
				return invalidRunTemplate("parameter %s: type must be unit, word, int, path or any", param.Name)
			case param.Default != "" && !domain.MatchArgPlaceholder(param.Type, param.Default):
				return invalidRunTemplate("parameter %s: the default is not a valid %s", param.Name, param.Type)
			}
			if err := param.checkAllowed(); err != nil {
				return err
			}
			names[param.Name] = true
			argv = append(argv, param.Default)
		}
	}
	if err := domain.ValidateArgv(argv); err != nil {
		return err
	}
	if s.Targets != nil {
		if err := s.Targets.Validate(); err != nil {
			return err
		}
	}
	if s.TimeoutSeconds < 1 || s.TimeoutSeconds > MaxDetachedTimeoutSeconds {
		return invalidRunTemplate("timeoutSeconds must be 1 to %d", MaxDetachedTimeoutSeconds)
	}
	if s.Concurrency < 0 || s.Concurrency > MaxDetachedRunConcurrency {
		return invalidRunTemplate("concurrency must be 0 to %d", MaxDetachedRunConcurrency)
	}
	if r := s.Retry; r != nil && (r.MaxAttempts < MinRetryAttempts || r.MaxAttempts > MaxRetryAttempts ||
		r.BackoffSeconds < minRetryBackoffSecs || r.BackoffSeconds > MaxRetryBackoffSecs) {
		return invalidRunTemplate("retry takes %d to %d attempts and a backoff of %d to %d seconds",
			MinRetryAttempts, MaxRetryAttempts, minRetryBackoffSecs, MaxRetryBackoffSecs)
	}
	return nil
}

func printable(text string, maxBytes int) bool {
	if len(text) > maxBytes || !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Argv builds the command from the parameter values. One entry is always one
// argument: a value is never split or joined into other text (ADR-106 §1).
// A parameter without a value takes its default, and one without either is
// refused. Errors name parameters, never values.
func (s RunTemplateSpec) Argv(values map[string]string) ([]string, error) {
	argv := []string{s.Program}
	used := 0
	for _, arg := range s.Args {
		if arg.Value != nil {
			argv = append(argv, *arg.Value)
			continue
		}
		param := arg.Param
		if param == nil {
			return nil, invalidRunTemplate("the template has an empty argument")
		}
		value, given := values[param.Name]
		if given {
			used++
		} else if value = param.Default; value == "" {
			return nil, invalidRunTemplate("parameter %s needs a value", param.Name)
		}
		if !domain.MatchArgPlaceholder(param.Type, value) {
			return nil, invalidRunTemplate("parameter %s is not a valid %s", param.Name, param.Type)
		}
		if param.Allowed != nil && !slices.Contains(param.Allowed, value) {
			return nil, invalidRunTemplate("parameter %s is not one of the values the template allows", param.Name)
		}
		argv = append(argv, value)
	}
	if used != len(values) {
		return nil, invalidRunTemplate("a value was given for a parameter the template does not have")
	}
	if err := domain.ValidateArgv(argv); err != nil {
		return nil, err
	}
	return argv, nil
}
