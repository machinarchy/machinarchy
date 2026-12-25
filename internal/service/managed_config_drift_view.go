package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Classes of what the latest drift check of an assignment, or of one of its
// Hosts, found (vision F1). Drift is a difference from the assignment; an
// error is a failure to observe, which says nothing about drift and is tried
// again at the next check; an acknowledged change is a result that an edit of
// the assignment has since replaced.
const (
	// DriftUnknown: no check has run, or its results were cleared.
	DriftUnknown = "unknown"
	// DriftChecking: the check's plan is still running.
	DriftChecking = "checking"
	// DriftCompliant: every observed item matches.
	DriftCompliant = "compliant"
	// DriftDrifted: an observed item differs from the assignment.
	DriftDrifted = "drift"
	// DriftError: the check could not observe: a refused check, an excluded or
	// failed Host, or an item that failed or did not run.
	DriftError = "error"
	// DriftAcknowledged: the assignment changed after the check, so what it
	// found describes the rule as it was. The next check replaces it.
	DriftAcknowledged = "acknowledged"
)

// maxDriftHistory is the number of checks an assignment's drift view lists.
const maxDriftHistory = 20

// maxHostDriftAssignments bounds the assignments one Host's drift view reads.
const maxHostDriftAssignments = 200

// ConfigDriftView is what the latest drift check of an assignment found, with
// its history of checks.
type ConfigDriftView struct {
	AssignmentID resource.ID `json:"assignmentId"`
	Name         string      `json:"name"`
	// State is one of the Drift classes.
	State string `json:"state"`
	// AssignmentVersion is the assignment's version now; CheckedVersion the one
	// the latest check observed.
	AssignmentVersion uint64      `json:"assignmentVersion"`
	CheckedVersion    uint64      `json:"checkedVersion,omitempty"`
	CheckedAt         *time.Time  `json:"checkedAt,omitempty"`
	PlanID            resource.ID `json:"planId,omitempty"`
	// Message says why a check was refused, or why nothing is known.
	Message string                          `json:"message,omitempty"`
	Hosts   []ConfigDriftHostView           `json:"hosts"`
	History []resource.ConfigReconciliation `json:"history"`
	// Suspended lists the items whose enforcement stopped because they kept
	// drifting after every allowed apply (enforce mode, current version only).
	Suspended []ConfigSuspendedItem `json:"suspended"`
	// Pauses lists the maintenance windows and suppressions that have not ended.
	Pauses []resource.ConfigEnforcementPause `json:"pauses"`
	// Local lists, per Host, the catalog of agent-local convergence and what
	// the agent last did with it.
	Local []ConfigLocalHostView `json:"local"`
}

// ConfigLocalHostView is the state of agent-local convergence on one Host.
type ConfigLocalHostView struct {
	HostID resource.ID `json:"hostId"`
	// Delivery is installing, installed, refused, removing or removed.
	Delivery string `json:"delivery"`
	// NotConverging: the agent does not run catalogs, so only the server's own
	// applies reach the Host. ResultCode says why it refused.
	NotConverging bool   `json:"notConvergingLocally"`
	ResultCode    string `json:"resultCode,omitempty"`
	// ExpiresAt is when the newest catalog stops being applied.
	ExpiresAt time.Time `json:"expiresAt"`
	// CatalogSuspended: the last reported run made the agent stop re-applying
	// the catalog, because runs kept failing or kept changing the Host.
	CatalogSuspended bool       `json:"catalogSuspended"`
	LastRunAt        *time.Time `json:"lastRunAt,omitempty"`
	LastRunStatus    string     `json:"lastRunStatus,omitempty"`
	// ChangedItems and FailedItems are those of the last run.
	ChangedItems []string `json:"changedItems,omitempty"`
	FailedItems  []string `json:"failedItems,omitempty"`
	// DroppedResults counts runs the agent discarded before it could report them.
	DroppedResults int `json:"droppedResults,omitempty"`
}

// ConfigSuspendedItem is an item on a Host that enforcement gave up on, with
// the reason.
type ConfigSuspendedItem struct {
	HostID   resource.ID `json:"hostId"`
	ItemID   string      `json:"itemId"`
	Attempts int         `json:"attempts"`
	Since    time.Time   `json:"since"`
	Reason   string      `json:"reason"`
}

// ConfigDriftHostView is the class of one Host in the latest check. It holds
// item IDs and error classes only, never changes or messages.
type ConfigDriftHostView struct {
	HostID     resource.ID `json:"hostId"`
	Name       string      `json:"name"`
	State      string      `json:"state"`
	ErrorClass string      `json:"errorClass,omitempty"`
	// DriftedItems are the items that differ, in document order.
	DriftedItems []string `json:"driftedItems,omitempty"`
}

