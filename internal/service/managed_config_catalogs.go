package service

import (
	"context"
	"crypto"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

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
// in a protected environment is one the approval names. Items that refer to a
// secret are never in a catalog, nor are items that require one, nor items a
// second assignment also manages (ADR-079 §4: no secret values at rest on a
// Host); they are listed on the stored catalog. Delivery and removal are 71.2b.

// maxCatalogTimeout bounds one local run; it is shorter than the interval.
const maxCatalogTimeout = 15 * time.Minute

// ErrNoCatalogs: this server cannot issue catalogs.
var ErrNoCatalogs = errors.New("this server cannot issue config catalogs")

// UseCatalogSigner lets the service issue catalogs, signed with the
// controller's signing key.
func (s *ManagedResourceService) UseCatalogSigner(signer crypto.Signer) { s.catalogSigner = signer }

// CatalogSource returns the store of issued catalogs, or ErrNoCatalogs.
func (s *ManagedResourceService) CatalogSource() (resource.ConfigCatalogRepository, error) {
	if s.catalogs == nil || s.catalogSigner == nil || s.configurations == nil || s.agentBindings == nil ||
		s.standing == nil || s.identities == nil {
		return nil, ErrNoCatalogs
	}
	return s.catalogs, nil
}

// catalogsPerStep bounds the assignments one call looks at.
const catalogsPerStep = 200

// SyncConfigCatalogs issues or re-signs the catalogs of the workspace's
// assignments that opted in. One assignment's failure does not stop the others.
func (s *ManagedResourceService) SyncConfigCatalogs(ctx context.Context, workspaceID int, now time.Time) error {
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
			if !page[i].LocalConvergence || page[i].Mode != resource.ModeEnforce {
				continue
			}
			if err := s.issueCatalogs(ctx, &page[i], now); err != nil {
				failed = errors.Join(failed, fmt.Errorf("issue catalogs of assignment %s: %w", page[i].ID, err))
			}
		}
		if len(page) < catalogsPerStep {
			return failed
		}
	}
}

// issueCatalogs signs the catalogs the assignment's Hosts need now.
func (s *ManagedResourceService) issueCatalogs(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) error {
	parsed, err := s.parsedRevision(ctx, assignment.WorkspaceID, assignment)
	if errors.Is(err, resource.ErrConfigurationRevisionNotFound) || errors.Is(err, resource.ErrConfigurationNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	need, err := s.enforceNeed(ctx, assignment)
	if err != nil {
		return err
	}
	approval, _, reason, err := s.standingApproval(ctx, assignment, parsed, need)
	if err != nil || reason != "" {
		return err
	}
	if _, reason, err = s.storedPrincipal(ctx, assignment.UpdatedBy, assignment.UpdatedByTokenID, assignment.WorkspaceID, now); err != nil || reason != "" {
		return err
	}
	whole, suppressed, err := s.activePauses(ctx, assignment, now)
	if err != nil || whole != nil {
		return err
	}
	set, err := s.resolveTargets(ctx, assignment.WorkspaceID, assignment.Targets)
	if err != nil {
		return err
	}
	if len(set.Matched) > assignment.MaxTargets {
		return nil
	}
	var hostIDs []resource.ID
	for i := range set.Matched {
		id := set.Matched[i].Metadata.ID
		if slices.Contains(suppressed, id) || slices.Contains(need.protected, id) && (approval == nil || !slices.Contains(approval.ProtectedHosts, id)) {
			continue
		}
		hostIDs = append(hostIDs, id)
	}
	conflicts, err := s.planConflicts(ctx, assignment, parsed, hostIDs)
	if err != nil {
		return err
	}
	var failed error
	for _, id := range hostIDs {
		if err := s.issueCatalog(ctx, assignment, parsed, id, conflicts[id], now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("host %s: %w", id, err))
		}
	}
	return failed
}

// issueCatalog signs the catalog of one Host unless the stored one still has
// at least half its validity and was made from this version of the assignment.
func (s *ManagedResourceService) issueCatalog(ctx context.Context, assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	hostID resource.ID, conflicts []resource.ConfigPlanConflict, now time.Time) error {
	agent, err := s.agentBindings.HostAgent(ctx, assignment.WorkspaceID, string(hostID))
	if errors.Is(err, resource.ErrHostNotBound) {
		return nil // not served by an agent
	}
	if err != nil {
		return err
	}
	window := time.Duration(assignment.LocalWindowSeconds) * time.Second
	interval := time.Duration(assignment.LocalIntervalSeconds) * time.Second
	previous, err := s.catalogs.GetConfigCatalog(ctx, assignment.WorkspaceID, assignment.ID, hostID)
	switch {
	case errors.Is(err, resource.ErrConfigCatalogNotFound):
		previous = nil
	case err != nil:
		return err
	case previous.AssignmentVersion == assignment.ResourceVersion && previous.AgentID == agent.ID &&
		previous.IntervalSeconds == assignment.LocalIntervalSeconds && now.Before(previous.IssuedAt.Add(window/2)) &&
		now.Before(previous.ExpiresAt):
		return nil
	}

	items, excluded, err := catalogItems(parsed, conflicts)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	key := make([]byte, configv1.FingerprintKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("make a fingerprint key: %w", err)
	}
	input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: items})
	if err != nil {
		return fmt.Errorf("encode the catalog input: %w", err)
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
		return fmt.Errorf("sign the catalog: %w", err)
	}
	err = s.catalogs.SaveConfigCatalog(ctx, &resource.ConfigCatalog{WorkspaceID: assignment.WorkspaceID, AssignmentID: assignment.ID, HostID: hostID,
		CatalogID: catalog.CatalogID, AgentID: agent.ID, AssignmentVersion: assignment.ResourceVersion, Revision: revision,
		IssuedAt: catalog.IssuedAt, ExpiresAt: catalog.ExpiresAt, IntervalSeconds: assignment.LocalIntervalSeconds,
		ExcludedItems: excluded, Envelope: envelope})
	// Another replica signed first, or the assignment changed: the next step decides again.
	if errors.Is(err, resource.ErrConflict) || errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		return nil
	}
	return err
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
