package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Catalogs for agent-local convergence (vision F4, ADR-080 §2; agent ADR-0015).
// For an enforce assignment that opted in with localConvergence, the controller
// signs one catalog per Host served by an agent: the desired state of the
// revision without planned fingerprints (D9), valid for the assignment's window.
// It signs a new one at about half the validity, so a connected agent never
// runs out and one that goes offline stops at expiry (ADR-080 §2).
//
// A catalog is issued only where an enforce apply would be: the standing
// approval holds, the last editor can still run the assignment, no maintenance
// window of the whole assignment or suppression of the Host holds, and a Host
// in a protected environment is one the approval names, and no enforcing Config
// Policy blocks the Host (ADR-092 §3). Items that refer to a
// secret are never in a catalog, nor are items that require one, nor items a
// second assignment also manages (ADR-079 §4: no secret values at rest on a
// Host); they are listed on the stored catalog.
//
// A new catalog is queued for the agent as catalog.install, and sent again if
// that command expired undelivered. The controller's state wins: as soon as a
// Host may no longer hold its catalog (a pause or suppression, a suspended
// item, a lost approval, a changed assignment or targets, a blocking Config
// Policy) it queues
// catalog.remove, again until the agent answers or the catalog expires. A Host
// that is offline runs its catalog until then. A deleted assignment takes its
// catalog records with it, so those catalogs only expire.

// maxCatalogTimeout bounds one local run; it is shorter than the interval.
const maxCatalogTimeout = 15 * time.Minute

// catalogCommandLifetime is how long an agent accepts a catalog command.
const catalogCommandLifetime = 5 * time.Minute

// catalogAuditSource is the audit source of what issuing catalogs records.
const catalogAuditSource = "agent-catalog"

// ErrNoCatalogs: this server cannot issue catalogs.
var ErrNoCatalogs = errors.New("this server cannot issue config catalogs")

// CatalogSource returns the store of issued catalogs, or ErrNoCatalogs.
func (s *ConfigCatalogService) CatalogSource() (resource.ConfigCatalogRepository, error) {
	if s.catalogs == nil || s.catalogSigner == nil || s.configurations == nil || s.agentBindings == nil ||
		s.standing == nil || s.identities == nil || s.enforcements == nil {
		return nil, ErrNoCatalogs
	}
	return s.catalogs, nil
}

// catalogsPerStep bounds the assignments one call looks at.
const catalogsPerStep = 200

// SyncConfigCatalogs issues, re-signs and withdraws the catalogs of the
// workspace's assignments. One assignment's failure does not stop the others.
func (s *ConfigCatalogService) SyncConfigCatalogs(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time) error {
	if _, err := s.CatalogSource(); err != nil {
		return err
	}
	var failed error
	var after resource.ID
	for {
		page, err := s.configurations.ListConfigAssignments(ctx, workspaceID, after, catalogsPerStep)
		if err != nil {
			return errors.Join(failed, err)
		}
		for i := range page {
			after = page[i].ID
			if err := s.syncAssignmentCatalogs(ctx, &page[i], now); err != nil {
				failed = errors.Join(failed, fmt.Errorf("sync catalogs of assignment %s: %w", page[i].ID, err))
			}
		}
		if len(page) < catalogsPerStep {
			return failed
		}
	}
}

// syncAssignmentCatalogs gives every Host that may hold a catalog of the
// assignment a current one, and withdraws the others. When it cannot tell which
// Hosts may, it changes nothing.
func (s *ConfigCatalogService) syncAssignmentCatalogs(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) error {
	stored, err := s.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID)
	if err != nil {
		return err
	}
	var parsed *resource.ParsedConfiguration
	var hostIDs []resource.ID
	var conflicts map[resource.ID][]resource.ConfigPlanConflict
	var decision *resource.ConfigPolicyDecision
	if assignment.LocalConvergence && assignment.Mode == resource.ModeEnforce {
		if parsed, hostIDs, decision, err = s.catalogHosts(ctx, assignment, now); err != nil {
			return err
		}
		if len(hostIDs) > 0 {
			if conflicts, err = s.planService.planConflicts(ctx, assignment, parsed, hostIDs); err != nil {
				return err
			}
		}
	}
	var failed error
	held := map[resource.ID]bool{}
	for _, id := range hostIDs {
		ok, err := s.issueCatalog(ctx, assignment, parsed, id, conflicts[id], decision, now)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("host %s: %w", id, err))
		}
		held[id] = ok || err != nil
	}
	for i := range stored {
		if held[stored[i].HostID] {
			continue
		}
		if err := s.withdrawCatalog(ctx, &stored[i], now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("withdraw from host %s: %w", stored[i].HostID, err))
		}
	}
	return failed
}

