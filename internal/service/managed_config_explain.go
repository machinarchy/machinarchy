package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Bounds of one explanation.
const (
	// maxExplainEntries bounds the assignments read for a Host, and the Hosts
	// listed for an item.
	maxExplainEntries = 200
	// maxExplainPlans is how far back the last plan of a Host is searched.
	maxExplainPlans = 20
	// maxExplainEvents is the number of audit events listed per assignment.
	maxExplainEvents = 20
)

// Where an ExplainReason comes from.
const (
	ExplainFromAssignment  = "assignment"
	ExplainFromCheck       = "check"
	ExplainFromPlan        = "plan"
	ExplainFromApply       = "apply"
	ExplainFromEnforcement = "enforcement"
)

// Classes of reasons that are not an error class of a result.
const (
	// ExplainNotMatched: the assignment's rule no longer matches the Host.
	ExplainNotMatched = "not_matched"
	// ExplainTargetsUnresolved: the rule cannot be resolved, so whether it
	// matches is not known.
	ExplainTargetsUnresolved = "targets_unresolved"
	ExplainNotPlanned        = "not_planned"
	ExplainOutputExpired     = "output_expired"
	ExplainCheckRefused      = "check_refused"
	ExplainPendingApproval   = "pending_approval"
	ExplainSuspended         = "suspended"
	ExplainPaused            = "paused"
)

// Explanation answers why a Host, or one configuration item, is as it is: what
// is desired, what was last observed and applied, by whom, and why anything was
// skipped or failed. Each entry is one assignment on one Host.
type Explanation struct {
	// HostID is set when a Host is explained, ItemID when an item is.
	HostID resource.ID `json:"hostId,omitempty"`
	ItemID string      `json:"itemId,omitempty"`
	// AuditIncluded says the caller may read the audit trail, so assignments
	// carry their events.
	AuditIncluded bool           `json:"auditIncluded"`
	Entries       []ExplainEntry `json:"entries"`
	// Truncated: more assignments or Hosts exist than are listed.
	Truncated bool `json:"truncated,omitempty"`
}

// ExplainEntry is one assignment on one Host.
type ExplainEntry struct {
	HostID     resource.ID       `json:"hostId"`
	HostName   string            `json:"hostName"`
	Assignment ExplainAssignment `json:"assignment"`
	// Revision is the one the assignment pins now; LastPlan and LastApply say
	// which one they used.
	Revision ExplainRevision `json:"revision"`
	// Matched: the assignment's rule matches the Host now.
	Matched bool `json:"matched"`
	// Desired are the items of Revision, secret references and never values.
	// It is empty for a caller who may not read the text (ADR-132 §4):
	// TextHidden is then set, and Items says what they are about.
	Desired    []configv1.Item           `json:"desired" swaggertype:"array,object"`
	TextHidden bool                      `json:"textHidden,omitempty"`
	Items      []resource.ConfigItemName `json:"itemNames,omitempty"`
	// LastPlan holds what was last observed on the Host.
	LastPlan  *ExplainPlan    `json:"lastPlan,omitempty"`
	LastApply *ExplainApply   `json:"lastApply,omitempty"`
	Reasons   []ExplainReason `json:"reasons"`
}

// ExplainAssignment is the assignment of an entry and who last changed it.
type ExplainAssignment struct {
	ID        resource.ID `json:"id"`
	Name      string      `json:"name"`
	Mode      string      `json:"mode"`
	Version   uint64      `json:"version"`
	UpdatedAt time.Time   `json:"updatedAt"`
	UpdatedBy int         `json:"updatedBy"`
	// Events are the newest audit events of the assignment, newest first.
	Events []domain.AuditEvent `json:"events,omitempty"`
}

// ExplainRevision identifies a Configuration revision and who published it.
type ExplainRevision struct {
	ConfigurationID resource.ID `json:"configurationId"`
	Number          uint64      `json:"number"`
	SHA256          string      `json:"sha256"`
	CreatedAt       time.Time   `json:"createdAt"`
	CreatedBy       int         `json:"createdBy"`
	// Source is the publisher's claim of the commit, if one was made.
	Source *resource.ConfigSource `json:"source,omitempty"`
	// Review is the publisher's claim of who reviewed it, if one was made.
	Review *resource.ConfigReview `json:"review,omitempty"`
}

