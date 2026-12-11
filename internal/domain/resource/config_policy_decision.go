package resource

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Paths on which enforcing Config Policies decide (ADR-092 §3).
const (
	ConfigPolicyPathApply           = "manual_apply"
	ConfigPolicyPathApproval        = "approval"
	ConfigPolicyPathRolloutStart    = "rollout_start"
	ConfigPolicyPathRolloutApproval = "rollout_approval"
	ConfigPolicyPathRolloutResume   = "rollout_resume"
	ConfigPolicyPathRolloutBatch    = "rollout_batch"
	ConfigPolicyPathWorkflowStart   = "workflow_start"
	ConfigPolicyPathWorkflowStep    = "workflow_step"
	ConfigPolicyPathEnforce         = "enforce_mode"
	ConfigPolicyPathCatalog         = "agent_catalog"
)

// Outcomes of a ConfigPolicyDecision.
const (
	ConfigPolicyAllowed = "allowed"
	ConfigPolicyBlocked = "blocked"
)

// MaxConfigPolicyDecisions is how many decisions of an assignment are kept
// (ADR-092 §5).
const MaxConfigPolicyDecisions = 100

// maxNamedRules bounds how many broken rules a refusal names.
const maxNamedRules = 5

// ErrConfigPolicyBlocked: an enforcing Config Policy revision blocks a Host
// that was to be changed, so nothing was sent.
var ErrConfigPolicyBlocked = errors.New("a config policy blocks this change")

// ConfigPolicyDecision records what the enforcing Config Policy revisions said
// about Hosts that were about to be changed (ADR-092 §5).
type ConfigPolicyDecision struct {
	ID                ID                 `json:"id"`
	WorkspaceID       domain.WorkspaceID `json:"workspaceId"`
	AssignmentID      ID                 `json:"assignmentId"`
	AssignmentVersion uint64             `json:"assignmentVersion"`
	// PlanID is empty for a catalog, which is made without a plan.
	PlanID    ID        `json:"planId,omitempty"`
	Path      string    `json:"path"`
	Outcome   string    `json:"outcome"`
	Actor     ActorRef  `json:"actor"`
	DecidedAt time.Time `json:"decidedAt"`
	// ConfigPolicyResult holds the enforcing revisions that covered a Host, and
	// their violations. A revision that is NotEvaluated blocked every Host.
	ConfigPolicyResult
	Hosts []ConfigPolicyDecisionHost `json:"hosts"`
}

// ConfigPolicyDecisionHost is a Host that was to be changed, in the
// environment it was in when decided.
type ConfigPolicyDecisionHost struct {
	HostID        ID     `json:"hostId"`
	Name          string `json:"name"`
	EnvironmentID int    `json:"environmentId"`
	Blocked       bool   `json:"blocked"`
}

// NewConfigPolicyDecision is a decision no revision was applied to yet. It
// allows every Host until Enforce blocks one.
func NewConfigPolicyDecision(path string, plan *ConfigPlan, actor ActorRef, hosts []Host, now time.Time) (*ConfigPolicyDecision, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	decision := &ConfigPolicyDecision{ID: id, WorkspaceID: plan.WorkspaceID, AssignmentID: plan.AssignmentID,
		AssignmentVersion: plan.AssignmentVersion, PlanID: plan.ID, Path: path, Outcome: ConfigPolicyAllowed,
		Actor: actor, DecidedAt: now.UTC(), ConfigPolicyResult: *NewConfigPolicyResult()}
	for i := range hosts {
		decision.Hosts = append(decision.Hosts, ConfigPolicyDecisionHost{HostID: hosts[i].Metadata.ID,
			Name: hosts[i].Metadata.Name, EnvironmentID: hosts[i].Metadata.EnvironmentID})
	}
	slices.SortFunc(decision.Hosts, func(a, b ConfigPolicyDecisionHost) int { return cmp.Compare(a.HostID, b.HostID) })
	return decision, nil
}

// Enforce applies the latest revision of a Config Policy. A revision that only
// reports, or whose scope holds none of the Hosts, adds nothing. An enforcing
// revision that cannot be read blocks every Host (ADR-092 §4).
func (d *ConfigPolicyDecision) Enforce(policy *ConfigPolicy, revision *ConfigPolicyRevision, items []configv1.Item, review *ConfigReview, assignment ConfigAssignmentSpec) {
	if revision.Mode != ConfigPolicyEnforce {
		return
	}
	var scope *ConfigPolicyScope
	if parsed, err := ParseConfigPolicyDocument(revision.Document); err == nil {
		scope = parsed.Document.Scope
	}
	var covered []int
	for i, host := range d.Hosts {
		if scope.Holds(host.HostID, host.EnvironmentID) {
			covered = append(covered, i)
		}
	}
	if len(covered) == 0 {
		return
	}
	before := d.TotalViolations
	d.Evaluate(policy, revision, items, review, assignment)
	if d.TotalViolations == before && !d.Policies[len(d.Policies)-1].NotEvaluated {
		return
	}
	d.Outcome = ConfigPolicyBlocked
	for _, i := range covered {
		d.Hosts[i].Blocked = true
	}
}

// BlockedHosts counts the Hosts the decision blocks.
func (d *ConfigPolicyDecision) BlockedHosts() int {
	blocked := 0
	for _, host := range d.Hosts {
		if host.Blocked {
			blocked++
		}
	}
	return blocked
}

// Blocks says whether the decision blocks the Host. A nil decision blocks none.
func (d *ConfigPolicyDecision) Blocks(hostID ID) bool {
	return d != nil && slices.ContainsFunc(d.Hosts, func(h ConfigPolicyDecisionHost) bool { return h.HostID == hostID && h.Blocked })
}

// BrokenRules names the Config Policies, revisions and rules that block.
func (d *ConfigPolicyDecision) BrokenRules() string {
	var named []string
	add := func(text string) {
		if !slices.Contains(named, text) {
			named = append(named, text)
		}
	}
	for _, policy := range d.Policies {
		if policy.NotEvaluated {
			add(fmt.Sprintf("policy %q revision %d cannot be read, so it blocks every host", policy.Name, policy.Revision))
		}
	}
	for _, v := range d.Violations {
		add(fmt.Sprintf("policy %q revision %d rule %q", v.Name, v.Revision, v.RuleID))
	}
	if len(named) > maxNamedRules {
		named = append(named[:maxNamedRules], fmt.Sprintf("%d more", len(named)-maxNamedRules))
	}
	return strings.Join(named, "; ")
}

// Digest is equal for decisions that say the same: same assignment version,
// path, revisions, Hosts and outcome. Such a decision is stored once.
func (d *ConfigPolicyDecision) Digest() (string, error) {
	data, err := json.Marshal(struct {
		Version  uint64
		Path     string
		Outcome  string
		Policies []ConfigPolicyEvaluation
		Hosts    []ConfigPolicyDecisionHost
	}{d.AssignmentVersion, d.Path, d.Outcome, d.Policies, d.Hosts})
	if err != nil {
		return "", fmt.Errorf("encode config policy decision: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