// catalogHosts returns the Hosts that may hold a catalog of the assignment now,
// and the Config Policy decision to store with a catalog signed for one, if any.
func (s *ConfigCatalogService) catalogHosts(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ParsedConfiguration,
	[]resource.ID, *resource.ConfigPolicyDecision, error) {
	parsed, err := s.reader.parsedRevision(ctx, assignment.WorkspaceID, assignment)
	if errors.Is(err, resource.ErrConfigurationRevisionNotFound) || errors.Is(err, resource.ErrConfigurationNotFound) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	need, err := s.enforcementService.enforceNeed(ctx, assignment)
	if err != nil {
		return nil, nil, nil, err
	}
	approval, _, reason, err := s.enforcementService.standingApproval(ctx, assignment, parsed, need)
	if err != nil || reason != "" {
		return nil, nil, nil, err
	}
	principal, reason, err := s.actors.storedPrincipal(ctx, assignment.UpdatedBy, assignment.UpdatedByTokenID, assignment.WorkspaceID, now)
	if err != nil || reason != "" {
		return nil, nil, nil, err
	}
	whole, suppressed, err := s.enforcementService.activePauses(ctx, assignment, now)
	if err != nil || whole != nil {
		return nil, nil, nil, err
	}
	set, err := s.targets.resolveTargets(ctx, assignment.WorkspaceID, assignment.Targets)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(set.Matched) > assignment.MaxTargets {
		return nil, nil, nil, nil
	}
	attempts, err := s.enforcements.ListConfigEnforcementAttempts(ctx, assignment.WorkspaceID, assignment.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	// One suspended item stops the Host's whole catalog.
	for _, a := range attempts {
		if a.AssignmentVersion == assignment.ResourceVersion && !a.SuspendedAt.IsZero() {
			suppressed = append(suppressed, a.HostID)
		}
	}
	matchedIDs := make([]resource.ID, len(set.Matched))
	for i := range set.Matched {
		matchedIDs[i] = set.Matched[i].Metadata.ID
	}
	// An editor whose role no longer covers every matched environment serves nothing (ADR-111 §6).
	if missing, err := s.actors.storedMissing(ctx, principal, matchedIDs, domain.PermissionInventoryWrite, domain.PermissionRunsExecute); err != nil || missing != "" {
		return nil, nil, nil, err
	}
	var hostIDs []resource.ID
	for i := range set.Matched {
		id := set.Matched[i].Metadata.ID
		if slices.Contains(suppressed, id) || slices.Contains(need.protected, id) && (approval == nil || !slices.Contains(approval.ProtectedHosts, id)) {
			continue
		}
		hostIDs = append(hostIDs, id)
	}
	// A Host without an agent gets no catalog, so no policy decides about it.
	var served []resource.ID
	for _, id := range hostIDs {
		_, err := s.agentBindings.HostAgent(ctx, assignment.WorkspaceID, string(id))
		if errors.Is(err, resource.ErrHostNotBound) {
			continue
		}
		// Any other error is reported for the Host when its catalog is issued.
		served = append(served, id)
	}
	plan := &resource.ConfigPlan{WorkspaceID: assignment.WorkspaceID, AssignmentID: assignment.ID, AssignmentVersion: assignment.ResourceVersion}
	blocked, decision, _, err := s.gate.skipBlockedHosts(domain.WithAuditActor(ctx, domain.AuditActor{Source: catalogAuditSource}),
		resource.ConfigPolicyPathCatalog, principal, plan, assignment, parsed, served)
	if err != nil {
		return nil, nil, nil, err
	}
	hostIDs = slices.DeleteFunc(served, func(id resource.ID) bool { return slices.Contains(blocked, id) })
	return parsed, hostIDs, decision, nil
}

// withdrawCatalog tells the agent to forget a catalog it may still run.
func (s *ConfigCatalogService) withdrawCatalog(ctx context.Context, catalog *resource.ConfigCatalog, now time.Time) error {
	if !now.Before(catalog.ExpiresAt) || catalog.Delivery == resource.CatalogRemoved ||
		catalog.Delivery == resource.CatalogRemoving && now.Before(catalog.CommandExpiresAt) {
		return nil
	}
	command, err := removeCatalogCommand(catalog, now)
	if err != nil {
		return err
	}
	err = s.catalogs.QueueConfigCatalogCommand(ctx, catalog, resource.CatalogRemoving, command)
	if errors.Is(err, resource.ErrConflict) {
		return nil // another replica was first
	}
	return err
}

func removeCatalogCommand(catalog *resource.ConfigCatalog, now time.Time) (resource.AgentCommand, error) {
	input, err := json.Marshal(agentv1.CatalogRemoveInput{CatalogID: catalog.CatalogID})
	if err != nil {
		return resource.AgentCommand{}, fmt.Errorf("encode the catalog removal: %w", err)
	}
	return catalogCommand(resource.AgentCommandCatalogRemove, catalog.AgentID, input, now, now.Add(catalogCommandLifetime))
}

func catalogCommand(kind resource.AgentCommandType, agentID string, input []byte, now, expires time.Time) (resource.AgentCommand, error) {
	commandID, err := resource.NewResourceID()
	if err != nil {
		return resource.AgentCommand{}, err
	}
	operationID, err := resource.NewResourceID()
	if err != nil {
		return resource.AgentCommand{}, err
	}
	return resource.AgentCommand{CommandID: "cmd-" + string(commandID), AgentID: agentID, AgentOperationID: "op-" + string(operationID),
		Type: kind, Input: input, CreatedAt: now.UTC(), ExpiresAt: expires.UTC()}, nil
}

func installExpiry(now, catalogExpires time.Time) time.Time {
	if end := now.Add(catalogCommandLifetime); end.Before(catalogExpires) {
		return end
	}
	return catalogExpires
}

// keepCatalog handles a stored catalog that needs no new signature: it records
// an install the agent took but never answered, and sends again one that did not
// reach the agent. false means a new catalog must be signed.
func (s *ConfigCatalogService) keepCatalog(ctx context.Context, catalog *resource.ConfigCatalog, now time.Time) (bool, error) {
	switch catalog.Delivery {
	case resource.CatalogInstalled, resource.CatalogRefused:
		return true, nil
	case resource.CatalogInstalling:
	default: // never sent, or withdrawn: a new revision
		return false, nil
	}
	if now.Before(catalog.CommandExpiresAt) {
		return true, nil
	}
	if catalog.CommandDelivered {
		_, err := s.catalogs.RecordConfigCatalogResult(ctx, catalog.AgentID, catalog.OperationID, false, resource.CatalogUnanswered)
		return true, err
	}
	signed, err := s.catalogs.GetConfigCatalog(ctx, catalog.WorkspaceID, catalog.AssignmentID, catalog.HostID)
	if errors.Is(err, resource.ErrConfigCatalogNotFound) {
		return true, nil // the assignment is gone, and its catalogs with it
	}
	if err != nil {
		return true, err
	}
	// A revision another replica signed meanwhile is a conflict below.
	command, err := catalogCommand(resource.AgentCommandCatalogInstall, catalog.AgentID, signed.Envelope, now, installExpiry(now, catalog.ExpiresAt))
	if err != nil {
		return true, err
	}
	err = s.catalogs.QueueConfigCatalogCommand(ctx, catalog, resource.CatalogInstalling, command)
	if errors.Is(err, resource.ErrConflict) {
		return true, nil
	}
	return true, err
}

// issueCatalog signs and queues the catalog of one Host unless the stored one
// still has at least half its validity and was made from this version of the
// assignment. false means the Host has nothing it may hold.
func (s *ConfigCatalogService) issueCatalog(ctx context.Context, assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	hostID resource.ID, conflicts []resource.ConfigPlanConflict, decision *resource.ConfigPolicyDecision, now time.Time) (bool, error) {
	agent, err := s.agentBindings.HostAgent(ctx, assignment.WorkspaceID, string(hostID))
	if errors.Is(err, resource.ErrHostNotBound) {
		return false, nil // not served by an agent
	}
	if err != nil {
		return false, err
	}
	// An assignment stored before the ceiling may hold a longer window or
	// interval. Both are limited, so a catalog never expires before its next run.
	window := min(time.Duration(assignment.LocalWindowSeconds)*time.Second, resource.MaxLocalWindow)
	interval := min(time.Duration(assignment.LocalIntervalSeconds)*time.Second, resource.MaxLocalInterval)
	intervalSeconds := int(interval / time.Second)
	previous, err := s.catalogs.GetConfigCatalogState(ctx, assignment.WorkspaceID, assignment.ID, hostID)
	switch {
	case errors.Is(err, resource.ErrConfigCatalogNotFound):
		previous = nil
	case err != nil:
		return false, err
	case previous.AssignmentVersion == assignment.ResourceVersion && previous.AgentID == agent.ID &&
		previous.IntervalSeconds == intervalSeconds && now.Before(previous.IssuedAt.Add(window/2)) &&
		now.Before(previous.ExpiresAt):
		if kept, err := s.keepCatalog(ctx, previous, now); kept || err != nil {
			return true, err
		}
	}

	items, excluded, err := catalogItems(parsed, conflicts)
	if err != nil {
		return false, err
	}
	if len(items) == 0 {
		return false, nil
	}
	key := make([]byte, configv1.FingerprintKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return false, fmt.Errorf("make a fingerprint key: %w", err)
	}
	input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: items})
	if err != nil {
		return false, fmt.Errorf("encode the catalog input: %w", err)
	}
	revision := int64(1)
	if previous != nil {
		revision = previous.Revision + 1
	}
	timeout := min(interval-30*time.Second, maxCatalogTimeout)
	catalog := &agentv1.Catalog{ProtocolVersion: agentv1.ProtocolVersion, CatalogID: "cat-" + string(assignment.ID) + "-" + string(hostID),
		AgentID: agent.ID, HostID: string(hostID), AssignmentID: string(assignment.ID), Revision: revision,
		IssuedAt: now.UTC(), ExpiresAt: now.UTC().Add(window), IntervalSeconds: int64(interval / time.Second),
		TimeoutMillis: timeout.Milliseconds(), Input: input}
	envelope, err := agentv1.SealWith(s.catalogSigner, agentv1.KindCatalog, catalog)
	if err != nil {
		return false, fmt.Errorf("sign the catalog: %w", err)
	}
	install, err := catalogCommand(resource.AgentCommandCatalogInstall, agent.ID, envelope, now, installExpiry(now, catalog.ExpiresAt))
	if err != nil {
		return false, err
	}
	record := &resource.ConfigCatalog{WorkspaceID: assignment.WorkspaceID, AssignmentID: assignment.ID, HostID: hostID,
		CatalogID: catalog.CatalogID, AgentID: agent.ID, AssignmentVersion: assignment.ResourceVersion, Revision: revision,
		IssuedAt: catalog.IssuedAt, ExpiresAt: catalog.ExpiresAt, IntervalSeconds: intervalSeconds,
		ExcludedItems: excluded, Envelope: envelope,
		Delivery: resource.CatalogInstalling, OperationID: install.AgentOperationID, CommandExpiresAt: install.ExpiresAt}
	commands := []resource.AgentCommand{install}
	switch {
	case previous == nil:
	case previous.AgentID == agent.ID:
		record.ResultCode = previous.ResultCode
	case now.Before(previous.ExpiresAt) && previous.Delivery != resource.CatalogRemoved:
		// The Host moved to another agent: the old one forgets its catalog.
		remove, err := removeCatalogCommand(previous, now)
		if err != nil {
			return false, err
		}
		commands = append(commands, remove)
	}
	err = s.catalogs.SaveConfigCatalog(ctx, record, decision, commands...)
	// Another replica signed first, or the assignment changed: the next step decides again.
	if errors.Is(err, resource.ErrConflict) || errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		return true, nil
	}
	return true, err
}

