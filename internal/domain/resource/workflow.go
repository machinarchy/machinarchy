package resource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// WorkflowAPIVersion is the only document schema accepted (ADR-088 §1).
const WorkflowAPIVersion = "machinarchy.io/workflow/v1"

// Step kinds (ADR-088 §2).
const (
	StepRun         = "run"
	StepCapability  = "capability"
	StepApply       = "apply"
	StepHealthCheck = "health_check"
	StepApproval    = "approval"
)

// What a failed step does (ADR-088 §7).
const (
	OnFailureStop       = "stop"
	OnFailureCompensate = "compensate"
)

// Bounds of a workflow version (ADR-088 §1).
const (
	MaxWorkflowBytes             = 256 << 10
	MaxWorkflowStages            = 20
	MaxWorkflowStageSteps        = 10
	MaxWorkflowSteps             = 50
	MaxWorkflowCompensationSteps = 5
)

var (
	ErrWorkflowNotFound        = errors.New("workflow not found")
	ErrWorkflowVersionNotFound = errors.New("workflow version not found")
)

// Workflow is a named list of immutable numbered versions (ADR-088 §1).
type Workflow struct {
	ID            ID                 `json:"id"`
	WorkspaceID   domain.WorkspaceID `json:"workspaceId"`
	Name          string             `json:"name"`
	LatestVersion uint64             `json:"latestVersion"`
	CreatedAt     time.Time          `json:"createdAt"`
	CreatedBy     int                `json:"createdBy"`
}

// WorkflowVersion is one version of a Workflow. It is never edited.
type WorkflowVersion struct {
	WorkflowID  ID                 `json:"workflowId"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Number      uint64             `json:"number"`
	// Document is the canonical form and SHA256 its digest in hexadecimal.
	// The store keeps the document sealed, since it holds arguments.
	Document  json.RawMessage `json:"document,omitempty" swaggertype:"object"`
	SHA256    string          `json:"sha256,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
	CreatedBy int             `json:"createdBy"`
}

// WorkflowDocument is what a version declares.
type WorkflowDocument struct {
	APIVersion string          `json:"apiVersion"`
	Stages     []WorkflowStage `json:"stages"`
}

// WorkflowStage holds steps that run one after the other, or together.
type WorkflowStage struct {
	Parallel bool           `json:"parallel,omitempty"`
	Steps    []WorkflowStep `json:"steps"`
}