// HostDriftEntry is what the latest check of one assignment found on a Host.
type HostDriftEntry struct {
	AssignmentID   resource.ID `json:"assignmentId"`
	AssignmentName string      `json:"assignmentName"`
	State          string      `json:"state"`
	CheckedAt      *time.Time  `json:"checkedAt,omitempty"`
	ErrorClass     string      `json:"errorClass,omitempty"`
	DriftedItems   []string    `json:"driftedItems,omitempty"`
	// Local is set when a catalog of the assignment was issued for the Host.
	Local *ConfigLocalHostView `json:"local,omitempty"`
}

// HostDrift is what the drift checks say about one Host. Assignments lists
// those whose latest check matched the Host.
type HostDrift struct {
	HostID resource.ID `json:"hostId"`
	// State is the class of Assignments that needs attention first: drift, then
	// error, checking, acknowledged, compliant; unknown when none matched.
	State       string           `json:"state"`
	Assignments []HostDriftEntry `json:"assignments"`
}

// GetConfigAssignmentDrift reads the latest drift check of an assignment. It
// needs what reading a plan needs and shows statuses and classes only.
func (s *ConfigDriftService) GetConfigAssignmentDrift(ctx context.Context, principal domain.Principal, ref string) (*ConfigDriftView, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.reconciliations == nil {
		return nil, ErrNoDriftChecks
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	return s.assignmentDrift(ctx, assignment, maxDriftHistory)
}

// GetHostDrift reads what the latest drift checks found on a Host.
func (s *ConfigDriftService) GetHostDrift(ctx context.Context, principal domain.Principal, hostID resource.ID) (*HostDrift, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.reconciliations == nil {
		return nil, ErrNoDriftChecks
	}
	if _, err := s.hosts.GetHost(ctx, principal.WorkspaceID, hostID); err != nil {
		return nil, err
	}
	result := &HostDrift{HostID: hostID, State: DriftUnknown, Assignments: []HostDriftEntry{}}
	limit := resource.PageLimit(0)
	var after resource.ID
	for seen := 0; seen < maxHostDriftAssignments; {
		page, err := s.configurations.ListConfigAssignments(ctx, principal.WorkspaceID, after, limit)
		if err != nil {
			return nil, err
		}
		for i := range page {
			after = page[i].ID
			seen++
			view, err := s.assignmentDrift(ctx, &page[i], 1)
			if err != nil {
				return nil, err
			}
			for _, host := range view.Hosts {
				if host.HostID != hostID {
					continue
				}
				entry := HostDriftEntry{AssignmentID: view.AssignmentID, AssignmentName: view.Name,
					State: host.State, CheckedAt: view.CheckedAt, ErrorClass: host.ErrorClass, DriftedItems: host.DriftedItems}
				if i := slices.IndexFunc(view.Local, func(l ConfigLocalHostView) bool { return l.HostID == hostID }); i >= 0 {
					entry.Local = &view.Local[i]
				}
				result.Assignments = append(result.Assignments, entry)
				result.State = worseDrift(result.State, host.State)
			}
		}
		if len(page) < limit {
			break
		}
	}
	return result, nil
}

// assignmentDrift classifies the latest check of an assignment.
func (s *ConfigDriftService) assignmentDrift(ctx context.Context, assignment *resource.ConfigAssignment, history int) (*ConfigDriftView, error) {
	checks, err := s.reconciliations.ListConfigReconciliations(ctx, assignment.WorkspaceID, assignment.ID, history)
	if err != nil {
		return nil, err
	}
	view := &ConfigDriftView{AssignmentID: assignment.ID, Name: assignment.Name, State: DriftUnknown,
		AssignmentVersion: assignment.ResourceVersion, Hosts: []ConfigDriftHostView{}, History: checks, Suspended: []ConfigSuspendedItem{}}
	if view.Local, err = s.localConvergence(ctx, assignment); err != nil {
		return nil, err
	}
	if view.Pauses, err = s.enforcementService.openPauses(ctx, assignment, time.Now()); err != nil {
		return nil, err
	}
	if assignment.Mode == resource.ModeEnforce && s.enforcements != nil {
		stored, err := s.enforcements.ListConfigEnforcementAttempts(ctx, assignment.WorkspaceID, assignment.ID)
		if err != nil {
			return nil, err
		}
		for _, row := range stored {
			if !row.SuspendedAt.IsZero() && row.AssignmentVersion == assignment.ResourceVersion {
				view.Suspended = append(view.Suspended, ConfigSuspendedItem{HostID: row.HostID, ItemID: row.ItemID, Attempts: row.Attempts, Since: row.SuspendedAt, Reason: row.SuspendedReason})
			}
		}
		slices.SortFunc(view.Suspended, func(a, b ConfigSuspendedItem) int {
			if c := strings.Compare(string(a.HostID), string(b.HostID)); c != 0 {
				return c
			}
			return strings.Compare(a.ItemID, b.ItemID)
		})
	}
	if len(checks) == 0 {
		view.Message = "not checked yet"
		return view, nil
	}
	latest := checks[0]
	at := latest.StartedAt
	view.CheckedAt, view.CheckedVersion, view.PlanID = &at, latest.AssignmentVersion, latest.PlanID
	if latest.Outcome == resource.ReconcileRefused {
		view.State, view.Message = DriftError, latest.Message
		return view, nil
	}
	plan, err := s.configurations.GetConfigPlan(ctx, assignment.WorkspaceID, latest.PlanID)
	if err != nil {
		return nil, err
	}
	planView, err := s.reader.configPlanView(ctx, plan, false)
	if err != nil {
		return nil, err
	}
	if planView.State == ConfigPlanExpired {
		view.Message = "results were cleared by output retention"
		return view, nil
	}
	for _, host := range planView.Hosts {
		entry := classifyDriftHost(host)
		view.Hosts = append(view.Hosts, entry)
		view.State = worseDrift(view.State, entry.State)
	}
	if len(view.Hosts) == 0 {
		view.State, view.Message = DriftError, "the check matched no Hosts"
	}
	if latest.AssignmentVersion != assignment.ResourceVersion {
		view.State = DriftAcknowledged
		for i := range view.Hosts {
			view.Hosts[i].State = DriftAcknowledged
		}
	}
	return view, nil
}

// classifyDriftHost classifies one Host of a plan: drift wins over an error,
// since a difference was seen; an error wins over compliance, since part of
// the Host was not observed.
func classifyDriftHost(host ConfigPlanHostView) ConfigDriftHostView {
	entry := ConfigDriftHostView{HostID: host.HostID, Name: host.Name, State: DriftCompliant, ErrorClass: host.ErrorClass}
	switch host.State {
	case ConfigHostPending:
		entry.State = DriftChecking
		return entry
	case ConfigHostFailed:
		entry.State = DriftError
		return entry
	}
	for _, item := range host.Items {
		switch item.Status {
		case configv1.StatusDrifted:
			entry.DriftedItems = append(entry.DriftedItems, item.ID)
		case configv1.StatusCompliant:
		default:
			if entry.ErrorClass == "" && item.Error != nil {
				entry.ErrorClass = string(item.Error.Class)
			}
			entry.State = DriftError
		}
	}
	if len(entry.DriftedItems) > 0 {
		entry.State = DriftDrifted
	}
	return entry
}

// driftRank orders classes, the one that needs attention first.
var driftRank = []string{DriftDrifted, DriftError, DriftChecking, DriftAcknowledged, DriftCompliant, DriftUnknown}

// worseDrift returns the class that needs more attention.
func worseDrift(a, b string) string {
	if slices.Index(driftRank, b) < slices.Index(driftRank, a) {
		return b
	}
	return a
}

// localConvergence reads the catalogs of an assignment and their local runs.
func (s *ConfigDriftService) localConvergence(ctx context.Context, assignment *resource.ConfigAssignment) ([]ConfigLocalHostView, error) {
	views := []ConfigLocalHostView{}
	if s.catalogs == nil {
		return views, nil
	}
	catalogs, err := s.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID)
	if err != nil || len(catalogs) == 0 {
		return views, err
	}
	runs, err := s.catalogs.ListLatestConfigLocalRuns(ctx, assignment.WorkspaceID, assignment.ID)
	if err != nil {
		return nil, err
	}
	latest := make(map[resource.ID]*resource.ConfigLocalRun, len(runs))
	for i := range runs {
		latest[runs[i].HostID] = &runs[i]
	}
	for i := range catalogs {
		c := &catalogs[i]
		view := ConfigLocalHostView{HostID: c.HostID, Delivery: string(c.Delivery), NotConverging: c.NotConvergingLocally(),
			ResultCode: c.ResultCode, ExpiresAt: c.ExpiresAt}
		if run := latest[c.HostID]; run != nil {
			view.DroppedResults, view.CatalogSuspended = run.DroppedResults, run.CatalogSuspended
			view.LastRunAt, view.LastRunStatus = &run.CompletedAt, run.Status
			for _, item := range run.Items {
				switch configv1.Status(item.Status) { //nolint:exhaustive // only problem and change items are listed
				case configv1.StatusChanged:
					view.ChangedItems = append(view.ChangedItems, item.ID)
				case configv1.StatusFailed, configv1.StatusUnknown:
					view.FailedItems = append(view.FailedItems, item.ID)
				}
			}
		}
		views = append(views, view)
	}
	return views, nil
}