// catalogItems returns the items of the revision a catalog may carry, without
// fingerprints, and the IDs of those left out: items that refer to a secret,
// items that require one left out, and items another assignment also manages.
// An item's requirements are kept among the items that remain.
func catalogItems(parsed *resource.ParsedConfiguration, conflicts []resource.ConfigPlanConflict) ([]configv1.TaskItem, []string, error) {
	all := make([]configv1.TaskItem, 0, len(parsed.Document.Items))
	for _, item := range parsed.Document.Items {
		all = append(all, configv1.TaskItem{ID: item.ID, Type: item.Type, Spec: item.Spec, Requires: item.Requires})
	}
	_, backed, err := resource.TaskSecretRefs(all)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]bool{}
	for id := range backed {
		out[id] = true
	}
	for _, conflict := range conflicts {
		out[conflict.ItemID] = true
	}
	// A dependent of an item left out is left out too.
	for changed := true; changed; {
		changed = false
		for _, item := range all {
			if !out[item.ID] && slices.ContainsFunc(item.Requires, func(id string) bool { return out[id] }) {
				out[item.ID], changed = true, true
			}
		}
	}
	included := map[string]bool{}
	for _, item := range all {
		included[item.ID] = !out[item.ID]
	}
	var items []configv1.TaskItem
	var excluded []string
	for _, item := range all {
		if out[item.ID] {
			excluded = append(excluded, item.ID)
			continue
		}
		item.Requires = resource.RequiresAmong(item.Requires, included)
		items = append(items, item)
	}
	return items, excluded, nil
}
