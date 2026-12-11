package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Results of a check on a Host (ADR-093 §3).
const (
	CompliancePass    = "pass"
	ComplianceFail    = "fail"
	ComplianceUnknown = "unknown"
)

// What was observed of an item; ComplianceUnknown when nothing counts.
const (
	ComplianceCompliant = "compliant"
	ComplianceDrifted   = "drifted"
)

// Why a result is unknown (ADR-093 §3).
const (
	ComplianceNotAssigned         = "not_assigned"
	ComplianceNotObserved         = "not_observed"
	ComplianceStale               = "stale"
	ComplianceError               = "error"
	ComplianceUnsupportedPlatform = "unsupported_platform"
)

// complianceRefused is the error class of a drift check that was refused. Its
// message is not shown: the report holds classes only (ADR-093 §4).
const complianceRefused = "check_refused"

// complianceMaxAge is how long an observation counts.
const complianceMaxAge = 24 * time.Hour

// maxComplianceHosts is the most Hosts one answer lists.
const maxComplianceHosts = 100

// ComplianceQuery selects what a report covers: every Host, those of one
// environment, or one Host.
type ComplianceQuery struct {
	Pack          string
	EnvironmentID int
	HostID        resource.ID
	After         resource.ID
	Limit         int
}

// ComplianceReport says, per Host and check of a pack, what drift checks
// observed. It holds IDs, statuses and error classes only.
type ComplianceReport struct {
	Pack        string    `json:"pack"`
	GeneratedAt time.Time `json:"generatedAt"`
	// Incomplete: not every assignment could be taken into account, so no
	// check passes. Reasons says why.
	Incomplete        bool     `json:"incomplete"`
	IncompleteReasons []string `json:"incompleteReasons,omitempty"`
	// Environments counts every selected Host, not only those of this page.
	Environments []ComplianceEnvironment `json:"environments"`
	Hosts        []ComplianceHost        `json:"hosts"`
	NextCursor   string                  `json:"nextCursor,omitempty"`
}

// ComplianceEnvironment counts the results of one environment. EnvironmentID is
// 0 for Hosts without one.
type ComplianceEnvironment struct {
	EnvironmentID int               `json:"environmentId"`
	Name          string            `json:"name,omitempty"`
	Hosts         int               `json:"hosts"`
	Checks        []ComplianceCount `json:"checks"`
}

// ComplianceCount counts the Hosts by result of one check.
type ComplianceCount struct {
	CheckID string `json:"checkId"`
	Pass    int    `json:"pass"`
	Fail    int    `json:"fail"`
	Unknown int    `json:"unknown"`
}

// ComplianceHost is the results of one Host.
type ComplianceHost struct {
	HostID        resource.ID             `json:"hostId"`
	Name          string                  `json:"name"`
	EnvironmentID int                     `json:"environmentId"`
	Environment   string                  `json:"environment,omitempty"`
	Checks        []ComplianceCheckResult `json:"checks"`
}

// ComplianceCheckResult is one check on one Host. Reason is set when the result
// is unknown.
type ComplianceCheckResult struct {
	CheckID      string               `json:"checkId"`
	Title        string               `json:"title"`
	DoesNotProve string               `json:"doesNotProve"`
	Result       string               `json:"result" enums:"pass,fail,unknown"`
	Reason       string               `json:"reason,omitempty" enums:"not_assigned,not_observed,stale,error,unsupported_platform"`
	Items        []ComplianceEvidence `json:"items"`
}

// ComplianceEvidence is what is known of one item of a check on a Host, and
// where it comes from.
type ComplianceEvidence struct {
	ItemID     string `json:"itemId"`
	Status     string `json:"status" enums:"compliant,drifted,unknown"`
	Reason     string `json:"reason,omitempty"`
	ErrorClass string `json:"errorClass,omitempty"`
	// AssignmentItemID is the item's ID in the assigned configuration.
	AssignmentID     resource.ID `json:"assignmentId,omitempty"`
	AssignmentName   string      `json:"assignmentName,omitempty"`
	AssignmentItemID string      `json:"assignmentItemId,omitempty"`
	ConfigurationID  resource.ID `json:"configurationId,omitempty"`
	Revision         uint64      `json:"revision,omitempty"`
	PlanID           resource.ID `json:"planId,omitempty"`
	OperationID      resource.ID `json:"operationId,omitempty"`
	// ObservedAt is when the drift check started.
	ObservedAt *time.Time `json:"observedAt,omitempty"`
}

