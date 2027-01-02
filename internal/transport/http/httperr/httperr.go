// Package httperr writes the single JSON error format of the HTTP API:
//
//	{"error": "human-readable message", "code": "machine_readable_code"}
//
// "error" is kept for existing clients; "code" is stable and meant for
// programs. Handlers return errors through Write or FromError instead of
// building ad hoc maps.
package httperr

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// Codes returned in Body.Code.
const (
	CodeInvalidRequest   = "invalid_request"
	CodeUnauthorized     = "unauthorized"
	CodePermissionDenied = "permission_denied"
	CodeNotFound         = "not_found"
	CodeConflict         = "conflict"
	// CodeAgentOnTwoMachines: two machines use the agent identity of a host that
	// was asked for something (ADR-134 §2).
	CodeAgentOnTwoMachines = "agent_on_two_machines"
	// CodeAlreadyExists: a resource with that name exists (a 409 that a
	// newer revision cannot fix).
	CodeAlreadyExists  = "already_exists"
	CodeTargetsChanged = "targets_changed"
	// CodeIdempotencyKeyReused: the key named a different request before.
	CodeIdempotencyKeyReused = "idempotency_key_reused"
	// CodeProtectedEnvironment: a guarded call touched a protected
	// environment without confirming its name (the message lists the names).
	CodeProtectedEnvironment = "protected_environment_confirmation_required"
	// CodeExecutionNotAllowed: the execution policy refuses the command.
	CodeExecutionNotAllowed = "execution_not_allowed"
	// CodeSecondFactorRequired: the account has a second factor and the request
	// has no code. CodeSecondFactorInvalid: the code is wrong or used.
	// CodeSecondFactorLocked: codes are refused for a while (Retry-After); a
	// recovery code still works.
	CodeSecondFactorRequired = "second_factor_required"
	CodeSecondFactorInvalid  = "second_factor_invalid"
	CodeSecondFactorLocked   = "second_factor_locked"
	// CodeSecondFactorSetupRequired: owners need a second factor here, and this
	// one has none; the session can only set it up.
	CodeSecondFactorSetupRequired = "second_factor_setup_required"
	// CodeSecondFactorSetupExpired: no setup of this session waits for a code.
	CodeSecondFactorSetupExpired = "second_factor_setup_expired"
	// CodeFreshCodeRequired: this action needs a code in the header
	// Machinarchy-Code; nothing has happened. CodeFreshCodeNeedsFactor: and the
	// account has no second factor that could show one.
	CodeFreshCodeRequired    = "fresh_code_required"
	CodeFreshCodeNeedsFactor = "fresh_code_needs_second_factor"
	CodeTooManyRequests      = "too_many_requests"
	// CodeRunRequestLimit: this person asked an owner for a run as often as they
	// may (ADR-139 §8). 409 and not 429: waiting a few seconds does not help.
	CodeRunRequestLimit = "run_request_limit"
	// CodeAuthorRoleMissing: the approval does not name every environment where
	// whoever started the run may not run commands. It goes on waiting.
	CodeAuthorRoleMissing = "author_role_missing"
	CodeUnavailable       = "unavailable"
	// CodeDatabaseUnavailable: the server runs and cannot reach its database.
	// Its 503 has Retry-After.
	CodeDatabaseUnavailable = "database_unavailable"
	// CodeTimeout: the request, or what it waited for, reached a time limit.
	CodeTimeout = "timeout"
	// CodeClientClosed is for the log and the metrics; nobody reads the answer.
	CodeClientClosed = "client_closed_request"
	CodeInternal     = "internal"
)

// Body is the error response document.
type Body struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// Write sends an error response.
func Write(c echo.Context, status int, code, message string) error {
	return c.JSON(status, Body{Error: message, Code: code})
}

// CodeFor returns the default code for an HTTP status.
func CodeFor(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge, http.StatusMethodNotAllowed:
		return CodeInvalidRequest
	case http.StatusUnauthorized:
		return CodeUnauthorized
	case http.StatusForbidden:
		return CodePermissionDenied
	case http.StatusNotFound:
		return CodeNotFound
	case http.StatusConflict:
		return CodeConflict
	case http.StatusTooManyRequests:
		return CodeTooManyRequests
	case http.StatusServiceUnavailable:
		return CodeUnavailable
	case http.StatusGatewayTimeout:
		return CodeTimeout
	}
	if status >= 500 {
		return CodeInternal
	}
	return CodeInvalidRequest
}