// WorkflowStep is one step. Which fields it takes depends on Kind.
type WorkflowStep struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Argv is the command line of a run step.
	Argv []string `json:"argv,omitempty"`
	// Task and Input name an agent capability and what it is given.
	Task  string          `json:"task,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// Assignment is the name or ID of the Config Assignment an apply or
	// health_check step acts on. A run resolves it when it is created.
	Assignment   string `json:"assignment,omitempty"`
	DelaySeconds *int   `json:"delaySeconds,omitempty"`
	// TimeoutSeconds bounds a run or capability step on each Host. Other kinds
	// have fixed limits (ADR-088 §7).
	TimeoutSeconds int                `json:"timeoutSeconds,omitempty"`
	When           *WorkflowCondition `json:"when,omitempty"`
	OnFailure      string             `json:"onFailure,omitempty"`
	Compensate     []WorkflowStep     `json:"compensate,omitempty"`
}

// WorkflowCondition skips a step for the Hosts that do not match.
type WorkflowCondition struct {
	HostMatches domain.TargetRule `json:"hostMatches"`
}

// ParsedWorkflow is an accepted document.
type ParsedWorkflow struct {
	Document  WorkflowDocument
	Canonical []byte
	SHA256    string
}

// WorkflowRepository stores Workflows and their immutable versions. Every
// write is audited.
type WorkflowRepository interface {
	// CreateWorkflow stores a Workflow with its first version.
	CreateWorkflow(ctx context.Context, workflow *Workflow, first *WorkflowVersion) error
	// PublishWorkflowVersion adds the version numbered one above the latest;
	// version.Number says which. A stale number is ErrConflict.
	PublishWorkflowVersion(ctx context.Context, version *WorkflowVersion) error
	// GetWorkflow finds a Workflow by ID or name.
	GetWorkflow(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*Workflow, error)
	// ListWorkflows returns Workflows ordered by ID, after the given ID.
	ListWorkflows(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]Workflow, error)
	GetWorkflowVersion(ctx context.Context, workspaceID domain.WorkspaceID, workflowID ID, number uint64) (*WorkflowVersion, error)
	// ListWorkflowVersions returns versions by number, after the given one,
	// without their documents.
	ListWorkflowVersions(ctx context.Context, workspaceID domain.WorkspaceID, workflowID ID, after uint64, limit int) ([]WorkflowVersion, error)
}

// NewWorkflow builds a Workflow and its first version.
func NewWorkflow(workspaceID domain.WorkspaceID, name string, parsed *ParsedWorkflow, actor int, now time.Time) (*Workflow, *WorkflowVersion, error) {
	if err := ValidateConfigurationName(name); err != nil {
		return nil, nil, err
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, nil, err
	}
	workflow := &Workflow{ID: id, WorkspaceID: workspaceID, Name: name, LatestVersion: 1, CreatedAt: now.UTC(), CreatedBy: actor}
	return workflow, NewWorkflowVersion(workspaceID, id, 1, parsed, actor, now), nil
}

// NewWorkflowVersion builds one version from a parsed document.
func NewWorkflowVersion(workspaceID domain.WorkspaceID, workflowID ID, number uint64, parsed *ParsedWorkflow, actor int, now time.Time) *WorkflowVersion {
	return &WorkflowVersion{WorkflowID: workflowID, WorkspaceID: workspaceID, Number: number,
		Document: parsed.Canonical, SHA256: parsed.SHA256, CreatedAt: now.UTC(), CreatedBy: actor}
}

// Redact removes what only callers allowed to execute may see: arguments, task
// inputs, and the digest, from which a short argument could be guessed.
func (v *WorkflowVersion) Redact() error {
	v.SHA256 = ""
	if len(v.Document) == 0 {
		return nil
	}
	var document WorkflowDocument
	if err := json.Unmarshal(v.Document, &document); err != nil {
		v.Document = nil
		return fmt.Errorf("decode workflow version: %w", err)
	}
	for _, stage := range document.Stages {
		for i := range stage.Steps {
			step := &stage.Steps[i]
			step.Argv, step.Input = nil, nil
			for j := range step.Compensate {
				step.Compensate[j].Argv, step.Compensate[j].Input = nil, nil
			}
		}
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		v.Document = nil
		return fmt.Errorf("encode workflow version: %w", err)
	}
	v.Document = encoded
	return nil
}

// Tasks returns the task of every run and capability step, compensation steps
// included, so the execution policy can be applied to them.
func (d WorkflowDocument) Tasks() []TaskSpec {
	var tasks []TaskSpec
	add := func(step WorkflowStep) {
		if task, ok := step.task(); ok {
			tasks = append(tasks, task)
		}
	}
	for _, stage := range d.Stages {
		for _, step := range stage.Steps {
			add(step)
			for _, compensation := range step.Compensate {
				add(compensation)
			}
		}
	}
	return tasks
}

func (s WorkflowStep) task() (TaskSpec, bool) {
	switch s.Kind {
	case StepRun:
		return ExecTask(s.Argv, false, s.TimeoutSeconds), true
	case StepCapability:
		return TaskSpec{Name: s.Task, Input: s.Input, TimeoutSeconds: s.TimeoutSeconds}, true
	}
	return TaskSpec{}, false
}

// ParseWorkflowDocument reads one YAML or JSON document strictly, validates it
// and returns its canonical form. An error names steps and fields, never a
// submitted value.
func ParseWorkflowDocument(data []byte) (*ParsedWorkflow, error) {
	if len(data) > MaxWorkflowBytes {
		return nil, invalidWorkflow("the document exceeds %d bytes", MaxWorkflowBytes)
	}
	if !utf8.Valid(data) {
		return nil, invalidWorkflow("the document is not valid UTF-8")
	}
	// As for configurations (ADR-077 §2): JSON is taken as it is, YAML is
	// converted, and anchors, tags and repeated keys are refused.
	converted := &yamlConverter{}
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(data) {
		if err := refuseRepeatedKeys(data); err != nil {
			return nil, err
		}
		converted.out.Write(data)
	} else if err := converted.read(data); err != nil {
		return nil, err
	}
	if converted.standIn {
		return nil, invalidWorkflow("a value is not a string, whole number or boolean; quote strings")
	}
	text := converted.out.Bytes()

	parsed := &ParsedWorkflow{}
	var shape any
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parsed.Document); err != nil || json.Unmarshal(text, &shape) != nil || !exactFields(shape, reflect.TypeFor[WorkflowDocument]()) {
		return nil, invalidWorkflow("the document has an unknown field or a value of the wrong type")
	}
	if err := parsed.Document.validate(); err != nil {
		return nil, err
	}
	var err error
	if parsed.Canonical, err = canonicalJSON(text); err != nil {
		return nil, invalidWorkflow("numbers must be whole")
	}
	if len(parsed.Canonical) > MaxWorkflowBytes {
		return nil, invalidWorkflow("the document exceeds %d bytes", MaxWorkflowBytes)
	}
	digest := sha256.Sum256(parsed.Canonical)
	parsed.SHA256 = hex.EncodeToString(digest[:])
	return parsed, nil
}

func invalidWorkflow(format string, args ...any) error {
	return fmt.Errorf("%w: invalid workflow: "+format, append([]any{domain.ErrInvalidInput}, args...)...)
}

// exactFields reports whether every object key that fills a struct is spelled
// as its JSON tag. encoding/json would also take another case.
func exactFields(value any, t reflect.Type) bool {
	if t == reflect.TypeFor[json.RawMessage]() {
		return true
	}
	switch t.Kind() { //nolint:exhaustive // other kinds have no fields to check
	case reflect.Pointer:
		return exactFields(value, t.Elem())
	case reflect.Slice:
		list, _ := value.([]any)
		for _, element := range list {
			if !exactFields(element, t.Elem()) {
				return false
			}
		}
	case reflect.Struct:
		object, _ := value.(map[string]any)
		fields := map[string]reflect.Type{}
		for i := range t.NumField() {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			fields[name] = t.Field(i).Type
		}
		for key, element := range object {
			field, ok := fields[key]
			if !ok || !exactFields(element, field) {
				return false
			}
		}
	}
	return true
}

// refuseRepeatedKeys refuses a JSON object that names a key twice, of which a
// decoder would silently keep one.
func refuseRepeatedKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var walk func(depth int) error
	walk = func(depth int) error {
		token, err := decoder.Token()
		if err != nil {
			return invalidWorkflow("the document is not one JSON object")
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		if depth > maxWorkflowDepth {
			return invalidWorkflow("the document is nested too deeply")
		}
		seen := map[string]bool{}
		for decoder.More() {
			if delimiter == '{' {
				key, err := decoder.Token()
				name, isName := key.(string)
				if err != nil || !isName || seen[name] {
					return invalidWorkflow("an object names a key twice")
				}
				seen[name] = true
			}
			if err := walk(depth + 1); err != nil {
				return err
			}
		}
		_, err = decoder.Token() // the closing delimiter
		if err != nil {
			return invalidWorkflow("the document is not one JSON object")
		}
		return nil
	}
	if err := walk(1); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return invalidWorkflow("the document is not one JSON object")
	}
	return nil
}

const maxWorkflowDepth = 10

var stepIDPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,62}[a-z0-9])?$`)

