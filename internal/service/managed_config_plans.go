package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Requested plans of a Config Assignment (ADR-076 §5, ADR-078 §3). A plan
// observes the matched Hosts with config.observe; it changes none. Requesting
// one needs inventory:write and runs:execute, reading it inventory:read and
// operations:read, and what differs on a Host also runs:execute.

// ErrSecretPlanUnsupported: values cannot be delivered to an agent Host yet
// (ADR-079), and an item is never observed with a missing or default value.
var ErrSecretPlanUnsupported = fmt.Errorf("%w: planning a configuration with secret references on agent hosts is not supported yet", domain.ErrInvalidInput)

// States of a plan and of one of its Hosts.
const (
	ConfigPlanPending  = "pending"
	ConfigPlanComplete = "complete"
	// ConfigPlanExpired: output retention cleared a result, so the plan can no
	// longer be read in full or applied.
	ConfigPlanExpired = "expired"

	ConfigHostPending  = "pending"
	ConfigHostObserved = "observed"
	ConfigHostFailed   = "failed"
)

// errorClassInvalidResult: the Host's answer does not match what was asked.
const errorClassInvalidResult = "invalid_result"

var planFingerprint = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ConfigPlanView is a plan with what its Operations have found so far.
type ConfigPlanView struct {
	ID                resource.ID       `json:"id"`
	AssignmentID      resource.ID       `json:"assignmentId"`
	AssignmentVersion uint64            `json:"assignmentVersion"`
	ConfigurationID   resource.ID       `json:"configurationId"`
	Revision          uint64            `json:"revision"`
	DocumentSHA256    string            `json:"documentSha256"`
	CreatedAt         time.Time         `json:"createdAt"`
	CreatedBy         resource.ActorRef `json:"createdBy"`
	State             string            `json:"state"`
	// Hash covers every Host's results. It is set on a complete plan, for
	// callers who see the changes.
	Hash  string               `json:"hash,omitempty"`
	Hosts []ConfigPlanHostView `json:"hosts"`
}

// ConfigPlanHostView is what a plan found on one Host. Items is empty until the
// Host is observed, except for items in conflict.
type ConfigPlanHostView struct {
	HostID      resource.ID          `json:"hostId"`
	Name        string               `json:"name"`
	OperationID resource.ID          `json:"operationId,omitempty"`
	State       string               `json:"state"`
	ErrorClass  string               `json:"errorClass,omitempty"`
	Items       []ConfigPlanItemView `json:"items"`
}