// GetComplianceReport computes a report from the latest drift checks (ADR-093
// §3, §4). It stores nothing, creates no plan or Operation and contacts no
// Host.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *ConfigReportService) GetComplianceReport(ctx context.Context, principal domain.Principal, query ComplianceQuery) (*ComplianceReport, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.reconciliations == nil {
		return nil, ErrNoDriftChecks
	}
	packs := resource.CompliancePacks()
	i := slices.IndexFunc(packs, func(p resource.CompliancePack) bool { return p.Name == query.Pack })
	if i < 0 {
		return nil, resource.ErrCompliancePackNotFound
	}
	pack := packs[i]
	if query.HostID != "" && query.EnvironmentID != 0 {
		return nil, fmt.Errorf("%w: give an environment or a host, not both", domain.ErrInvalidInput)
	}
	limit := query.Limit
	if limit <= 0 || limit > maxComplianceHosts {
		limit = maxComplianceHosts
	}
	environments, err := s.targets.environmentNames(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if _, ok := environments[query.EnvironmentID]; query.EnvironmentID != 0 && !ok {
		return nil, fmt.Errorf("%w: there is no environment %d", domain.ErrInvalidInput, query.EnvironmentID)
	}
	var one *resource.Host
	if query.HostID != "" {
		if one, err = s.hosts.GetHost(ctx, principal.WorkspaceID, query.HostID); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	report := &ComplianceReport{Pack: pack.Name, GeneratedAt: now, Environments: []ComplianceEnvironment{}, Hosts: []ComplianceHost{}}
	sources, err := s.complianceSources(ctx, principal.WorkspaceID, pack, report)
	if err != nil {
		return nil, err
	}

	summaries := map[int]*ComplianceEnvironment{}
	add := func(hosts []resource.Host) error {
		facts := map[resource.ID]*resource.HostFacts{}
		if s.hostFacts != nil && len(hosts) > 0 {
			ids := make([]resource.ID, len(hosts))
			for i := range hosts {
				ids[i] = hosts[i].Metadata.ID
			}
			if facts, err = s.hostFacts.ListHostFacts(ctx, principal.WorkspaceID, ids); err != nil {
				return err
			}
		}
		for i := range hosts {
			meta := hosts[i].Metadata
			host := ComplianceHost{HostID: meta.ID, Name: meta.Name, EnvironmentID: meta.EnvironmentID,
				Environment: environments[meta.EnvironmentID],
				Checks:      complianceResults(pack, sources, meta.ID, debianOrUbuntu(facts[meta.ID]), report.Incomplete)}
			summary := summaries[meta.EnvironmentID]
			if summary == nil {
				summary = &ComplianceEnvironment{EnvironmentID: meta.EnvironmentID, Name: host.Environment}
				for _, check := range pack.Checks {
					summary.Checks = append(summary.Checks, ComplianceCount{CheckID: check.ID})
				}
				summaries[meta.EnvironmentID] = summary
			}
			summary.Hosts++
			for j, check := range host.Checks {
				switch check.Result {
				case CompliancePass:
					summary.Checks[j].Pass++
				case ComplianceFail:
					summary.Checks[j].Fail++
				default:
					summary.Checks[j].Unknown++
				}
			}
			// Hosts come in ID order.
			switch {
			case meta.ID <= query.After:
			case len(report.Hosts) < limit:
				report.Hosts = append(report.Hosts, host)
			default:
				report.NextCursor = string(report.Hosts[len(report.Hosts)-1].HostID)
			}
		}
		return nil
	}
	if one != nil {
		if err := add([]resource.Host{*one}); err != nil {
			return nil, err
		}
	} else {
		filter := resource.HostListFilter{WorkspaceID: principal.WorkspaceID, EnvironmentID: query.EnvironmentID, Limit: resource.MaxPageSize}
		for {
			batch, err := s.hosts.ListHosts(ctx, filter)
			if err != nil {
				return nil, err
			}
			if err := add(batch); err != nil {
				return nil, err
			}
			if len(batch) < filter.Limit {
				break
			}
			filter.After = batch[len(batch)-1].Metadata.ID
		}
	}
	for _, summary := range summaries {
		report.Environments = append(report.Environments, *summary)
	}
	slices.SortFunc(report.Environments, func(a, b ComplianceEnvironment) int { return a.EnvironmentID - b.EnvironmentID })
	return report, nil
}

// complianceSource is an assignment that holds items of a pack, with what its
// latest drift check found.
type complianceSource struct {
	assignment resource.ConfigAssignment
	// items maps a pack item to its ID in the assigned revision.
	items   map[string]string
	matched map[resource.ID]bool
	// reason is why the check says nothing about any Host; empty if it does.
	reason, errorClass string
	planID             resource.ID
	checkedAt          *time.Time
	hosts              map[resource.ID]ConfigPlanHostView
}

// complianceSources reads the assignments that hold an item of the pack. It
// marks the report incomplete when some could not be taken into account.
func (s *ConfigReportService) complianceSources(ctx context.Context, workspaceID domain.WorkspaceID, pack resource.CompliancePack,
	report *ComplianceReport) ([]*complianceSource, error) {
	var assignments []resource.ConfigAssignment
	var after resource.ID
	// One more than the bound, to know whether any was left out.
	for len(assignments) <= maxHostDriftAssignments {
		limit := resource.PageLimit(0)
		page, err := s.configurations.ListConfigAssignments(ctx, workspaceID, after, limit)
		if err != nil {
			return nil, err
		}
		assignments = append(assignments, page...)
		if len(page) < limit {
			break
		}
		after = page[len(page)-1].ID
	}
	incomplete := func(reason string) {
		report.Incomplete = true
		report.IncompleteReasons = append(report.IncompleteReasons, reason)
	}
	if len(assignments) > maxHostDriftAssignments {
		assignments = assignments[:maxHostDriftAssignments]
		incomplete(fmt.Sprintf("only the first %d assignments were read", maxHostDriftAssignments))
	}
	var sources []*complianceSource
	// Assignments often share a revision.
	revisions := map[string]map[string]string{}
	for i := range assignments {
		assignment := &assignments[i]
		key := fmt.Sprintf("%s/%d", assignment.ConfigurationID, assignment.Revision)
		items, ok := revisions[key]
		if !ok {
			parsed, err := s.reader.parsedRevision(ctx, workspaceID, assignment)
			if err != nil {
				return nil, err
			}
			if items, err = pack.MatchItems(parsed.Document); err != nil {
				return nil, err
			}
			revisions[key] = items
		}
		if len(items) == 0 {
			continue
		}
		source := &complianceSource{assignment: *assignment, items: items, matched: map[resource.ID]bool{}}
		if err := s.readComplianceCheck(ctx, source, report.GeneratedAt); err != nil {
			return nil, err
		}
		set, err := s.targets.resolveTargets(ctx, workspaceID, assignment.Targets)
		switch {
		case err == nil:
			for i := range set.Matched {
				source.matched[set.Matched[i].Metadata.ID] = true
			}
		case errors.Is(err, domain.ErrInvalidInput), errors.Is(err, resource.ErrHostNotFound), errors.Is(err, resource.ErrHostGroupNotFound):
			// A rule that cannot be resolved is never taken as matching
			// nothing: it could hide a failure. What it did observe counts.
			for id := range source.hosts {
				source.matched[id] = true
			}
			incomplete(fmt.Sprintf("the targets of assignment %s cannot be resolved", assignment.Name))
		default:
			return nil, err
		}
		sources = append(sources, source)
	}
	slices.SortFunc(sources, func(a, b *complianceSource) int { return strings.Compare(a.assignment.Name, b.assignment.Name) })
	return sources, nil
}

// readComplianceCheck reads the latest drift check of the source's assignment.
// Only one made for its present version, less than a day ago, counts.
func (s *ConfigReportService) readComplianceCheck(ctx context.Context, source *complianceSource, now time.Time) error {
	assignment := &source.assignment
	checks, err := s.reconciliations.ListConfigReconciliations(ctx, assignment.WorkspaceID, assignment.ID, 1)
	if err != nil {
		return err
	}
	if len(checks) == 0 {
		source.reason = ComplianceNotObserved
		return nil
	}
	latest := checks[0]
	at := latest.StartedAt
	source.checkedAt, source.planID = &at, latest.PlanID
	switch {
	case latest.AssignmentVersion != assignment.ResourceVersion || now.Sub(at) >= complianceMaxAge:
		source.reason = ComplianceStale
	case latest.Outcome == resource.ReconcileRefused:
		source.reason, source.errorClass = ComplianceError, complianceRefused
	}
	if latest.PlanID == "" {
		return nil
	}
	plan, err := s.configurations.GetConfigPlan(ctx, assignment.WorkspaceID, latest.PlanID)
	if err != nil {
		return err
	}
	view, err := s.reader.configPlanView(ctx, plan, false)
	if err != nil {
		return err
	}
	if view.State == ConfigPlanExpired && source.reason == "" {
		source.reason = ComplianceNotObserved
	}
	source.hosts = make(map[resource.ID]ConfigPlanHostView, len(view.Hosts))
	for _, host := range view.Hosts {
		source.hosts[host.HostID] = host
	}
	return nil
}

// evidence is what this source knows of a pack item it holds on a Host.
func (c *complianceSource) evidence(hostID resource.ID, itemID string) ComplianceEvidence {
	evidence := ComplianceEvidence{ItemID: itemID, Status: ComplianceUnknown, Reason: ComplianceNotObserved,
		AssignmentID: c.assignment.ID, AssignmentName: c.assignment.Name, AssignmentItemID: c.items[itemID],
		ConfigurationID: c.assignment.ConfigurationID, Revision: c.assignment.Revision, PlanID: c.planID, ObservedAt: c.checkedAt}
	host, checked := c.hosts[hostID]
	evidence.OperationID = host.OperationID
	if c.reason != "" {
		evidence.Reason, evidence.ErrorClass = c.reason, c.errorClass
		return evidence
	}
	if !checked || host.State == ConfigHostPending {
		return evidence
	}
	if host.State == ConfigHostFailed {
		evidence.Reason, evidence.ErrorClass = ComplianceError, host.ErrorClass
		return evidence
	}
	i := slices.IndexFunc(host.Items, func(item ConfigPlanItemView) bool { return item.ID == evidence.AssignmentItemID })
	if i < 0 {
		return evidence
	}
	switch item := host.Items[i]; item.Status {
	case configv1.StatusCompliant:
		evidence.Status, evidence.Reason = ComplianceCompliant, ""
	case configv1.StatusDrifted:
		evidence.Status, evidence.Reason = ComplianceDrifted, ""
	default:
		evidence.Reason = ComplianceError
		if item.Error != nil {
			evidence.ErrorClass = string(item.Error.Class)
		}
	}
	return evidence
}

// complianceReasons orders reasons, the most telling first. It picks the one
// among several assignments for an item, and among the items of a check.
var complianceReasons = []string{ComplianceError, ComplianceStale, ComplianceNotObserved, ComplianceNotAssigned}

// betterEvidence says a replaces b: a difference outranks a match, which
// outranks not knowing.
func betterEvidence(a, b ComplianceEvidence) bool {
	rank := func(e ComplianceEvidence) int {
		switch e.Status {
		case ComplianceDrifted:
			return 0
		case ComplianceCompliant:
			return 1
		}
		return 2 + slices.Index(complianceReasons, e.Reason)
	}
	return rank(a) < rank(b)
}

// complianceResults evaluates every check of the pack on a Host. The platform
// is tested first: an absent package says nothing on another system.
func complianceResults(pack resource.CompliancePack, sources []*complianceSource, hostID resource.ID,
	supported, incomplete bool) []ComplianceCheckResult {
	results := make([]ComplianceCheckResult, 0, len(pack.Checks))
	for _, check := range pack.Checks {
		result := ComplianceCheckResult{CheckID: check.ID, Title: check.Title, DoesNotProve: check.DoesNotProve,
			Result: ComplianceUnknown, Items: []ComplianceEvidence{}}
		failed, compliant, reason := false, 0, len(complianceReasons)-1
		for _, item := range check.Items {
			best := ComplianceEvidence{ItemID: item.ID, Status: ComplianceUnknown, Reason: ComplianceNotAssigned}
			if !supported {
				best.Reason = ComplianceUnsupportedPlatform
				result.Items = append(result.Items, best)
				continue
			}
			for _, source := range sources {
				if source.items[item.ID] == "" || !source.matched[hostID] {
					continue
				}
				if evidence := source.evidence(hostID, item.ID); betterEvidence(evidence, best) {
					best = evidence
				}
			}
			switch best.Status {
			case ComplianceDrifted:
				failed = true
			case ComplianceCompliant:
				compliant++
			default:
				reason = min(reason, slices.Index(complianceReasons, best.Reason))
			}
			result.Items = append(result.Items, best)
		}
		switch {
		case !supported:
			result.Reason = ComplianceUnsupportedPlatform
		case failed:
			result.Result = ComplianceFail
		case compliant < len(check.Items):
			result.Reason = complianceReasons[reason]
		case incomplete:
			result.Reason = ComplianceNotObserved
		default:
			result.Result = CompliancePass
		}
		results = append(results, result)
	}
	return results
}

// debianOrUbuntu reads the facts a Host reported. OSName is the PRETTY_NAME of
// os-release.
func debianOrUbuntu(facts *resource.HostFacts) bool {
	return facts != nil && facts.OSPlatform == "linux" &&
		(strings.HasPrefix(facts.OSName, "Debian") || strings.HasPrefix(facts.OSName, "Ubuntu"))
}
