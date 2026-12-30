package controlmanager

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

var joinTokensNeedingAttention = prometheus.NewDesc("machinarchy_join_tokens_needing_attention",
	"Join tokens that end within a week, are full, or refused a server within a week.", []string{"reason"}, nil)

// joinTokenLister reads the join tokens; the store does.
type joinTokenLister interface {
	ListJoinTokens(ctx context.Context, workspaceID domain.WorkspaceID, cursor string, limit int) ([]resource.JoinToken, string, error)
}

// JoinTokenCollector counts the join tokens an owner has to look at (ADR-129
// §1), read from the database when scraped.
type JoinTokenCollector struct {
	source joinTokenLister
	logger *slog.Logger
}

// NewJoinTokenCollector reads from source.
func NewJoinTokenCollector(source joinTokenLister, logger *slog.Logger) *JoinTokenCollector {
	return &JoinTokenCollector{source: source, logger: logger}
}

// Describe implements prometheus.Collector.
func (c *JoinTokenCollector) Describe(ch chan<- *prometheus.Desc) { ch <- joinTokensNeedingAttention }

// Collect implements prometheus.Collector. A failed read reports nothing: zero
// would say that all is well.
func (c *JoinTokenCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), backlogTimeout)
	defer cancel()
	counts := map[string]int{}
	now, cursor := time.Now(), ""
	for {
		tokens, next, err := c.source.ListJoinTokens(ctx, domain.DefaultWorkspaceID, cursor, resource.MaxPageSize)
		if err != nil {
			c.logger.Warn("read the join tokens for /metrics", "error", err)
			return
		}
		for _, token := range tokens {
			for _, warning := range token.Warnings(now) {
				counts[warning]++
			}
		}
		if cursor = next; cursor == "" {
			break
		}
	}
	for warning, label := range map[string]string{resource.JoinTokenEndsSoon: "ends_soon", resource.JoinTokenFull: "full",
		resource.JoinTokenRefused: "refused"} {
		ch <- prometheus.MustNewConstMetric(joinTokensNeedingAttention, prometheus.GaugeValue, float64(counts[warning]), label)
	}
}