//nolint:gocognit // predates the limit; split when next reworked
func (d WorkflowDocument) validate() error {
	if d.APIVersion != WorkflowAPIVersion {
		return invalidWorkflow("apiVersion must be %q", WorkflowAPIVersion)
	}
	if len(d.Stages) < 1 || len(d.Stages) > MaxWorkflowStages {
		return invalidWorkflow("a workflow has 1 to %d stages", MaxWorkflowStages)
	}
	seen := map[string]bool{}
	total := 0
	for i, stage := range d.Stages {
		if len(stage.Steps) < 1 || len(stage.Steps) > MaxWorkflowStageSteps {
			return invalidWorkflow("stage %d needs 1 to %d steps", i+1, MaxWorkflowStageSteps)
		}
		if total += len(stage.Steps); total > MaxWorkflowSteps {
			return invalidWorkflow("a workflow has at most %d steps", MaxWorkflowSteps)
		}
		for j, step := range stage.Steps {
			at := fmt.Sprintf("stage %d step %d", i+1, j+1)
			if err := step.validate(at, seen); err != nil {
				return err
			}
			if len(step.Compensate) > MaxWorkflowCompensationSteps {
				return invalidWorkflow("%s has more than %d compensation steps", at, MaxWorkflowCompensationSteps)
			}
			for k, compensation := range step.Compensate {
				inner := fmt.Sprintf("%s compensation %d", at, k+1)
				if compensation.Kind != StepRun && compensation.Kind != StepCapability {
					return invalidWorkflow("%s must be a %s or %s step", inner, StepRun, StepCapability)
				}
				if compensation.When != nil || compensation.OnFailure != "" || compensation.Compensate != nil {
					return invalidWorkflow("%s takes no when, onFailure or compensate", inner)
				}
				if err := compensation.validate(inner, seen); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// validate checks one step's fields, without its compensation steps. at says
// where it is, since its ID may be what is wrong.
func (s WorkflowStep) validate(at string, seen map[string]bool) error {
	if !stepIDPattern.MatchString(s.ID) {
		return invalidWorkflow("%s needs an id of 1 to 64 characters of a-z, 0-9, '_' and '-', starting and ending with a letter or digit", at)
	}
	if seen[s.ID] {
		return invalidWorkflow("%s repeats the id of another step", at)
	}
	seen[s.ID] = true

	isTask := s.Kind == StepRun || s.Kind == StepCapability
	usesAssignment := s.Kind == StepApply || s.Kind == StepHealthCheck
	switch {
	case !isTask && !usesAssignment && s.Kind != StepApproval:
		return invalidWorkflow("%s needs a kind: %s, %s, %s, %s or %s", at, StepRun, StepCapability, StepApply, StepHealthCheck, StepApproval)
	case s.Argv != nil && s.Kind != StepRun:
		return invalidWorkflow("%s: only a %s step takes argv", at, StepRun)
	case (s.Task != "" || s.Input != nil) && s.Kind != StepCapability:
		return invalidWorkflow("%s: only a %s step takes task and input", at, StepCapability)
	case s.Assignment != "" && !usesAssignment:
		return invalidWorkflow("%s takes no assignment", at)
	case s.DelaySeconds != nil && s.Kind != StepHealthCheck:
		return invalidWorkflow("%s: only a %s step takes delaySeconds", at, StepHealthCheck)
	case s.TimeoutSeconds != 0 && !isTask:
		return invalidWorkflow("%s has a fixed time limit and takes no timeoutSeconds", at)
	case s.OnFailure != "" && s.OnFailure != OnFailureStop && s.OnFailure != OnFailureCompensate:
		return invalidWorkflow("%s: onFailure is %s or %s", at, OnFailureStop, OnFailureCompensate)
	case s.Kind == StepApproval && (s.When != nil || s.OnFailure != "" || s.Compensate != nil):
		// A condition would be a way to skip the approval (ADR-088 §5).
		return invalidWorkflow("%s: an %s step takes no when, onFailure or compensate", at, StepApproval)
	}
	if usesAssignment {
		if _, err := ParseResourceID(s.Assignment); err != nil && ValidateConfigurationName(s.Assignment) != nil {
			return invalidWorkflow("%s needs the name or ID of a config assignment", at)
		}
	}
	if s.DelaySeconds != nil && (*s.DelaySeconds < 0 || *s.DelaySeconds > MaxRolloutGateDelaySeconds) {
		return invalidWorkflow("%s: delaySeconds is 0 to %d", at, MaxRolloutGateDelaySeconds)
	}
	if s.When != nil {
		if err := s.When.HostMatches.Validate(); err != nil {
			return invalidWorkflow("%s: when.hostMatches is not a valid target rule", at)
		}
	}
	if !isTask {
		return nil
	}
	return s.validateTask(at)
}

// validateTask applies the task table's rules (ADR-081 §2) to a run or
// capability step.
func (s WorkflowStep) validateTask(at string) error {
	task, _ := s.task()
	definition, err := task.Definition()
	if err != nil {
		return invalidWorkflow("%s names an unknown or reserved task", at)
	}
	if s.Kind == StepCapability && (definition.Command || definition.Internal || definition.Elevation) {
		return invalidWorkflow("%s: this task cannot be a %s step", at, StepCapability)
	}
	normalized, err := task.Normalized()
	if err != nil {
		return invalidWorkflow("%s has an invalid task", at)
	}
	concurrency := 0
	if definition.Concurrency {
		concurrency = 1 // a run sets it to its number of Hosts
	}
	if err := normalized.validate(concurrency, nil); err != nil {
		// Argument and timeout refusals name limits, never the values.
		return invalidWorkflow("%s: %s step needs valid arguments or input and a timeoutSeconds within the task's limit", at, s.Kind)
	}
	return nil
}