// Status writes message with the default code for status.
func Status(c echo.Context, status int, message string) error {
	return Write(c, status, CodeFor(status), message)
}

// Handler is the Echo HTTPErrorHandler: errors that escape handlers, and the
// framework's own (unknown route, method not allowed, body too large,
// panics recovered by middleware), use the same JSON shape.
func Handler(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}
	status, message := http.StatusInternalServerError, "request failed"
	var httpError *echo.HTTPError
	if errors.As(err, &httpError) {
		status = httpError.Code
		if text, ok := httpError.Message.(string); ok && status < 500 {
			message = text
		} else if status < 500 {
			message = http.StatusText(status)
		}
	}
	var writeErr error
	if c.Request().Method == http.MethodHead {
		writeErr = c.NoContent(status)
	} else {
		writeErr = Status(c, status, message)
	}
	if writeErr != nil {
		c.Logger().Error(writeErr)
	}
}

// BadRequest reports a malformed request.
func BadRequest(c echo.Context, message string) error {
	if message == "" {
		message = "invalid request"
	}
	return Write(c, http.StatusBadRequest, CodeInvalidRequest, message)
}

// Unauthorized reports a missing or invalid credential.
func Unauthorized(c echo.Context) error {
	return Write(c, http.StatusUnauthorized, CodeUnauthorized, "unauthorized")
}

// Mapping is one domain error and the response it produces.
type Mapping struct {
	Target  error
	Status  int
	Code    string
	Message string // empty: use the error text, which must then be safe to show
}

// Map builds a Mapping that answers with status and the default code for it.
// An empty message uses the error text, which must then be safe to show.
func Map(target error, status int, message string) Mapping {
	return Mapping{Target: target, Status: status, Code: CodeFor(status), Message: message}
}

// deletedByAge ends the message about work that retention may have deleted
// (ADR-119 §4). Nothing remembers a deleted ID, so it does not claim more.
const deletedByAge = "; finished work is deleted after its retention"

