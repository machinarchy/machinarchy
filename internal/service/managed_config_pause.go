package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Maintenance windows and suppression (vision F3). A pause keeps the Control
// Manager from applying drift of one assignment, or of one Host of it, until it
// ends. Drift is still checked and shown. Pausing only lowers what the
// controller does; setting or ending one needs the role where the assignment
// acts (requirePauser). Every pause and every early end is audited with its
// reason.

// ErrNoPauses: this server cannot store windows and suppressions.
var ErrNoPauses = fmt.Errorf("%w: this server cannot pause enforcement", domain.ErrInvalidInput)

// pausable validates the repository and the person's access to pause. To
// change a pause the permissions are needed in one environment at least;
// requirePauser then checks the assignment's.
func (s *ConfigEnforcementService) pausable(principal domain.Principal, permissions ...domain.Permission) error {
	if err := s.reader.authorizeConfigurationWork(principal, permissions...); err != nil {
		return err
	}
	if s.pauses == nil {
		return ErrNoPauses
	}
	return nil
}

// PauseConfigEnforcement sets a maintenance window (start and end given) or a
// suppression (start zero: it begins now), optionally for one Host. hostID is
// allowed only for a suppression.
func (s *ConfigEnforcementService) PauseConfigEnforcement(ctx context.Context, principal domain.Principal, ref, kind string, hostID resource.ID,
	start, end time.Time, reason string) (*resource.ConfigEnforcementPause, error) {
	if err := s.pausable(principal, domain.PermissionInventoryWrite, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	if err := s.assignmentService.requirePauser(ctx, principal, assignment); err != nil {
		return nil, err
	}
	if hostID != "" {
		if err := hostID.Validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid host ID", domain.ErrInvalidInput)
		}
		if _, err := s.hosts.GetHost(ctx, principal.WorkspaceID, hostID); err != nil {
			return nil, err
		}
	}
	pause, err := resource.NewConfigEnforcementPause(principal.WorkspaceID, assignment.ID, kind, hostID, start, end, reason,
		principal.UserID, principal.APITokenID, time.Now())
	if err != nil {
		return nil, err
	}
	if err := s.pauses.CreateConfigEnforcementPause(ctx, pause); err != nil {
		return nil, err
	}
	return pause, nil
}

// ResumeConfigEnforcement ends a pause early.
func (s *ConfigEnforcementService) ResumeConfigEnforcement(ctx context.Context, principal domain.Principal, ref, pauseRef string) error {
	if err := s.pausable(principal, domain.PermissionInventoryWrite, domain.PermissionRunsExecute); err != nil {
		return err
	}
	pauseID, err := resource.ParseResourceID(pauseRef)
	if err != nil {
		return fmt.Errorf("%w: invalid pause ID", domain.ErrInvalidInput)
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return err
	}
	if err := s.assignmentService.requirePauser(ctx, principal, assignment); err != nil {
		return err
	}
	return s.pauses.DeleteConfigEnforcementPause(ctx, principal.WorkspaceID, assignment.ID, pauseID)
}

// ListConfigEnforcementPauses lists the windows and suppressions of an
// assignment that have not ended.
func (s *ConfigEnforcementService) ListConfigEnforcementPauses(ctx context.Context, principal domain.Principal, ref string) ([]resource.ConfigEnforcementPause, error) {
	if err := s.pausable(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	return s.openPauses(ctx, assignment, time.Now())
}

// openPauses are the pauses of the assignment that have not ended at now.
func (s *ConfigEnforcementService) openPauses(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) ([]resource.ConfigEnforcementPause, error) {
	if s.pauses == nil {
		return []resource.ConfigEnforcementPause{}, nil
	}
	pauses, err := s.pauses.ListConfigEnforcementPauses(ctx, assignment.WorkspaceID, assignment.ID, now)
	if err != nil {
		return nil, err
	}
	if pauses == nil {
		pauses = []resource.ConfigEnforcementPause{}
	}
	return pauses, nil
}

// activePauses splits the pauses holding at now into one that stops the whole
// assignment (the one that ends last) and the Hosts that are suppressed.
func (s *ConfigEnforcementService) activePauses(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigEnforcementPause, []resource.ID, error) {
	open, err := s.openPauses(ctx, assignment, now)
	if err != nil {
		return nil, nil, err
	}
	var whole *resource.ConfigEnforcementPause
	var hosts []resource.ID
	for i := range open {
		if !open[i].Active(now) {
			continue
		}
		if open[i].HostID != "" {
			hosts = append(hosts, open[i].HostID)
		} else if whole == nil || open[i].EndsAt.After(whole.EndsAt) {
			whole = &open[i]
		}
	}
	return whole, hosts, nil
}

// pauseText says what a whole-assignment pause is, for a check's message.
func pauseText(p *resource.ConfigEnforcementPause) string {
	what := "a maintenance window"
	if p.Kind == resource.PauseSuppression {
		what = "enforcement is suppressed"
	}
	return fmt.Sprintf("%s until %s (%s)", what, p.EndsAt.UTC().Format(time.RFC3339), p.Reason)
}
