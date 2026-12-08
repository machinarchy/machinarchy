package ssh

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// ItemSecrets resolves the secrets Configuration items refer to.
type ItemSecrets = core.ItemSecrets

// bindSecrets resolves and binds what the task sends this Host.
func (a *Adapter) bindSecrets(ctx context.Context, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (*core.TaskSecrets, string) {
	auditor, _ := a.sink.Operations.(resource.SecretResolutionAuditor)
	return core.BindTaskSecrets(ctx, core.SecretDispatch{Secrets: a.deps.ItemSecrets, Auditor: auditor, Logger: a.sink.Logger,
		Request: secrets.ResolutionRequest{WorkloadID: secrets.WorkloadDispatcher, Purpose: secrets.PurposeConfigurationItem,
			WorkspaceID: host.Metadata.WorkspaceID, AccessProfileID: string(revision.ProfileID), AccessProfileRevision: revision.Revision,
			HostID: string(host.Metadata.ID), OperationID: string(d.Operation.ID)}}, d.Operation.Spec.Task)
}