// ConfigPlanItemView is one item on one Host (item provider contract §4).
type ConfigPlanItemView struct {
	ID        string                        `json:"id"`
	Type      string                        `json:"type"`
	Status    configv1.Status               `json:"status" swaggertype:"string" enums:"compliant,drifted,failed,not_run"`
	Error     *configv1.ItemError           `json:"error,omitempty" swaggertype:"object"`
	Changes   []configv1.Change             `json:"changes,omitempty" swaggertype:"array,object"`
	Truncated bool                          `json:"truncated,omitempty"`
	Conflicts []resource.ConfigPlanConflict `json:"conflicts,omitempty"`
	// Fingerprint binds an apply to what was observed.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// PlanConfigAssignment observes the Hosts an assignment matches now. It uses
// the assignment's stored environment confirmations (ADR-078 §3).
func (s *ManagedResourceService) PlanConfigAssignment(ctx context.Context, principal domain.Principal, ref string) (*ConfigPlanView, error) {
	if err := s.authorizeConfigurations(principal, domain.PermissionInventoryWrite, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	parsed, err := s.parsedRevision(ctx, principal.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	set, err := s.resolveTargets(ctx, principal.WorkspaceID, assignment.Targets)
	if err != nil {
		return nil, err
	}
	switch {
	case len(set.Matched) == 0:
		return nil, fmt.Errorf("%w: the target rule matches no hosts", domain.ErrInvalidInput)
	case len(set.Matched) > assignment.MaxTargets:
		return nil, fmt.Errorf("%w: the rule matches %d hosts, more than maxTargets %d", domain.ErrInvalidInput, len(set.Matched), assignment.MaxTargets)
	}
	ids, excluded, err := s.planHosts(ctx, assignment, parsed, set.Matched)
	if err != nil {
		return nil, err
	}
	conflicts, err := s.planConflicts(ctx, assignment, parsed, ids)
	if err != nil {
		return nil, err
	}
	var targets []resource.OperationTargetSpec
	if len(ids) > 0 {
		if targets, err = s.operationTargets(domain.WithConfirmedEnvironments(ctx, assignment.ConfirmEnvironment), principal.WorkspaceID, ids,
			resource.ConnectorAgent, resource.ConnectorSSH); err != nil {
			return nil, err
		}
	}
	plan, operations, err := s.newConfigPlan(principal, assignment, parsed, targets, conflicts)
	if err != nil {
		return nil, err
	}
	plan.Hosts = append(plan.Hosts, excluded...)
	if err := s.configurations.CreateConfigPlan(ctx, plan, operations); err != nil {
		return nil, err
	}
	return s.configPlanView(ctx, plan, true)
}

// planHosts returns the matched Hosts a plan observes. For a revision with
// secret references these are the Hosts an owner accepted, unchanged since; any
// other is recorded as excluded and gets nothing (ADR-079 §2).
func (s *ManagedResourceService) planHosts(ctx context.Context, assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	matched []resource.Host) ([]resource.ID, []resource.ConfigPlanHost, error) {
	var ids []resource.ID
	var excluded []resource.ConfigPlanHost
	for i := range matched {
		host := &matched[i]
		if len(parsed.SecretRefs) == 0 {
			ids = append(ids, host.Metadata.ID)
			continue
		}
		binding, connector, err := s.hostBindingAndConnector(ctx, host)
		if err != nil {
			return nil, nil, err
		}
		if !slices.Contains(assignment.AcceptedHosts, resource.AcceptedHost{HostID: host.Metadata.ID, Binding: binding}) {
			excluded = append(excluded, resource.ConfigPlanHost{Excluded: resource.ExcludedAcceptanceRequired,
				Target: resource.OperationTargetSpec{HostID: host.Metadata.ID, DisplayName: host.Metadata.Name}})
			continue
		}
		if connector != resource.ConnectorSSH {
			return nil, nil, ErrSecretPlanUnsupported
		}
		ids = append(ids, host.Metadata.ID)
	}
	return ids, excluded, nil
}

func (s *ManagedResourceService) parsedRevision(ctx context.Context, workspaceID int, assignment *resource.ConfigAssignment) (*resource.ParsedConfiguration, error) {
	revision, err := s.configurations.GetConfigurationRevision(ctx, workspaceID, assignment.ConfigurationID, assignment.Revision)
	if err != nil {
		return nil, err
	}
	parsed, err := resource.ParseConfigurationDocument(revision.Document)
	if err != nil {
		return nil, errors.New("read stored configuration revision")
	}
	return parsed, nil
}

// targetKeys maps each item's target to its ID.
func targetKeys(parsed *resource.ParsedConfiguration) (map[[2]string]string, error) {
	keys := make(map[[2]string]string, len(parsed.Document.Items))
	for _, item := range parsed.Document.Items {
		namespace, key, err := configv1.TargetKey(item)
		if err != nil {
			return nil, errors.New("read stored configuration revision")
		}
		keys[[2]string{namespace, key}] = item.ID
	}
	return keys, nil
}

// planConflicts finds, per Host, the items another assignment matching it also
// manages. A rule that cannot be resolved fails the plan: it is never taken as
// matching nothing. A rule matching more than its maxTargets still conflicts.
func (s *ManagedResourceService) planConflicts(ctx context.Context, planned *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	hostIDs []resource.ID) (map[resource.ID][]resource.ConfigPlanConflict, error) {
	own, err := targetKeys(parsed)
	if err != nil {
		return nil, err
	}
	conflicts := map[resource.ID][]resource.ConfigPlanConflict{}
	for after := resource.ID(""); ; {
		page, err := s.configurations.ListConfigAssignments(ctx, planned.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		for i := range page {
			other := &page[i]
			if other.ID == planned.ID {
				continue
			}
			otherParsed, err := s.parsedRevision(ctx, planned.WorkspaceID, other)
			if err != nil {
				return nil, err
			}
			theirs, err := targetKeys(otherParsed)
			if err != nil {
				return nil, err
			}
			var shared []resource.ConfigPlanConflict
			for key, itemID := range own {
				if otherItem, ok := theirs[key]; ok {
					shared = append(shared, resource.ConfigPlanConflict{ItemID: itemID, AssignmentID: other.ID, AssignmentName: other.Name, OtherItemID: otherItem})
				}
			}
			if len(shared) == 0 {
				continue
			}
			slices.SortFunc(shared, func(a, b resource.ConfigPlanConflict) int { return strings.Compare(a.ItemID, b.ItemID) })
			set, err := s.resolveTargets(ctx, planned.WorkspaceID, other.Targets)
			if err != nil {
				return nil, fmt.Errorf("resolve the targets of assignment %s, which manages the same items: %w", other.Name, err)
			}
			for j := range set.Matched {
				if id := set.Matched[j].Metadata.ID; slices.Contains(hostIDs, id) {
					conflicts[id] = append(conflicts[id], shared...)
				}
			}
		}
		if len(page) < resource.MaxPageSize {
			return conflicts, nil
		}
		after = page[len(page)-1].ID
	}
}

// newConfigPlan builds the plan and one config.observe Operation for each
// distinct set of items to observe, so a Host never receives an item in
// conflict. All share the plan's fingerprint key, which is stored only in
// their encrypted input.
func (s *ManagedResourceService) newConfigPlan(principal domain.Principal, assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	targets []resource.OperationTargetSpec, conflicts map[resource.ID][]resource.ConfigPlanConflict) (*resource.ConfigPlan, []*resource.Operation, error) {
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, nil, err
	}
	key := make([]byte, configv1.FingerprintKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, nil, fmt.Errorf("make the plan's fingerprint key: %w", err)
	}
	now := time.Now().UTC()
	actor := resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
	plan := &resource.ConfigPlan{ID: id, WorkspaceID: assignment.WorkspaceID, AssignmentID: assignment.ID, AssignmentVersion: assignment.ResourceVersion,
		ConfigurationID: assignment.ConfigurationID, Revision: assignment.Revision, DocumentSHA256: parsed.SHA256, CreatedAt: now, CreatedBy: actor}
	for _, item := range parsed.Document.Items {
		plan.Items = append(plan.Items, resource.ConfigPlanItem{ID: item.ID, Type: item.Type})
	}

	type group struct {
		items   []configv1.TaskItem
		targets []resource.OperationTargetSpec
		hosts   []int
	}
	var groups []*group
	byItems := map[string]*group{}
	for _, target := range targets {
		host := resource.ConfigPlanHost{Target: target, Conflicts: conflicts[target.HostID]}
		var items []configv1.TaskItem
		var names []string
		for _, item := range parsed.Document.Items {
			if !slices.ContainsFunc(host.Conflicts, func(c resource.ConfigPlanConflict) bool { return c.ItemID == item.ID }) {
				items = append(items, configv1.TaskItem{ID: item.ID, Type: item.Type, Spec: item.Spec})
				names = append(names, item.ID)
			}
		}
		plan.Hosts = append(plan.Hosts, host)
		if len(items) == 0 {
			continue
		}
		// An item ID holds no slash.
		signature := strings.Join(names, "/")
		g := byItems[signature]
		if g == nil {
			g = &group{items: items}
			byItems[signature] = g
			groups = append(groups, g)
		}
		g.targets = append(g.targets, target)
		g.hosts = append(g.hosts, len(plan.Hosts)-1)
	}

	operations := make([]*resource.Operation, 0, len(groups))
	for _, g := range groups {
		input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: g.items})
		if err != nil {
			return nil, nil, fmt.Errorf("encode %s input: %w", agentv1.TaskConfigObserve, err)
		}
		task := resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: input}
		operation, err := resource.NewOperation(assignment.WorkspaceID, actor, resource.OperationSpec{Targets: g.targets, Task: task}, now)
		if err != nil {
			return nil, nil, err
		}
		if operation.Spec.Task.NeedsApproval(s.approval, len(g.targets)) {
			ttl := s.approval.TTL
			if ttl <= 0 {
				ttl = time.Hour
			}
			if err := operation.RequireApproval(now.Add(ttl)); err != nil {
				return nil, nil, err
			}
		}
		for _, i := range g.hosts {
			plan.Hosts[i].OperationID = operation.ID
		}
		operations = append(operations, operation)
	}
	return plan, operations, nil
}

