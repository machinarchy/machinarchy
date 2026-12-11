package resource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Checks a rule may name (ADR-089 §2). The set is closed.
const (
	CheckForbiddenItemType = "forbidden_item_type"
	CheckForbiddenPath     = "forbidden_path"
	CheckNoWorldWritable   = "no_world_writable"
	CheckMaxTargets        = "max_targets"
	CheckMaxBatchSize      = "max_batch_size"
	CheckNoEnforce         = "no_enforce"
	// CheckReviewedRevision asks that the configuration revision records a
	// review (ADR-094 §3).
	CheckReviewedRevision = "reviewed_revision"
)

// Modes of a Config Policy revision (ADR-092 §1). A document without one is in
// ConfigPolicyReport.
const (
	ConfigPolicyReport  = "report"
	ConfigPolicyEnforce = "enforce"
)

// Bounds of Config Policies (ADR-089 §6).
const (
	MaxConfigPolicies      = 20
	MaxConfigPolicyRules   = 20
	MaxConfigPolicyValues  = 32
	MaxConfigPolicyBytes   = 64 << 10
	maxConfigPolicyPathLen = 4096
)

var (
	ErrConfigPolicyNotFound         = errors.New("config policy not found")
	ErrConfigPolicyRevisionNotFound = errors.New("config policy revision not found")
	// ErrConfigPolicyLimit refuses one Config Policy more than a workspace may
	// have.
	ErrConfigPolicyLimit = fmt.Errorf("a workspace has at most %d config policies", MaxConfigPolicies)
)

var configPolicyItemTypes = []string{configv1.TypeFile, configv1.TypeDirectory, configv1.TypePackage,
	configv1.TypeService, configv1.TypeUser, configv1.TypeGroup}

// ConfigPolicy is a named list of immutable numbered revisions of rules
// (ADR-089 §1).
type ConfigPolicy struct {
	ID             ID                 `json:"id"`
	WorkspaceID    domain.WorkspaceID `json:"workspaceId"`
	Name           string             `json:"name"`
	LatestRevision uint64             `json:"latestRevision"`
	CreatedAt      time.Time          `json:"createdAt"`
	CreatedBy      int                `json:"createdBy"`
}

