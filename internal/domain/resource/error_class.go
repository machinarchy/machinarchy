package resource

// ErrorClass says why a target did not succeed. These are the classes the
// controller writes; a Host's agent or executor may report a code of its own,
// which is stored as it came, so readers must accept a value not listed here.
type ErrorClass string

const (
	// Outcomes any dispatcher can report.
	ErrorClassCancelled                 ErrorClass = "cancelled"
	ErrorClassTimeout                   ErrorClass = "timeout"
	ErrorClassOutcomeUnknown            ErrorClass = "outcome_unknown"
	ErrorClassOperationDeadlineExceeded ErrorClass = "operation_deadline_exceeded"
	ErrorClassWorkerStopped             ErrorClass = "worker_stopped"
	ErrorClassWorkerPanic               ErrorClass = "worker_panic"
	ErrorClassDispatchLost              ErrorClass = "dispatch_lost"

	// The target was refused before anything was sent.
	ErrorClassExecutionDenied          ErrorClass = "execution_denied"
	ErrorClassInvalidInput             ErrorClass = "invalid_input"
	ErrorClassHostSnapshotStale        ErrorClass = "host_snapshot_stale"
	ErrorClassAccessProfileUnavailable ErrorClass = "access_profile_unavailable"
	ErrorClassTargetNotAllowed         ErrorClass = "target_not_allowed"
	ErrorClassConnectorAtCapacity      ErrorClass = "connector_at_capacity"

	// Reaching the Host over SSH.
	ErrorClassHostKeyRejected      ErrorClass = "host_key_rejected"
	ErrorClassAuthenticationFailed ErrorClass = "authentication_failed"
	ErrorClassConnectionRefused    ErrorClass = "connection_refused"
	ErrorClassConnectionFailed     ErrorClass = "connection_failed"
	// ErrorClassConnectionTimedOut: the Host did not answer in time before
	// anything was sent. A timeout during the launch is remote_execution_failed.
	ErrorClassConnectionTimedOut ErrorClass = "connection_timed_out"
	// ErrorClassHostNameNotResolved: DNS does not know the Host's name, so
	// nothing was sent. A detached launch reports it under this name too.
	ErrorClassHostNameNotResolved   ErrorClass = "host_name_not_resolved"
	ErrorClassRemoteExecutionFailed ErrorClass = "remote_execution_failed"

	// The executor on an SSH Host.
	ErrorClassExecutorUnavailable      ErrorClass = "executor_unavailable"
	ErrorClassExecutorChecksumMismatch ErrorClass = "executor_checksum_mismatch"
	ErrorClassExecutorUnsupported      ErrorClass = "executor_unsupported"
	ErrorClassExecutorInstallFailed    ErrorClass = "executor_install_failed"
	ErrorClassExecutionFailed          ErrorClass = "execution_failed"
	ErrorClassOutputWithheld           ErrorClass = "output_withheld"

	// Launching and following a detached run.
	ErrorClassDetachedUnsupported        ErrorClass = "detached_unsupported"
	ErrorClassLaunchFailed               ErrorClass = "launch_failed"
	ErrorClassLaunchInvalid              ErrorClass = "launch_invalid"
	ErrorClassLaunchHostKeyRejected      ErrorClass = "launch_host_key_rejected"
	ErrorClassLaunchAuthenticationFailed ErrorClass = "launch_authentication_failed"
	ErrorClassLaunchConnectionRefused    ErrorClass = "launch_connection_refused"
	ErrorClassLaunchAccessUnavailable    ErrorClass = "launch_access_unavailable"
	ErrorClassLaunchConnectorAtCapacity  ErrorClass = "launch_connector_at_capacity"
	ErrorClassLaunchTargetNotAllowed     ErrorClass = "launch_target_not_allowed"
	ErrorClassLaunchConnectionFailed     ErrorClass = "launch_connection_failed"
	ErrorClassStateMissing               ErrorClass = "state_missing"
	ErrorClassRunnerVersionUnsupported   ErrorClass = "runner_version_unsupported"
	ErrorClassSupervisorLost             ErrorClass = "supervisor_lost"
	ErrorClassUnreachable                ErrorClass = "unreachable"
	ErrorClassUnreachableDuringCancel    ErrorClass = "unreachable_during_cancel"

	// Agent Hosts.
	ErrorClassNotAnAgentHost          ErrorClass = "not_an_agent_host"
	ErrorClassAgentNotBound           ErrorClass = "agent_not_bound"
	ErrorClassAgentVersionUnsupported ErrorClass = "agent_version_unsupported"
	ErrorClassAgentGatewayUnavailable ErrorClass = "agent_gateway_unavailable"
	ErrorClassAgentCommandUndelivered ErrorClass = "agent_command_undelivered"
	ErrorClassAssignmentSuperseded    ErrorClass = "assignment_superseded"
	// ErrorClassStaleAssignment: the result came after its Host's binding was
	// replaced or its agent revoked.
	ErrorClassStaleAssignment ErrorClass = "stale_assignment"
	ErrorClassNoResult        ErrorClass = "no_result"

	// Secrets of a configuration task.
	ErrorClassSecretDenied      ErrorClass = "secret_access_denied"
	ErrorClassSecretUnavailable ErrorClass = "secret_unavailable"
	ErrorClassAuditUnavailable  ErrorClass = "audit_unavailable"

	// Configuration results (item provider contract §6).
	// ErrorClassItemsFailed: the task ran and gave item results, and at least
	// one item did not succeed. The results are kept.
	ErrorClassItemsFailed ErrorClass = "items_failed"
	// ErrorClassItemsSkipped: no item failed, but at least one was skipped
	// because a dependency stopped it (ADR-084 §7). The results are kept.
	ErrorClassItemsSkipped ErrorClass = "items_skipped"
	// ErrorClassInvalidResult: the Host's answer does not match what was asked.
	ErrorClassInvalidResult ErrorClass = "invalid_result"

	// Collecting facts.
	ErrorClassFactsCollectionFailed ErrorClass = "facts_collection_failed"
	ErrorClassInvalidFacts          ErrorClass = "invalid_facts"
	ErrorClassFactsNotStored        ErrorClass = "facts_not_stored"

	// Preparing the privileged executor.
	ErrorClassApprovalMissing      ErrorClass = "approval_missing"
	ErrorClassAuditFailed          ErrorClass = "audit_failed"
	ErrorClassSudoUnavailable      ErrorClass = "sudo_unavailable"
	ErrorClassSystemdUnavailable   ErrorClass = "systemd_unavailable"
	ErrorClassLoginUserUnsupported ErrorClass = "login_user_unsupported"
	ErrorClassLoginUserUnknown     ErrorClass = "login_user_unknown"
	// ErrorClassLoginUserChanged: the Host's access entry is not the one that was
	// shown.
	ErrorClassLoginUserChanged ErrorClass = "login_user_changed"
	ErrorClassAgentInstalled   ErrorClass = "agent_installed"
	ErrorClassPrepareFailed    ErrorClass = "prepare_failed"
	// ErrorClassAllowListChanged: the Host's list is not the one that was shown.
	ErrorClassAllowListChanged ErrorClass = "allow_list_changed"
	// ErrorClassAllowListChangedLate: it changed after other parts were written.
	ErrorClassAllowListChangedLate ErrorClass = "allow_list_changed_late"
	ErrorClassAllowListUnreadable  ErrorClass = "allow_list_unreadable"
)