// common maps errors shared by every API surface. Their messages are fixed
// so internal details never leak.
var common = []Mapping{
	// Before the two below, which it also is: the message adds what the caller
	// can do instead (ADR-139 §1).
	{domain.ErrRunNotGranted, http.StatusForbidden, CodePermissionDenied, ""},
	{domain.ErrRunRequestLimit, http.StatusConflict, CodeRunRequestLimit, ""},
	// Before ErrPermissionDenied, which it also is: the message names the
	// environments the caller lacks a role in (ADR-111 §4).
	{domain.ErrEnvironmentRoleMissing, http.StatusForbidden, CodePermissionDenied, ""},
	{domain.ErrPermissionDenied, http.StatusForbidden, CodePermissionDenied, "permission denied"},
	// A fresh code (ADR-123 §5). 403 and not 401: the session is still good.
	{domain.ErrFreshCodeRequired, http.StatusForbidden, CodeFreshCodeRequired, domain.ErrFreshCodeRequired.Error()},
	{domain.ErrFreshCodeNeedsFactor, http.StatusForbidden, CodeFreshCodeNeedsFactor, domain.ErrFreshCodeNeedsFactor.Error()},
	{domain.ErrRecoveryCodeNotFresh, http.StatusForbidden, CodeSecondFactorInvalid, domain.ErrRecoveryCodeNotFresh.Error()},
	{domain.ErrWrongCode, http.StatusForbidden, CodeSecondFactorInvalid, domain.ErrWrongCode.Error()},
	{domain.ErrCodesStopped, http.StatusTooManyRequests, CodeSecondFactorLocked, ""},
	// The message names the program and the allowed patterns, never the
	// arguments (domain.ExecutionPolicy.Check).
	{domain.ErrExecutionNotAllowed, http.StatusForbidden, CodeExecutionNotAllowed, ""},
	{domain.ErrBusy, http.StatusServiceUnavailable, CodeUnavailable, domain.ErrBusy.Error()},
	{resource.ErrTargetsChanged, http.StatusConflict, CodeTargetsChanged, resource.ErrTargetsChanged.Error()},
	{resource.ErrIdempotencyKeyReused, http.StatusConflict, CodeIdempotencyKeyReused, resource.ErrIdempotencyKeyReused.Error()},
	{resource.ErrConflict, http.StatusConflict, CodeConflict, "resource revision conflict"},
	{resource.ErrOperationNotFinished, http.StatusConflict, CodeConflict, resource.ErrOperationNotFinished.Error()},
	{resource.ErrNotPendingApproval, http.StatusConflict, CodeConflict, resource.ErrNotPendingApproval.Error()},
	{resource.ErrApprovalExpired, http.StatusConflict, CodeConflict, resource.ErrApprovalExpired.Error()},
	{resource.ErrSelfApproval, http.StatusForbidden, CodePermissionDenied, resource.ErrSelfApproval.Error()},
	{resource.ErrAuthorGone, http.StatusConflict, CodeConflict, resource.ErrAuthorGone.Error()},
	{resource.ErrAuthorNotOwner, http.StatusConflict, CodeConflict, resource.ErrAuthorNotOwner.Error()},
	// The message names the environments; only an owner gets this far.
	{resource.ErrAuthorRoleMissing, http.StatusConflict, CodeAuthorRoleMissing, ""},
	{resource.ErrNobodyCanApprove, http.StatusConflict, CodeConflict, resource.ErrNobodyCanApprove.Error()},
	{resource.ErrPrepareNeedsApproval, http.StatusForbidden, CodePermissionDenied, resource.ErrPrepareNeedsApproval.Error()},
	{domain.ErrOnlyOwnerWait, http.StatusForbidden, CodePermissionDenied, ""},
	{resource.ErrEnforceSelfApproval, http.StatusForbidden, CodePermissionDenied, resource.ErrEnforceSelfApproval.Error()},
	// The text says who set up which account and when the wait ends (ADR-122).
	// Only an owner gets this far, and owners may list the members.
	{domain.ErrOnePerson, http.StatusForbidden, CodePermissionDenied, ""},
	{resource.ErrAlreadyExists, http.StatusConflict, CodeAlreadyExists, resource.ErrAlreadyExists.Error()},
	// The message says what to do; it holds at most a secret ID of the caller's workspace.
	{secrets.ErrNameTaken, http.StatusConflict, CodeAlreadyExists, ""},
	{resource.ErrHostNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrOperationNotFound, http.StatusNotFound, CodeNotFound, "there is no such run" + deletedByAge},
	{resource.ErrDefaultAccessInUse, http.StatusConflict, CodeConflict, ""},
	{resource.ErrDefaultAccessNeedsKey, http.StatusConflict, CodeConflict, ""},
	{resource.ErrAccessProfileNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrHostGroupNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrHostRelationshipNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrHostRelationshipLimit, http.StatusConflict, CodeConflict, resource.ErrHostRelationshipLimit.Error()},
	{resource.ErrHostRelationshipHostLimit, http.StatusConflict, CodeConflict, resource.ErrHostRelationshipHostLimit.Error()},
	{resource.ErrScheduleNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrConfigurationNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrFileNotFound, http.StatusNotFound, CodeNotFound, resource.ErrFileNotFound.Error()},
	{resource.ErrCompliancePackNotFound, http.StatusNotFound, CodeNotFound, resource.ErrCompliancePackNotFound.Error()},
	{resource.ErrConfigPolicyNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrConfigPolicyRevisionNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrConfigPolicyLimit, http.StatusConflict, CodeConflict, resource.ErrConfigPolicyLimit.Error()},
	{resource.ErrConfigurationRevisionNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrConfigurationRevisionDigest, http.StatusConflict, CodeConflict, resource.ErrConfigurationRevisionDigest.Error()},
	{resource.ErrConfigAssignmentNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrConfigItemNotFound, http.StatusNotFound, CodeNotFound, resource.ErrConfigItemNotFound.Error()},
	{resource.ErrConfigEnforcementPauseNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrConfigPlanNotFound, http.StatusNotFound, CodeNotFound, "there is no such plan" + deletedByAge},
	{resource.ErrConfigApplyNotFound, http.StatusNotFound, CodeNotFound, resource.ErrConfigApplyNotFound.Error()},
	{resource.ErrConfigPlanInProgress, http.StatusConflict, CodeConflict, resource.ErrConfigPlanInProgress.Error()},
	// The message says what no longer holds; it names no item content.
	{resource.ErrConfigPlanNotApplicable, http.StatusConflict, CodeConflict, ""},
	// The message names the Config Policies, revisions and rules.
	{resource.ErrConfigPolicyBlocked, http.StatusConflict, CodeConflict, ""},
	{resource.ErrConfigRolloutNotFound, http.StatusNotFound, CodeNotFound, "there is no such rollout" + deletedByAge},
	// The message says what does not hold.
	{resource.ErrConfigRolloutRefused, http.StatusConflict, CodeConflict, ""},
	{resource.ErrRunTemplateNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrImportNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	// The message says how many files are kept.
	{resource.ErrImportFileGone, http.StatusConflict, CodeConflict, ""},
	{resource.ErrRunTemplateRevisionNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrWorkflowNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrWorkflowVersionNotFound, http.StatusNotFound, CodeNotFound, "resource not found"},
	{resource.ErrWorkflowRunNotFound, http.StatusNotFound, CodeNotFound, "there is no such workflow run" + deletedByAge},
	// The message says what does not hold.
	{resource.ErrWorkflowRunRefused, http.StatusConflict, CodeConflict, ""},
	// The message names the unfinished run only when the caller may see it.
	{resource.ErrWorkflowHostBusy, http.StatusConflict, CodeConflict, ""},
	// Before ErrConfigApplyInProgress, which it also is.
	{resource.ErrConfigRolloutInProgress, http.StatusConflict, CodeConflict, resource.ErrConfigRolloutInProgress.Error()},
	{resource.ErrConfigApplyInProgress, http.StatusConflict, CodeConflict, resource.ErrConfigApplyInProgress.Error()},
	{resource.ErrConfigurationInUse, http.StatusConflict, CodeConflict, resource.ErrConfigurationInUse.Error()},
	{resource.ErrHostGroupInUse, http.StatusConflict, CodeConflict, resource.ErrHostGroupInUse.Error()},
	{domain.ErrEnvironmentUnknown, http.StatusUnprocessableEntity, CodeInvalidRequest, domain.ErrEnvironmentUnknown.Error()},
	{domain.ErrAuditAnchorStale, http.StatusConflict, CodeConflict, domain.ErrAuditAnchorStale.Error()},
	{domain.ErrEnvironmentInUse, http.StatusConflict, CodeConflict, domain.ErrEnvironmentInUse.Error()},
	{domain.ErrDefaultEnvironment, http.StatusConflict, CodeConflict, domain.ErrDefaultEnvironment.Error()},
	// Before ErrInvalidResource, which it also is. The message names the hosts
	// the caller asked for.
	{resource.ErrAgentOnTwoMachines, http.StatusConflict, CodeAgentOnTwoMachines, ""},
	{resource.ErrAgentMoved, http.StatusConflict, CodeConflict, ""},
	{resource.ErrHostNotBound, http.StatusConflict, CodeConflict, resource.ErrHostNotBound.Error()},
	{resource.ErrAgentNotShared, http.StatusConflict, CodeConflict, resource.ErrAgentNotShared.Error()},
	{resource.ErrAgentNotConnected, http.StatusConflict, CodeConflict, resource.ErrAgentNotConnected.Error()},
	{domain.ErrInvalidInput, http.StatusBadRequest, CodeInvalidRequest, ""},
	{resource.ErrInvalidResource, http.StatusBadRequest, CodeInvalidRequest, "invalid resource request"},
}

// FromError maps err with the given mappings first, then the common ones.
// A database that cannot be reached is a 503, a time limit a 504. Unknown
// errors become a generic 500 without detail.
func FromError(c echo.Context, err error, mappings ...Mapping) error {
	var stopped *domain.CodesStoppedError
	if errors.As(err, &stopped) {
		c.Response().Header().Set(echo.HeaderRetryAfter, strconv.Itoa(int(math.Ceil(stopped.RetryAfter.Seconds()))))
	}
	m := lookup(c, err, mappings)
	if explain, ok := c.Get(refusalExplainer).(func(error) string); ok &&
		(errors.Is(m.Target, domain.ErrPermissionDenied) || errors.Is(m.Target, domain.ErrEnvironmentRoleMissing) || errors.Is(m.Target, domain.ErrRunNotGranted)) {
		if said := explain(err); said != "" {
			m.Message += ". " + said
		}
	}
	return respond(c, m)
}

const refusalExplainer = "httperr.refusalExplainer"

// SetRefusalExplainer makes FromError add to a refused request what explain
// says about it: what is missing and who can help (ADR-131 §3). Message stays
// as it is, for results that are compared as text.
func SetRefusalExplainer(c echo.Context, explain func(error) string) {
	c.Set(refusalExplainer, explain)
}

// Unexpected answers a failure no caller can cause: like FromError, with
// message for the generic 500.
func Unexpected(c echo.Context, err error, message string) error {
	return respond(c, unexpected(c, err, message))
}

func respond(c echo.Context, m Mapping) error {
	if m.Code == CodeDatabaseUnavailable {
		c.Response().Header().Set(echo.HeaderRetryAfter, retryDatabaseAfter)
	}
	return Write(c, m.Status, m.Code, m.Message)
}

// Message is what FromError would tell the client about err, for a response
// that reports a failed part of a request that otherwise succeeded.
func Message(c echo.Context, err error, mappings ...Mapping) string {
	return lookup(c, err, mappings).Message
}

func lookup(c echo.Context, err error, mappings []Mapping) Mapping {
	// Before the mappings: a connection that timed out must not look like
	// something else that did.
	if databaseUnavailable(c, err) {
		return unexpected(c, err, "")
	}
	for _, list := range [][]Mapping{mappings, common} {
		for _, m := range list {
			if errors.Is(err, m.Target) {
				if m.Message == "" {
					m.Message = err.Error()
				}
				if errors.Is(m.Target, resource.ErrInvalidResource) {
					m.Message = invalidResourceMessage(c, err, m.Message)
				}
				return m
			}
		}
	}
	return unexpected(c, err, "request failed")
}

// unexpected classifies an error no mapping knows. The client gets no detail;
// the log keeps the cause, so an operator can match the request ID in the
// response to it (AUDIT/20 F20-06).
func unexpected(c echo.Context, err error, message string) Mapping {
	level, text := slog.LevelError, "request failed with an unexpected error"
	m := Mapping{Status: http.StatusInternalServerError, Code: CodeInternal, Message: message}
	ctx := c.Request().Context()
	switch {
	case databaseUnavailable(c, err):
		text = "request failed: the database cannot be reached"
		m = Mapping{Status: http.StatusServiceUnavailable, Code: CodeDatabaseUnavailable, Message: databaseUnavailableMessage}
	case errors.Is(ctx.Err(), context.Canceled):
		// Whatever failed after the client left failed because of it: the
		// database ends the transaction, and the next statement finds none.
		level, text = slog.LevelInfo, "the client left before the answer"
		m = Mapping{Status: statusClientClosed, Code: CodeClientClosed, Message: "the client closed the request"}
	case ctx.Err() != nil, errors.Is(err, context.DeadlineExceeded), databaseTimeout(err):
		text = "request stopped at a time limit"
		m = Mapping{Status: http.StatusGatewayTimeout, Code: CodeTimeout, Message: timeoutMessage}
	}
	slog.Log(ctx, level, text,
		"request_id", c.Response().Header().Get(echo.HeaderXRequestID), "method", c.Request().Method,
		"route", c.Path(), "error", err)
	return m
}

// maxInvalidResourceMessage bounds the reason shown for an invalid value, so
// a message that echoes a caller's own text cannot grow without limit.
const maxInvalidResourceMessage = 300

// invalidResourceMessage says which value is wrong. The domain wraps
// ErrInvalidResource with a reason it wrote for the caller; that reason is
// shown. A wrap that also carries another error (a second %w, which may hold
// a library or database error), or whose reason is empty, long or has control
// characters, keeps the generic text and is logged with the request ID at Debug (a caller
// can trigger it with every request, so it is not a warning).
func invalidResourceMessage(c echo.Context, err error, generic string) string {
	reason, ok := invalidResourceReason(err)
	if ok {
		return reason
	}
	slog.DebugContext(c.Request().Context(), "invalid resource reason not shown to the client",
		"request_id", c.Response().Header().Get(echo.HeaderXRequestID), "method", c.Request().Method,
		"route", c.Path(), "error", err)
	return generic
}

func invalidResourceReason(err error) (string, bool) {
	for e := err; e != nil; {
		if _, joined := e.(interface{ Unwrap() []error }); joined {
			return "", false
		}
		e = errors.Unwrap(e)
	}
	text := err.Error()
	marker := resource.ErrInvalidResource.Error() + ": "
	i := strings.Index(text, marker)
	if i < 0 {
		return "", false
	}
	reason := text[i+len(marker):]
	if reason == "" || len(reason) > maxInvalidResourceMessage {
		return "", false
	}
	for _, r := range reason {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return reason, true
}
