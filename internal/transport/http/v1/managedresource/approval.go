package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// approveRequest is what the owner was shown when they approved a run.
type approveRequest struct {
	// RoleMissingIn are the environments of the run's reason "role".
	RoleMissingIn []string `json:"roleMissingIn,omitempty"`
}

// @Summary Approve a run that waits for approval
// @Description Owner-only. The owner who started the run cannot approve it; the only owner can confirm it with a fresh code, the preparation of a host for at most 10 hosts. The run is queued and executes as submitted. 409 when the run is not waiting or its window closed (it is then cancelled).
// @Description The run shows a reason "role" with the environments where whoever started it may not run commands now; send them as roleMissingIn. 409 author_role_missing when one is not among them: the run goes on waiting, so read it again. 409 when its author is no longer a member (the run is then cancelled), or no longer an owner and the run needs one.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Param request body approveRequest false "Where the author may not run commands, as the run said; not needed when it says nothing"
// @Param Machinarchy-Code header string false "Fresh code of the authenticator app, only for the only owner, who confirms a run of their own or of an account they set up (ADR-123). Without it: 403 fresh_code_required, and nothing has changed. A recovery code is refused."
// @Success 200 {object} resource.Operation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/approve [post]
func (h *Handler) ApproveOperation(c echo.Context) error {
	var id resource.ID
	var request approveRequest
	// An older client sends no body, and one that is left out reads as empty.
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		return h.operations.ApproveOperation(ctx, p, id, request.RoleMissingIn...)
	})
}

// @Summary Reject a run that waits for approval
// @Description Owner-only. The owner who started the run cannot decide it. The run is cancelled and nothing runs.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} resource.Operation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/reject [post]
func (h *Handler) RejectOperation(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		return h.operations.RejectOperation(ctx, p, id)
	})
}