// ConfigPolicyRevision is one revision of a Config Policy. It is never edited.
type ConfigPolicyRevision struct {
	PolicyID    ID                 `json:"policyId"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Number      uint64             `json:"number"`
	// Mode is ConfigPolicyReport or ConfigPolicyEnforce. It is stored beside the
	// document, so that it is known even if the document cannot be read.
	Mode string `json:"mode"`
	// Document is the canonical form and SHA256 its digest in hexadecimal.
	Document  json.RawMessage `json:"document,omitempty" swaggertype:"object"`
	SHA256    string          `json:"sha256"`
	CreatedAt time.Time       `json:"createdAt"`
	CreatedBy int             `json:"createdBy"`
}

// ConfigPolicyDocument is what a revision declares.
type ConfigPolicyDocument struct {
	// Mode says whether a violation only reports or also stops a change; absent,
	// it reports.
	Mode string `json:"mode,omitempty"`
	// Scope limits the revision to some Hosts; absent, it covers every Host.
	Scope *ConfigPolicyScope `json:"scope,omitempty"`
	Rules []ConfigPolicyRule `json:"rules"`
}

// ConfigPolicyRule is one rule. Check says which parameter it takes.
type ConfigPolicyRule struct {
	ID    string   `json:"id"`
	Check string   `json:"check"`
	Types []string `json:"types,omitempty"`
	Paths []string `json:"paths,omitempty"`
	Limit *int     `json:"limit,omitempty"`
	// MinApprovers is the optional parameter of reviewed_revision; absent, 1.
	MinApprovers *int `json:"minApprovers,omitempty"`
}

// ParsedConfigPolicy is an accepted document.
type ParsedConfigPolicy struct {
	Document  ConfigPolicyDocument
	Canonical []byte
	SHA256    string
}

// ConfigPolicyRepository stores Config Policies and their immutable revisions.
// Every write is audited.
type ConfigPolicyRepository interface {
	// CreateConfigPolicy stores a Config Policy with its first revision. It
	// refuses with ErrConfigPolicyLimit at MaxConfigPolicies.
	CreateConfigPolicy(ctx context.Context, policy *ConfigPolicy, first *ConfigPolicyRevision) error
	// PublishConfigPolicyRevision adds the revision numbered one above the
	// latest; revision.Number says which. A stale number is ErrConflict.
	PublishConfigPolicyRevision(ctx context.Context, revision *ConfigPolicyRevision) error
	// GetConfigPolicy finds a Config Policy by ID or name.
	GetConfigPolicy(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*ConfigPolicy, error)
	// ListConfigPolicies returns Config Policies ordered by ID, after the given ID.
	ListConfigPolicies(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]ConfigPolicy, error)
	GetConfigPolicyRevision(ctx context.Context, workspaceID domain.WorkspaceID, policyID ID, number uint64) (*ConfigPolicyRevision, error)
	// ListConfigPolicyRevisions returns revisions by number, after the given one.
	ListConfigPolicyRevisions(ctx context.Context, workspaceID domain.WorkspaceID, policyID ID, after uint64, limit int) ([]ConfigPolicyRevision, error)
	// DeleteConfigPolicy removes a Config Policy and its revisions, if its
	// latest revision is expected.
	DeleteConfigPolicy(ctx context.Context, workspaceID domain.WorkspaceID, id ID, expected uint64) error
	// RecordConfigPolicyDecision stores a decision that allowed nothing to be
	// written with it, such as a blocked one, which it also audits. An
	// identical decision is stored once.
	RecordConfigPolicyDecision(ctx context.Context, decision *ConfigPolicyDecision) error
	// ListConfigPolicyDecisions returns the decisions about an assignment,
	// newest first.
	ListConfigPolicyDecisions(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID, limit int) ([]ConfigPolicyDecision, error)
}

// NewConfigPolicy builds a Config Policy and its first revision.
func NewConfigPolicy(workspaceID domain.WorkspaceID, name string, parsed *ParsedConfigPolicy, actor int, now time.Time) (*ConfigPolicy, *ConfigPolicyRevision, error) {
	if err := ValidateConfigurationName(name); err != nil {
		return nil, nil, err
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, nil, err
	}
	policy := &ConfigPolicy{ID: id, WorkspaceID: workspaceID, Name: name, LatestRevision: 1, CreatedAt: now.UTC(), CreatedBy: actor}
	return policy, NewConfigPolicyRevision(workspaceID, id, 1, parsed, actor, now), nil
}

// NewConfigPolicyRevision builds one revision from a parsed document.
func NewConfigPolicyRevision(workspaceID domain.WorkspaceID, policyID ID, number uint64, parsed *ParsedConfigPolicy, actor int, now time.Time) *ConfigPolicyRevision {
	mode := parsed.Document.Mode
	if mode == "" {
		mode = ConfigPolicyReport
	}
	return &ConfigPolicyRevision{PolicyID: policyID, WorkspaceID: workspaceID, Number: number, Mode: mode,
		Document: parsed.Canonical, SHA256: parsed.SHA256, CreatedAt: now.UTC(), CreatedBy: actor}
}

// ParseConfigPolicyDocument reads one YAML or JSON document as strictly as a
// Configuration (ADR-077 §2, ADR-089 §2) and returns its canonical form. An
// error names rules and fields, never a submitted value.
func ParseConfigPolicyDocument(data []byte) (*ParsedConfigPolicy, error) {
	if len(data) > MaxConfigPolicyBytes {
		return nil, invalidConfigPolicy("the document exceeds %d bytes", MaxConfigPolicyBytes)
	}
	if !utf8.Valid(data) {
		return nil, invalidConfigPolicy("the document is not valid UTF-8")
	}
	converted := &yamlConverter{}
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(data) {
		if refuseRepeatedKeys(data) != nil {
			return nil, invalidConfigPolicy("an object names a key twice or is nested too deeply")
		}
		converted.out.Write(data)
	} else if err := converted.read(data); err != nil {
		return nil, err
	}
	if converted.standIn {
		return nil, invalidConfigPolicy("a value is not a string, whole number or boolean; quote strings")
	}
	text := converted.out.Bytes()

	parsed := &ParsedConfigPolicy{}
	var shape any
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parsed.Document); err != nil || json.Unmarshal(text, &shape) != nil ||
		!exactFields(shape, reflect.TypeFor[ConfigPolicyDocument]()) {
		return nil, invalidConfigPolicy("the document has an unknown field or a value of the wrong type")
	}
	if err := parsed.Document.validate(); err != nil {
		return nil, err
	}
	var err error
	if parsed.Canonical, err = canonicalJSON(text); err != nil {
		return nil, invalidConfigPolicy("numbers must be whole")
	}
	digest := sha256.Sum256(parsed.Canonical)
	parsed.SHA256 = hex.EncodeToString(digest[:])
	return parsed, nil
}

func invalidConfigPolicy(format string, args ...any) error {
	return fmt.Errorf("%w: invalid config policy: "+format, append([]any{domain.ErrInvalidInput}, args...)...)
}

func (d ConfigPolicyDocument) validate() error {
	if len(d.Rules) < 1 || len(d.Rules) > MaxConfigPolicyRules {
		return invalidConfigPolicy("a revision has 1 to %d rules", MaxConfigPolicyRules)
	}
	switch d.Mode {
	case "", ConfigPolicyReport, ConfigPolicyEnforce:
	default:
		return invalidConfigPolicy("mode is %s or %s", ConfigPolicyReport, ConfigPolicyEnforce)
	}
	if d.Scope != nil {
		if err := d.Scope.validate(); err != nil {
			return invalidConfigPolicy("scope: %w", err)
		}
	}
	seen := map[string]bool{}
	for i, rule := range d.Rules {
		if !stepIDPattern.MatchString(rule.ID) || seen[rule.ID] {
			return invalidConfigPolicy("rule %d needs an id of a-z, 0-9, '_' and '-' that no other rule has", i+1)
		}
		seen[rule.ID] = true
		if err := rule.validate(); err != nil {
			return invalidConfigPolicy("rule %q: %w", rule.ID, err)
		}
	}
	return nil
}

// validate checks that the rule has the parameter of its check and no other.
func (r ConfigPolicyRule) validate() error {
	var wants string
	switch r.Check {
	case CheckForbiddenItemType:
		wants = "types"
	case CheckForbiddenPath:
		wants = "paths"
	case CheckMaxTargets, CheckMaxBatchSize:
		wants = "limit"
	case CheckNoWorldWritable, CheckNoEnforce, CheckReviewedRevision:
	default:
		return fmt.Errorf("check is one of %s", strings.Join([]string{CheckForbiddenItemType, CheckForbiddenPath,
			CheckNoWorldWritable, CheckMaxTargets, CheckMaxBatchSize, CheckNoEnforce, CheckReviewedRevision}, ", "))
	}
	if r.MinApprovers != nil {
		if r.Check != CheckReviewedRevision {
			return fmt.Errorf("%s takes no minApprovers", r.Check)
		}
		if *r.MinApprovers < 1 || *r.MinApprovers > MaxConfigReviewers {
			return fmt.Errorf("minApprovers is from 1 to %d", MaxConfigReviewers)
		}
	}
	for name, given := range map[string]bool{"types": r.Types != nil, "paths": r.Paths != nil, "limit": r.Limit != nil} {
		if given != (name == wants) {
			if wants == "" {
				return fmt.Errorf("%s takes no parameter", r.Check)
			}
			return fmt.Errorf("%s takes %s and no other parameter", r.Check, wants)
		}
	}
	switch wants {
	case "types":
		return validateRuleValues("types", r.Types, func(value string) bool { return slices.Contains(configPolicyItemTypes, value) },
			"one of "+strings.Join(configPolicyItemTypes, ", "))
	case "paths":
		return validateRuleValues("paths", r.Paths, func(value string) bool {
			return len(value) <= maxConfigPolicyPathLen && path.IsAbs(value) && path.Clean(value) == value && !strings.ContainsRune(value, 0)
		}, "an absolute path without '.', '..', '//' or a trailing '/'")
	case "limit":
		if *r.Limit < 1 || *r.Limit > MaxOperationTargets {
			return fmt.Errorf("limit is from 1 to %d", MaxOperationTargets)
		}
	}
	return nil
}

func validateRuleValues(name string, values []string, valid func(string) bool, want string) error {
	if len(values) < 1 || len(values) > MaxConfigPolicyValues {
		return fmt.Errorf("%s holds 1 to %d values", name, MaxConfigPolicyValues)
	}
	seen := map[string]bool{}
	for _, value := range values {
		if !valid(value) || seen[value] {
			return fmt.Errorf("each of %s is %s, named once", name, want)
		}
		seen[value] = true
	}
	return nil
}
