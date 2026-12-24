package operations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// The Ready condition of each Host, per engine. A Host stored without
// conditions holds the JSON value null. A Host has at most one Ready
// condition, so the join keeps each Host once.
const (
	readySQLite = `SELECT h.phase AS phase, json_extract(c.value, '$.status') AS status, json_extract(c.value, '$.reason') AS reason
		FROM managed_hosts h LEFT JOIN json_each(h.conditions) c
		ON CASE WHEN c.type = 'object' THEN json_extract(c.value, '$.type') END = 'Ready'`
	readyPostgres = `SELECT h.phase AS phase, c.value->>'status' AS status, c.value->>'reason' AS reason
		FROM managed_hosts h LEFT JOIN LATERAL (SELECT value FROM jsonb_array_elements(
			CASE WHEN jsonb_typeof(h.conditions::jsonb) = 'array' THEN h.conditions::jsonb ELSE '[]'::jsonb END)
			WHERE value->>'type' = 'Ready' LIMIT 1) c ON TRUE`
)

// Backlog reads what waits in one statement, so the numbers belong together.
// A queued run that needed approval waits from the decision, not the request.
func (s *Store) Backlog(ctx context.Context) (resource.Backlog, error) {
	ready := readySQLite
	if s.dialect == sqldialect.PostgreSQL {
		ready = readyPostgres
	}
	query := `SELECT 'approvals' AS kind, '' AS phase, '' AS status, '' AS reason, COUNT(*) AS n, '' AS since
			FROM operations WHERE state = ?
		UNION ALL SELECT 'schedules', '', '', '', COUNT(*), '' FROM schedules WHERE suspended_reason <> ''
		UNION ALL SELECT 'queued', '', '', '', COUNT(*), COALESCE(MIN(COALESCE(NULLIF(a.decided_at, ''), o.created_at)), '')
			FROM operations o LEFT JOIN operation_approvals a ON a.operation_id = o.id WHERE o.state = ?
		UNION ALL SELECT 'undelivered', '', '', '', COUNT(*), COALESCE(MIN(e.created_at), '')
			FROM outbox_deliveries d JOIN outbox_events e ON e.event_id = d.event_id
			WHERE d.consumer_group = ? AND d.delivered_at_ns = 0 AND d.quarantined_at_ns = 0
		UNION ALL SELECT 'hosts', phase, COALESCE(status, ''), COALESCE(reason, ''), COUNT(*), ''
			FROM (` + ready + `) AS hosts GROUP BY phase, status, reason`
	rows, err := s.db.QueryContext(ctx, s.bind(query), string(resource.OperationPendingApproval),
		string(resource.OperationQueued), eventing.ConsumerControlManager)
	if err != nil {
		return resource.Backlog{}, fmt.Errorf("read backlog: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "read backlog") }()

	backlog := resource.Backlog{Hosts: map[string]int{}}
	for rows.Next() {
		var kind, phase, status, reason string
		var n int
		var since sql.NullString
		if err := rows.Scan(&kind, &phase, &status, &reason, &n, &since); err != nil {
			return resource.Backlog{}, fmt.Errorf("scan backlog: %w", err)
		}
		at, err := sqldialect.ParseNullTime(since)
		if err != nil {
			return resource.Backlog{}, err
		}
		switch kind {
		case "approvals":
			backlog.PendingApprovals = n
		case "schedules":
			backlog.SuspendedSchedules = n
		case "queued":
			if at != nil {
				backlog.OldestQueued = *at
			}
		case "undelivered":
			if at != nil {
				backlog.OldestUndelivered = *at
			}
		case "hosts":
			backlog.Hosts[resource.HostCountState(resource.HostPhase(phase), resource.ConditionStatus(status), reason)] += n
		}
	}
	if err := rows.Err(); err != nil {
		return resource.Backlog{}, fmt.Errorf("iterate backlog: %w", err)
	}
	return backlog, nil
}