// ExplainPlan is the newest plan that includes the Host.
type ExplainPlan struct {
	ID        resource.ID        `json:"id"`
	Revision  uint64             `json:"revision"`
	CreatedAt time.Time          `json:"createdAt"`
	CreatedBy resource.ActorRef  `json:"createdBy"`
	Host      ConfigPlanHostView `json:"host"`
}

// ExplainApply is the newest apply that targets the Host.
type ExplainApply struct {
	PlanID    resource.ID         `json:"planId"`
	Revision  uint64              `json:"revision"`
	CreatedAt time.Time           `json:"createdAt"`
	CreatedBy resource.ActorRef   `json:"createdBy"`
	Host      ConfigApplyHostView `json:"host"`
}

// ExplainReason says why something was skipped, failed or is held back. ItemID
// is empty when it concerns the whole Host.
type ExplainReason struct {
	Source string `json:"source"`
	ItemID string `json:"itemId,omitempty"`
	Class  string `json:"class"`
	// Message is left out for callers without runs:execute when it comes from
	// the Host.
	Message string `json:"message,omitempty"`
	// BlockedBy lists the dependencies that stopped a skipped item.
	BlockedBy []string `json:"blockedBy,omitempty"`
}

// ExplainHost explains every assignment that matches a Host now, or planned or
// applied on it. Without runs:execute the changes and messages are left out.
func (s *ConfigReportService) ExplainHost(ctx context.Context, principal domain.Principal, hostID resource.ID) (*Explanation, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, hostID)
	if err != nil {
		return nil, err
	}
	result := &Explanation{HostID: hostID, AuditIncluded: s.explainsAudit(principal), Entries: []ExplainEntry{}}
	limit := resource.PageLimit(0)
	var after resource.ID
	for seen := 0; ; {
		page, err := s.configurations.ListConfigAssignments(ctx, principal.WorkspaceID, after, limit)
		if err != nil {
			return nil, err
		}
		for i := range page {
			after = page[i].ID
			if seen == maxExplainEntries {
				result.Truncated = true
				return result, nil
			}
			seen++
			source, err := s.explainSource(ctx, &page[i])
			if err != nil {
				return nil, err
			}
			entry, err := s.explainEntry(ctx, principal, source, hostID, host.Metadata.Name, "")
			if err != nil {
				return nil, err
			}
			// An unresolved rule is never taken as not matching.
			if !entry.Matched && entry.LastPlan == nil && entry.LastApply == nil && source.unresolved == nil {
				continue
			}
			if result.AuditIncluded {
				if entry.Assignment.Events, err = s.assignmentEvents(ctx, &page[i]); err != nil {
					return nil, err
				}
			}
			result.Entries = append(result.Entries, *entry)
		}
		if len(page) < limit {
			return result, nil
		}
	}
}

// ExplainConfigItem explains one item of an assignment on each Host the
// assignment matches now or last planned.
func (s *ConfigReportService) ExplainConfigItem(ctx context.Context, principal domain.Principal, ref, itemID string) (*Explanation, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	source, err := s.explainSource(ctx, assignment)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(source.items, func(item configv1.Item) bool { return item.ID == itemID }) {
		return nil, resource.ErrConfigItemNotFound
	}
	result := &Explanation{ItemID: itemID, AuditIncluded: s.explainsAudit(principal), Entries: []ExplainEntry{}}
	names := map[resource.ID]string{}
	for id, name := range source.matched {
		names[id] = name
	}
	if len(source.plans) > 0 {
		for _, host := range source.plans[0].Hosts {
			if _, ok := names[host.Target.HostID]; !ok {
				names[host.Target.HostID] = host.Target.DisplayName
			}
		}
	}
	ids := make([]resource.ID, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b resource.ID) int {
		if c := strings.Compare(names[a], names[b]); c != 0 {
			return c
		}
		return strings.Compare(string(a), string(b))
	})
	if len(ids) > maxExplainEntries {
		ids, result.Truncated = ids[:maxExplainEntries], true
	}
	var events []domain.AuditEvent
	if result.AuditIncluded {
		if events, err = s.assignmentEvents(ctx, assignment); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		entry, err := s.explainEntry(ctx, principal, source, id, names[id], itemID)
		if err != nil {
			return nil, err
		}
		entry.Assignment.Events = events
		result.Entries = append(result.Entries, *entry)
	}
	return result, nil
}

func (s *ConfigReportService) explainsAudit(principal domain.Principal) bool {
	return s.auditTrail != nil && authorizeAuditRead(principal) == nil
}

