package bootstrap

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
	job "github.com/machinarchy/machinarchy/internal/jobs/auditanchor"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// newAuditAnchor builds the anchor job and, when anchoring is required, the
// prune guard (ADR-063). Both are nil when the sink is off.
func newAuditAnchor(cfg bootconfig.AuditAnchorConfig, store auditanchor.Store, registerer prometheus.Registerer) (*job.Anchorer, domain.AnchorGuard, error) {
	if !cfg.Enabled() {
		return nil, nil, nil
	}
	var sink auditanchor.Sink
	switch cfg.Sink {
	case bootconfig.AuditAnchorFile:
		sink = auditanchor.FileSink{Path: cfg.File}
	case bootconfig.AuditAnchorHTTP:
		sink = auditanchor.NewHTTPSink(cfg.URL, cfg.Token)
	default:
		return nil, nil, fmt.Errorf("unknown audit anchor sink %q", cfg.Sink)
	}
	anchorer, err := job.New(store, sink, cfg.Interval, registerer, componentLogger("audit-anchor"))
	if err != nil {
		return nil, nil, fmt.Errorf("construct audit anchor: %w", err)
	}
	if !cfg.Required {
		return anchorer, nil, nil
	}
	return anchorer, job.Guard{Store: store, Interval: cfg.Interval}, nil
}
