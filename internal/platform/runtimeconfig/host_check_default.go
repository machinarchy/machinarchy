package runtimeconfig

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// oldSSHHostCheckSeconds is the default of reconciliation.sshHostCheckSeconds
// before ADR-114. It is written in the revisions of older servers.
const oldSSHHostCheckSeconds = 7 * 24 * 60 * 60

const hostCheckDefaultNote = "ADR-114: healthy SSH hosts are checked every 10 minutes, not every week; nobody had chosen another interval"

// replaceOldHostCheckDefault publishes the new default of
// reconciliation.sshHostCheckSeconds in place of a stored old one, unless a
// revision shows that somebody chose an interval (ADR-114 §3). The revision it
// publishes holds another value, so it acts once: a week that is published
// later stays.
func (s *Service) replaceOldHostCheckDefault(ctx context.Context) error {
	for {
		current, err := s.repo.Current(ctx)
		if err != nil {
			return err
		}
		if !hasOldHostCheckDefault(current.Config) {
			return nil
		}
		untouched, err := s.hostCheckNeverChosen(ctx)
		if err != nil {
			// An old revision that cannot be read must not stop the server.
			slog.Warn("cannot tell whether the stored SSH host check interval was chosen; it stays",
				"setting", "reconciliation.sshHostCheckSeconds", "error", err)
			return nil
		}
		if !untouched {
			return nil
		}
		next := current.Config
		next.Reconciliation.SSHHostCheckSeconds = defaultSSHHostCheckSeconds
		published, err := s.repo.Publish(domain.WithAuditActor(ctx, domain.AuditActor{Source: "bootstrap"}),
			current.Revision, next, 0, hostCheckDefaultNote, 0)
		if errors.Is(err, ErrConflict) {
			continue // another process published first: look at what it stored
		}
		if err != nil {
			return fmt.Errorf("replace the old SSH host check default: %w", err)
		}
		slog.Info("replaced an old default in the stored settings", "setting", "reconciliation.sshHostCheckSeconds",
			"old", oldSSHHostCheckSeconds, "new", defaultSSHHostCheckSeconds, "revision", published.Revision)
		return nil
	}
}

// hasOldHostCheckDefault reports a value nobody has to have chosen: the old
// default, or none, as in revisions stored before the setting existed.
func hasOldHostCheckDefault(c Config) bool {
	seconds := c.Reconciliation.SSHHostCheckSeconds
	return seconds == 0 || seconds == oldSSHHostCheckSeconds
}

func (s *Service) hostCheckNeverChosen(ctx context.Context) (bool, error) {
	const page = 200
	for before := uint64(0); ; {
		revisions, err := s.repo.ListRevisions(ctx, page, before)
		if err != nil {
			return false, err
		}
		for _, revision := range revisions {
			if !hasOldHostCheckDefault(revision.Config) {
				return false, nil
			}
			before = revision.Revision
		}
		if len(revisions) < page {
			return true, nil
		}
	}
}
