// Package resources implements the persistence shared by the SQLite and
// PostgreSQL adapters for canonical managed resources. Engine-specific SQL
// placeholders are selected by the adapter at construction time; lifecycle
// rules remain in internal/domain/resource.
//
// The work is split by cluster: core (shared state and helpers), hosts,
// operations (also agent commands, facts, schedules, outbox) and configs
// (configurations, workflows and their runs). Store composes them.
package resources

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/configs"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/resources/hosts"
	"github.com/machinarchy/machinarchy/internal/store/resources/operations"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// Store implements every managed-resource repository by embedding the cluster
// stores. Their exported method sets must stay disjoint.
type Store struct {
	*core.Core
	*hosts.HostStore
	*operations.OperationStore
	*configs.ConfigStore
}

// DataCipher seals Operation data at rest.
type DataCipher = core.DataCipher

// NewDataCipher builds a DataCipher over keys.
var NewDataCipher = core.NewDataCipher

// SealConfigurations seals the configuration texts of earlier releases.
var SealConfigurations = configs.SealConfigurations

// ErrUnsealedData reports Operation data that is not sealed for its row.
var ErrUnsealedData = core.ErrUnsealedData

// InsertHostEvent writes a Host event and its delivery in tx.
var InsertHostEvent = core.InsertHostEvent

// AgentCommandChannel is the PostgreSQL channel that carries the ID of an
// agent with a newly queued command.
const AgentCommandChannel = operations.AgentCommandChannel

// HostKeysQuery pages through every Host in (workspace, ID) order.
const HostKeysQuery = operations.HostKeysQuery

// Queries whose plans are checked by a test: they run often, or while an agent
// waits, so a long history must not slow them.
const (
	UnsweptOperationsQuery     = operations.UnsweptOperationsQuery
	ConfigPlanByOperationQuery = configs.ConfigPlanByOperationQuery

	ActiveConfigRolloutKeysQuery = configs.ActiveConfigRolloutKeysQuery
	ActiveWorkflowRunKeysQuery   = configs.ActiveWorkflowRunKeysQuery
)

// The queries of the lists, for the same test.
var (
	ConfigPlanListQuery    = configs.ConfigPlanListQuery
	ConfigRolloutListQuery = configs.ConfigRolloutListQuery
	WorkflowRunListQuery   = configs.WorkflowRunListQuery
)

// OldWorkQueries find the finished work of each kind, oldest first.
var OldWorkQueries = configs.OldWorkQueries

// OverdueCapabilityTargetsQuery finds agent requests whose result is late.
var OverdueCapabilityTargetsQuery = operations.OverdueCapabilityTargetsQuery

// New creates a Store.
func New(db *sql.DB, dialect sqldialect.Dialect, cipher *DataCipher, logger *slog.Logger,
	appendAudit func(context.Context, *sql.Tx, domain.AuditEvent) error) (*Store, error) {
	c, err := core.New(db, dialect, cipher, logger, appendAudit)
	if err != nil {
		return nil, err
	}
	ops := operations.New(c)
	return &Store{Core: c, HostStore: hosts.New(c), OperationStore: ops, ConfigStore: configs.New(c, ops)}, nil
}

// EndWaitingOf ends what a user started that waits for approval and of which
// nothing has run. Called inside the transaction that removes the member, it is
// part of it.
func (s *Store) EndWaitingOf(ctx context.Context, workspaceID domain.WorkspaceID, userID int, now time.Time) error {
	// What owns Operations comes first, as everywhere (core.InTx).
	if err := s.AbortWaitingOf(ctx, workspaceID, userID, now); err != nil {
		return err
	}
	return s.CancelWaitingOf(ctx, workspaceID, userID, now)
}

var (
	_ resource.AccessProfileRepository          = (*Store)(nil)
	_ resource.AgentDeliveryRepository          = (*Store)(nil)
	_ resource.CapabilityRepository             = (*Store)(nil)
	_ resource.ConfigCatalogRepository          = (*Store)(nil)
	_ resource.ConfigEnforcementPauseRepository = (*Store)(nil)
	_ resource.ConfigEnforcementRepository      = (*Store)(nil)
	_ resource.ConfigFindingRepository          = (*Store)(nil)
	_ resource.ConfigPolicyRepository           = (*Store)(nil)
	_ resource.ConfigReconciliationRepository   = (*Store)(nil)
	_ resource.ConfigRolloutRepository          = (*Store)(nil)
	_ resource.ConfigStandingApprovalRepository = (*Store)(nil)
	_ resource.ConfigurationRepository          = (*Store)(nil)
	_ resource.FactsRefreshRepository           = (*Store)(nil)
	_ resource.HostGroupRepository              = (*Store)(nil)
	_ resource.HostPackagesRepository           = (*Store)(nil)
	_ resource.HostRelationshipRepository       = (*Store)(nil)
	_ resource.HostRepository                   = (*Store)(nil)
	_ resource.IdempotencyRepository            = (*Store)(nil)
	_ resource.OperationApprovalRepository      = (*Store)(nil)
	_ resource.OperationExportRecorder          = (*Store)(nil)
	_ resource.OperationRepository              = (*Store)(nil)
	_ resource.OutputExpirer                    = (*Store)(nil)
	_ resource.ScheduleFiringRepository         = (*Store)(nil)
	_ resource.ScheduleRepository               = (*Store)(nil)
	_ resource.RunTemplateRepository            = (*Store)(nil)
	_ resource.SecretResolutionAuditor          = (*Store)(nil)
	_ resource.WorkDeleter                      = (*Store)(nil)
	_ resource.WorkflowRepository               = (*Store)(nil)
	_ resource.WorkflowRunRepository            = (*Store)(nil)
)
