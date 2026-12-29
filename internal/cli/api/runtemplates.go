package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// RunTemplateClient is the run template surface of the managed API (ADR-106).
// A server that predates run templates answers with 404.
type RunTemplateClient interface {
	ListRunTemplates(ctx context.Context, cursor string) (Page[RunTemplate], error)
	// GetRunTemplate finds a template by ID or name.
	GetRunTemplate(ctx context.Context, ref string) (*RunTemplate, error)
	CreateRunTemplate(ctx context.Context, name string, spec RunTemplateSpec) (*RunTemplate, error)
	// ValidateRunTemplate checks a spec as create does and stores nothing.
	ValidateRunTemplate(ctx context.Context, spec RunTemplateSpec) (*RunTemplateCheck, error)
	// PublishRunTemplateRevision adds the revision after latest, the highest
	// the caller saw.
	PublishRunTemplateRevision(ctx context.Context, id string, latest uint64, spec RunTemplateSpec) (*RunTemplateRevision, error)
	GetRunTemplateRevision(ctx context.Context, ref string, number uint64) (*RunTemplateRevision, error)
	DeleteRunTemplate(ctx context.Context, ref string) error
}

var _ RunTemplateClient = (*HTTPClient)(nil)

// RunTemplate is a named list of immutable revisions.
type RunTemplate struct {
	ID             string    `json:"id" yaml:"id"`
	Name           string    `json:"name" yaml:"name"`
	Description    string    `json:"description,omitempty" yaml:"description,omitempty"`
	LatestRevision uint64    `json:"latestRevision" yaml:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy      int       `json:"createdBy" yaml:"createdBy"`
}

// RunTemplateRevision is one revision with what it fills into a run.
type RunTemplateRevision struct {
	TemplateID string          `json:"templateId" yaml:"templateId"`
	Number     uint64          `json:"number" yaml:"number"`
	Spec       RunTemplateSpec `json:"spec" yaml:"spec"`
	CreatedAt  time.Time       `json:"createdAt" yaml:"createdAt"`
	CreatedBy  int             `json:"createdBy" yaml:"createdBy"`
}

// RunTemplateSpec is also the file `templates create` reads.
type RunTemplateSpec struct {
	Description    string           `json:"description,omitempty" yaml:"description,omitempty"`
	Program        string           `json:"program" yaml:"program"`
	Args           []RunTemplateArg `json:"args,omitempty" yaml:"args,omitempty"`
	Targets        *TargetRule      `json:"targets,omitempty" yaml:"targets,omitempty"`
	TimeoutSeconds int              `json:"timeoutSeconds,omitempty" yaml:"timeoutSeconds,omitempty"`
	Concurrency    int              `json:"concurrency,omitempty" yaml:"concurrency,omitempty"`
	Retry          *RetrySpec       `json:"retry,omitempty" yaml:"retry,omitempty"`
}

// RunTemplateArg is one argument: a fixed value or a parameter.
type RunTemplateArg struct {
	Value *string           `json:"value,omitempty" yaml:"value,omitempty"`
	Param *RunTemplateParam `json:"param,omitempty" yaml:"param,omitempty"`
}

// UnmarshalYAML takes a plain text for a fixed argument, as in  args: [-h].
func (a *RunTemplateArg) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && node.Tag != "!!null" {
		value := node.Value
		*a = RunTemplateArg{Value: &value}
		return nil
	}
	// The decoder's KnownFields does not reach into a node.
	if err := knownFields(node, "value", "param"); err != nil {
		return err
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == "param" {
			if err := knownFields(node.Content[i+1], "name", "label", "type", "default", "allowed"); err != nil {
				return err
			}
		}
	}
	type plain RunTemplateArg
	return node.Decode((*plain)(a))
}

func knownFields(node *yaml.Node, known ...string) error {
	for i := 0; node.Kind == yaml.MappingNode && i < len(node.Content); i += 2 {
		if key := node.Content[i]; !slices.Contains(known, key.Value) {
			return fmt.Errorf("line %d: unknown field %q in an argument; the fields are %s", key.Line, key.Value, strings.Join(known, ", "))
		}
	}
	return nil
}

type RunTemplateParam struct {
	Name    string `json:"name" yaml:"name"`
	Label   string `json:"label,omitempty" yaml:"label,omitempty"`
	Type    string `json:"type" yaml:"type"`
	Default string `json:"default,omitempty" yaml:"default,omitempty"`
	// Allowed lists the only values a run may give. An empty list is sent, so
	// that the server refuses it and does not take it for no limit.
	Allowed []string `json:"allowed,omitzero" yaml:"allowed,omitempty"`
}

// RunTemplateCheck describes a template that create would accept.
type RunTemplateCheck struct {
	Parameters []string `json:"parameters" yaml:"parameters"`
}

// TemplateRun is submitted in place of a task.
type TemplateRun struct {
	Ref            string            `json:"ref"`
	Revision       uint64            `json:"revision,omitempty"`
	Values         map[string]string `json:"values,omitempty"`
	Detach         bool              `json:"detach,omitempty"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
}

// RunTemplateRef names the revision a run was started from.
type RunTemplateRef struct {
	ID       string `json:"id" yaml:"id"`
	Name     string `json:"name" yaml:"name"`
	Revision uint64 `json:"revision" yaml:"revision"`
}

func (c *HTTPClient) ListRunTemplates(ctx context.Context, cursor string) (Page[RunTemplate], error) {
	var page Page[RunTemplate]
	err := c.get(ctx, cursorQuery(managedPath("run-templates"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetRunTemplate(ctx context.Context, ref string) (*RunTemplate, error) {
	var template RunTemplate
	if err := c.get(ctx, managedPath("run-templates", ref), &template); err != nil {
		return nil, err
	}
	return &template, nil
}

func (c *HTTPClient) CreateRunTemplate(ctx context.Context, name string, spec RunTemplateSpec) (*RunTemplate, error) {
	body := struct {
		Name string          `json:"name"`
		Spec RunTemplateSpec `json:"spec"`
	}{name, spec}
	var template RunTemplate
	if err := c.request(ctx, http.MethodPost, managedPath("run-templates"), body, &template); err != nil {
		return nil, err
	}
	return &template, nil
}

func (c *HTTPClient) ValidateRunTemplate(ctx context.Context, spec RunTemplateSpec) (*RunTemplateCheck, error) {
	body := struct {
		Spec RunTemplateSpec `json:"spec"`
	}{spec}
	var check RunTemplateCheck
	if err := c.request(ctx, http.MethodPost, managedPath("run-templates", "validate"), body, &check); err != nil {
		return nil, err
	}
	return &check, nil
}

func (c *HTTPClient) PublishRunTemplateRevision(ctx context.Context, id string, latest uint64, spec RunTemplateSpec) (*RunTemplateRevision, error) {
	body := struct {
		ExpectedRevision uint64          `json:"expectedRevision"`
		Spec             RunTemplateSpec `json:"spec"`
	}{latest, spec}
	var revision RunTemplateRevision
	if err := c.request(ctx, http.MethodPost, managedPath("run-templates", id, "revisions"), body, &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) GetRunTemplateRevision(ctx context.Context, ref string, number uint64) (*RunTemplateRevision, error) {
	var revision RunTemplateRevision
	path := managedPath("run-templates", ref, "revisions", strconv.FormatUint(number, 10))
	if err := c.get(ctx, path, &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) DeleteRunTemplate(ctx context.Context, ref string) error {
	return c.request(ctx, http.MethodDelete, managedPath("run-templates", ref), nil, nil)
}