func (s *ConfigReportService) assignmentEvents(ctx context.Context, assignment *resource.ConfigAssignment) ([]domain.AuditEvent, error) {
	return s.auditTrail.ListAuditEvents(ctx, assignment.WorkspaceID, domain.AuditFilter{
		TargetType: domain.AuditTargetAssignment, TargetID: string(assignment.ID), Limit: maxExplainEvents})
}

// explainSource is what every entry of one assignment is built from.
type explainSource struct {
	assignment *resource.ConfigAssignment
	revision   ExplainRevision
	items      []configv1.Item
	// matched maps the Hosts the rule matches now to their names; unresolved
	// says why the rule could not be resolved.
	matched    map[resource.ID]string
	unresolved error
	plans      []resource.ConfigPlan // newest first
	views      map[resource.ID]*ConfigPlanView
	drift      *ConfigDriftView // nil when the store keeps no drift checks
}

func (s *ConfigReportService) explainSource(ctx context.Context, assignment *resource.ConfigAssignment) (*explainSource, error) {
	workspace := assignment.WorkspaceID
	revision, err := s.configurations.GetConfigurationRevision(ctx, workspace, assignment.ConfigurationID, assignment.Revision)
	if err != nil {
		return nil, err
	}
	parsed, err := resource.ParseConfigurationDocument(revision.Document)
	if err != nil {
		return nil, errors.New("read stored configuration revision")
	}
	source := &explainSource{assignment: assignment, items: parsed.Document.Items,
		revision: ExplainRevision{ConfigurationID: revision.ConfigurationID, Number: revision.Number, SHA256: revision.SHA256,
			CreatedAt: revision.CreatedAt, CreatedBy: revision.CreatedBy, Source: revision.Source, Review: revision.Review},
		matched: map[resource.ID]string{}, views: map[resource.ID]*ConfigPlanView{}}
	if set, err := s.targets.resolveTargets(ctx, workspace, assignment.Targets); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		source.unresolved = err
	} else {
		for _, host := range set.Matched {
			source.matched[host.Metadata.ID] = host.Metadata.Name
		}
	}
	if source.plans, err = s.configurations.ListConfigPlans(ctx, workspace, assignment.ID, maxExplainPlans); err != nil {
		return nil, err
	}
	if s.reconciliations != nil {
		if source.drift, err = s.driftService.assignmentDrift(ctx, assignment, 1); err != nil {
			return nil, err
		}
	}
	return source, nil
}

// explainEntry builds the entry of one Host. itemID, when set, limits it to
// that item and to what concerns the whole Host.
func (s *ConfigReportService) explainEntry(ctx context.Context, principal domain.Principal, source *explainSource,
	hostID resource.ID, name, itemID string) (*ExplainEntry, error) {
	assignment := source.assignment
	detailed := principal.Role.Allows(domain.PermissionRunsExecute)
	entry := &ExplainEntry{HostID: hostID, HostName: name, Revision: source.revision, Desired: []configv1.Item{}, Reasons: []ExplainReason{},
		Assignment: ExplainAssignment{ID: assignment.ID, Name: assignment.Name, Mode: assignment.Mode,
			Version: assignment.ResourceVersion, UpdatedAt: assignment.UpdatedAt, UpdatedBy: assignment.UpdatedBy}}
	_, entry.Matched = source.matched[hostID]
	other := func(id string) bool { return itemID != "" && id != itemID }
	for _, item := range source.items {
		if !other(item.ID) {
			entry.Desired = append(entry.Desired, item)
		}
	}
	if !readsConfigTexts(principal) {
		entry.TextHidden, entry.Items, entry.Desired = true, itemNames(entry.Desired), []configv1.Item{}
	}
	reason := func(r ExplainReason) { entry.Reasons = append(entry.Reasons, r) }
	switch {
	case source.unresolved != nil:
		reason(ExplainReason{Source: ExplainFromAssignment, Class: ExplainTargetsUnresolved})
	case !entry.Matched:
		reason(ExplainReason{Source: ExplainFromAssignment, Class: ExplainNotMatched})
	}
	if err := s.explainPlan(ctx, source, entry, detailed, other); err != nil {
		return nil, err
	}
	if err := s.explainApply(ctx, source, entry, detailed, other); err != nil {
		return nil, err
	}
	if drift := source.drift; drift != nil {
		// A refused check made no plan, so nothing else would say why.
		if len(drift.History) > 0 && drift.History[0].Outcome == resource.ReconcileRefused {
			reason(ExplainReason{Source: ExplainFromCheck, Class: ExplainCheckRefused, Message: drift.Message})
		}
		for _, item := range drift.Suspended {
			if item.HostID == hostID && !other(item.ItemID) {
				reason(ExplainReason{Source: ExplainFromEnforcement, ItemID: item.ItemID, Class: ExplainSuspended, Message: item.Reason})
			}
		}
		now := time.Now()
		for _, pause := range drift.Pauses {
			if assignment.Mode == resource.ModeEnforce && pause.Active(now) && (pause.HostID == "" || pause.HostID == hostID) {
				reason(ExplainReason{Source: ExplainFromEnforcement, Class: ExplainPaused, Message: pause.Reason})
			}
		}
	}
	return entry, nil
}