// GetConfigPlan reads a plan and what it has found. Without runs:execute the
// changes, messages, fingerprints and plan hash are left out.
func (s *ManagedResourceService) GetConfigPlan(ctx context.Context, principal domain.Principal, id resource.ID) (*ConfigPlanView, error) {
	if err := s.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	plan, err := s.configurations.GetConfigPlan(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	return s.configPlanView(ctx, plan, principal.Role.Allows(domain.PermissionRunsExecute))
}

func (s *ManagedResourceService) configPlanView(ctx context.Context, plan *resource.ConfigPlan, detailed bool) (*ConfigPlanView, error) {
	view := &ConfigPlanView{ID: plan.ID, AssignmentID: plan.AssignmentID, AssignmentVersion: plan.AssignmentVersion,
		ConfigurationID: plan.ConfigurationID, Revision: plan.Revision, DocumentSHA256: plan.DocumentSHA256,
		CreatedAt: plan.CreatedAt, CreatedBy: plan.CreatedBy, State: ConfigPlanComplete, Hosts: []ConfigPlanHostView{}}
	operations := map[resource.ID]*resource.Operation{}
	expired := false
	for _, host := range plan.Hosts {
		var target *resource.OperationTarget
		if host.OperationID != "" {
			operation := operations[host.OperationID]
			if operation == nil {
				var err error
				if operation, err = s.operations.GetOperation(ctx, plan.WorkspaceID, host.OperationID); err != nil {
					return nil, err
				}
				operations[host.OperationID] = operation
			}
			if !operation.IsTerminal() {
				view.State = ConfigPlanPending
			}
			for i := range operation.Status.Targets {
				if operation.Status.Targets[i].Spec.HostID == host.Target.HostID {
					target = &operation.Status.Targets[i]
				}
			}
			if target == nil {
				return nil, errors.New("a config plan Operation lacks one of its hosts")
			}
			expired = expired || target.OutputExpired
		}
		view.Hosts = append(view.Hosts, planHostView(plan, host, target))
	}
	if expired && view.State == ConfigPlanComplete {
		view.State = ConfigPlanExpired
	}
	if view.State == ConfigPlanComplete {
		hash, err := configPlanHash(plan, view.Hosts)
		if err != nil {
			return nil, err
		}
		view.Hash = hash
	}
	if !detailed {
		redactConfigPlan(view)
	}
	return view, nil
}

// planHostView reads one Host's result. target is nil when nothing was sent.
func planHostView(plan *resource.ConfigPlan, host resource.ConfigPlanHost, target *resource.OperationTarget) ConfigPlanHostView {
	view := ConfigPlanHostView{HostID: host.Target.HostID, Name: host.Target.DisplayName, OperationID: host.OperationID,
		State: ConfigHostObserved, Items: []ConfigPlanItemView{}}
	conflicts := map[string][]resource.ConfigPlanConflict{}
	for _, conflict := range host.Conflicts {
		conflicts[conflict.ItemID] = append(conflicts[conflict.ItemID], conflict)
	}
	if host.Excluded != "" {
		view.State, view.ErrorClass = ConfigHostFailed, host.Excluded
		return view
	}
	var observed []configv1.ItemResult
	var asked []resource.ConfigPlanItem
	for _, item := range plan.Items {
		if conflicts[item.ID] == nil {
			asked = append(asked, item)
		}
	}
	if target != nil {
		switch {
		case target.State == resource.TargetPending || target.State == resource.TargetRunning:
			view.State = ConfigHostPending
		case target.State != resource.TargetSucceeded:
			view.State, view.ErrorClass = ConfigHostFailed, strings.ToLower(string(target.State))
			if target.Result != nil && target.Result.ErrorClass != "" {
				view.ErrorClass = target.Result.ErrorClass
			}
		case target.OutputExpired:
		default:
			var ok bool
			if observed, ok = observedItems(target.Result, asked); !ok {
				view.State, view.ErrorClass = ConfigHostFailed, errorClassInvalidResult
			}
		}
	}
	next := 0
	for _, item := range plan.Items {
		entry := ConfigPlanItemView{ID: item.ID, Type: item.Type}
		switch {
		case conflicts[item.ID] != nil:
			entry.Status, entry.Error = configv1.StatusNotRun, &configv1.ItemError{Class: configv1.ClassConflict}
			entry.Conflicts = conflicts[item.ID]
		case next < len(observed):
			result := observed[next]
			next++
			entry.Status, entry.Error, entry.Changes = result.Status, result.Error, result.Changes
			entry.Truncated, entry.Fingerprint = result.Truncated, result.Fingerprint
		default:
			continue
		}
		view.Items = append(view.Items, entry)
	}
	return view
}

// observedItems decodes a config.observe output. The Host is not trusted: the
// output must answer exactly the items asked, in order, with a status observe
// can give.
func observedItems(result *resource.TargetResult, asked []resource.ConfigPlanItem) ([]configv1.ItemResult, bool) {
	var output configv1.TaskOutput
	if result == nil || json.Unmarshal([]byte(result.Output), &output) != nil || len(output.Items) != len(asked) {
		return nil, false
	}
	for i := range output.Items {
		item := &output.Items[i]
		if item.ID != asked[i].ID || item.Type != asked[i].Type {
			return nil, false
		}
		switch item.Status {
		case configv1.StatusCompliant, configv1.StatusDrifted:
			if !planFingerprint.MatchString(item.Fingerprint) || item.Error != nil {
				return nil, false
			}
		case configv1.StatusFailed, configv1.StatusNotRun:
			if item.Error == nil || (item.Fingerprint != "" && !planFingerprint.MatchString(item.Fingerprint)) {
				return nil, false
			}
			item.Error.Class = knownItemClass(item.Error.Class)
		default:
			return nil, false
		}
	}
	output.Bound()
	return output.Items, true
}

// knownItemClass shows a class outside the closed set as internal (item
// provider contract §5).
func knownItemClass(class configv1.ErrorClass) configv1.ErrorClass {
	switch class {
	case configv1.ClassInvalidSpec, configv1.ClassUnsupportedItem, configv1.ClassUnsupportedPlatform, configv1.ClassNotAllowed,
		configv1.ClassPermissionDenied, configv1.ClassPreconditionFailed, configv1.ClassConflict, configv1.ClassStalePlan,
		configv1.ClassSecretUnavailable, configv1.ClassInsufficientResources, configv1.ClassIOError, configv1.ClassVerificationFailed,
		configv1.ClassTimedOut, configv1.ClassCancelled, configv1.ClassInternal:
		return class
	}
	return configv1.ClassInternal
}

// configPlanHash digests what was planned and found. Hosts are in plan order,
// which is fixed when the plan is stored.
func configPlanHash(plan *resource.ConfigPlan, hosts []ConfigPlanHostView) (string, error) {
	encoded, err := json.Marshal(struct {
		Plan  *resource.ConfigPlan
		Hosts []ConfigPlanHostView
	}{plan, hosts})
	if err != nil {
		return "", fmt.Errorf("encode config plan: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

// redactConfigPlan keeps statuses and error classes (ADR-078 §3).
func redactConfigPlan(view *ConfigPlanView) {
	view.Hash = ""
	for i := range view.Hosts {
		for j := range view.Hosts[i].Items {
			item := &view.Hosts[i].Items[j]
			item.Changes, item.Fingerprint, item.Truncated = nil, "", false
			if item.Error != nil {
				item.Error = &configv1.ItemError{Class: item.Error.Class}
			}
		}
	}
}

// withoutPlanKey removes a configuration task's fingerprint key, which is never
// shown (item provider contract §2), from an Operation about to leave the
// service. The stored Operation is not changed.
func withoutPlanKey(op *resource.Operation) *resource.Operation {
	if op == nil {
		return nil
	}
	definition, err := op.Spec.Task.Definition()
	if err != nil || !definition.ConfigItems {
		return op
	}
	shown := *op
	shown.Spec.Task.Input = nil
	var input map[string]json.RawMessage
	if json.Unmarshal(op.Spec.Task.Input, &input) == nil {
		delete(input, "fingerprintKey")
		if encoded, err := json.Marshal(input); err == nil {
			shown.Spec.Task.Input = encoded
		}
	}
	return &shown
}
