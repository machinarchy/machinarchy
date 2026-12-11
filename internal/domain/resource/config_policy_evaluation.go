package resource

import (
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// MaxConfigPolicyViolations is the most violations stored for one plan
// (ADR-089 §6).
const MaxConfigPolicyViolations = 100

// ConfigPolicyResult is what the Config Policies said about one plan (ADR-089
// §3). It is stored beside the plan, never in it, so that it stays outside the
// plan hash. It changes nothing else.
type ConfigPolicyResult struct {
	Policies []ConfigPolicyEvaluation `json:"policies"`
	// Violations holds at most MaxConfigPolicyViolations; TotalViolations
	// counts them all.
	Violations      []ConfigPolicyViolation `json:"violations"`
	TotalViolations int                     `json:"totalViolations"`
}

// ConfigPolicyEvaluation is one Config Policy revision the plan was checked
// against.
type ConfigPolicyEvaluation struct {
	PolicyID ID     `json:"policyId"`
	Name     string `json:"name"`
	Revision uint64 `json:"revision"`
	// NotEvaluated: the stored revision could not be read, so none of its
	// rules were checked.
	NotEvaluated bool `json:"notEvaluated,omitempty"`
}

// ConfigPolicyViolation names a broken rule. It holds no value from the
// Configuration and no free text.
type ConfigPolicyViolation struct {
	PolicyID ID     `json:"policyId"`
	Name     string `json:"name"`
	Revision uint64 `json:"revision"`
	RuleID   string `json:"ruleId"`
	Check    string `json:"check"`
	// ItemID is empty for a rule about the assignment.
	ItemID string `json:"itemId,omitempty"`
}

// NewConfigPolicyResult is a result of a plan no Config Policy was checked
// against yet.
func NewConfigPolicyResult() *ConfigPolicyResult {
	return &ConfigPolicyResult{Policies: []ConfigPolicyEvaluation{}, Violations: []ConfigPolicyViolation{}}
}

// Evaluate checks a stored revision of policy against the planned items, the
// review of their configuration revision and the assignment as planned, and adds what it finds. It reads only what is
// declared: no Host, symbolic link or secret value.
func (r *ConfigPolicyResult) Evaluate(policy *ConfigPolicy, revision *ConfigPolicyRevision, items []configv1.Item, review *ConfigReview, assignment ConfigAssignmentSpec) {
	evaluation := ConfigPolicyEvaluation{PolicyID: policy.ID, Name: policy.Name, Revision: revision.Number}
	parsed, err := ParseConfigPolicyDocument(revision.Document)
	if err != nil {
		// For example a check this version does not know, after a downgrade.
		evaluation.NotEvaluated = true
		r.Policies = append(r.Policies, evaluation)
		return
	}
	r.Policies = append(r.Policies, evaluation)
	add := func(rule ConfigPolicyRule, itemID string) {
		r.TotalViolations++
		if len(r.Violations) < MaxConfigPolicyViolations {
			r.Violations = append(r.Violations, ConfigPolicyViolation{PolicyID: policy.ID, Name: policy.Name, Revision: revision.Number,
				RuleID: rule.ID, Check: rule.Check, ItemID: itemID})
		}
	}
	for _, rule := range parsed.Document.Rules {
		switch rule.Check {
		case CheckMaxTargets:
			if assignment.MaxTargets > *rule.Limit {
				add(rule, "")
			}
		case CheckMaxBatchSize:
			if assignment.MaxBatchSize == 0 || assignment.MaxBatchSize > *rule.Limit {
				add(rule, "")
			}
		case CheckNoEnforce:
			if assignment.Mode == ModeEnforce {
				add(rule, "")
			}
		case CheckReviewedRevision:
			if review == nil || len(review.Approvers) < rule.minApprovers() {
				add(rule, "")
			}
		default:
			for _, item := range items {
				if rule.breaks(item) {
					add(rule, item.ID)
				}
			}
		}
	}
}

// minApprovers is the number a reviewed_revision rule asks for.
func (r ConfigPolicyRule) minApprovers() int {
	if r.MinApprovers == nil {
		return 1
	}
	return *r.MinApprovers
}

// breaks says whether an item breaks a rule about items.
func (r ConfigPolicyRule) breaks(item configv1.Item) bool {
	if r.Check == CheckForbiddenItemType {
		return slices.Contains(r.Types, item.Type)
	}
	if item.Type != configv1.TypeFile && item.Type != configv1.TypeDirectory {
		return false
	}
	var spec struct {
		Path string  `json:"path"`
		Mode *string `json:"mode"`
	}
	// The items are of an accepted document, so their specs decode.
	if json.Unmarshal(item.Spec, &spec) != nil {
		return false
	}
	switch r.Check {
	case CheckForbiddenPath:
		declared := path.Clean(spec.Path)
		return slices.ContainsFunc(r.Paths, func(forbidden string) bool {
			// By whole segments: /etc/ssh does not cover /etc/sshd.
			return declared == forbidden || strings.HasPrefix(declared, strings.TrimSuffix(forbidden, "/")+"/")
		})
	case CheckNoWorldWritable:
		if spec.Mode == nil {
			return false
		}
		mode, err := strconv.ParseUint(*spec.Mode, 8, 32)
		return err == nil && mode&0o002 != 0
	}
	return false
}