func (s *ConfigReportService) explainPlan(ctx context.Context, source *explainSource, entry *ExplainEntry,
	detailed bool, other func(string) bool) error {
	for i := range source.plans {
		plan := &source.plans[i]
		if !slices.ContainsFunc(plan.Hosts, func(h resource.ConfigPlanHost) bool { return h.Target.HostID == entry.HostID }) {
			continue
		}
		view := source.views[plan.ID]
		if view == nil {
			var err error
			if view, err = s.reader.configPlanView(ctx, plan, detailed); err != nil {
				return err
			}
			source.views[plan.ID] = view
		}
		for _, host := range view.Hosts {
			if host.HostID != entry.HostID {
				continue
			}
			items := []ConfigPlanItemView{}
			for _, item := range host.Items {
				if other(item.ID) {
					continue
				}
				items = append(items, item)
				if item.Error != nil {
					entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromPlan, ItemID: item.ID,
						Class: string(item.Error.Class), Message: item.Error.Message})
				}
			}
			host.Items = items
			entry.LastPlan = &ExplainPlan{ID: plan.ID, Revision: plan.Revision, CreatedAt: plan.CreatedAt, CreatedBy: plan.CreatedBy, Host: host}
			if host.ErrorClass != "" {
				entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromPlan, Class: host.ErrorClass})
			}
			if view.State == ConfigPlanExpired {
				entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromPlan, Class: ExplainOutputExpired})
			}
		}
		return nil
	}
	entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromPlan, Class: ExplainNotPlanned})
	return nil
}

func (s *ConfigReportService) explainApply(ctx context.Context, source *explainSource, entry *ExplainEntry,
	detailed bool, other func(string) bool) error {
	workspace := source.assignment.WorkspaceID
	id, err := s.configurations.GetLatestConfigHostApply(ctx, workspace, source.assignment.ID, entry.HostID)
	if errors.Is(err, resource.ErrConfigApplyNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	plan, err := s.configurations.GetConfigPlanByApplyOperation(ctx, workspace, id)
	if err != nil {
		return err
	}
	operation, err := s.operations.GetOperation(ctx, workspace, id)
	if err != nil {
		return err
	}
	view, err := configApplyView(plan, []*resource.Operation{operation}, detailed)
	if err != nil {
		return err
	}
	for _, host := range view.Hosts {
		if host.HostID != entry.HostID {
			continue
		}
		items := []ConfigApplyItemView{}
		for _, item := range host.Items {
			if other(item.ID) {
				continue
			}
			items = append(items, item)
			switch item.Status { //nolint:exhaustive // every other status is examined below
			case configv1.StatusUnchanged, configv1.StatusChanged:
				continue
			}
			r := ExplainReason{Source: ExplainFromApply, ItemID: item.ID, Class: string(item.Status), BlockedBy: item.BlockedBy}
			if item.Error != nil {
				r.Class, r.Message = string(item.Error.Class), item.Error.Message
			}
			entry.Reasons = append(entry.Reasons, r)
		}
		host.Items = items
		entry.LastApply = &ExplainApply{PlanID: plan.ID, Revision: plan.Revision,
			CreatedAt: operation.CreatedAt, CreatedBy: operation.CreatedBy, Host: host}
		switch {
		case operation.Status.State == resource.OperationPendingApproval:
			entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromApply, Class: ExplainPendingApproval})
		case host.ErrorClass != "":
			entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromApply, Class: host.ErrorClass})
		case slices.ContainsFunc(operation.Status.Targets, func(t resource.OperationTarget) bool {
			return t.Spec.HostID == entry.HostID && t.OutputExpired
		}):
			entry.Reasons = append(entry.Reasons, ExplainReason{Source: ExplainFromApply, Class: ExplainOutputExpired})
		}
	}
	return nil
}
