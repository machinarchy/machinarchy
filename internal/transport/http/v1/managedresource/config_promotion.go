package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// configMoveRequest is what a promotion and a rollback share.
type configMoveRequest struct {
	ExpectedResourceVersion uint64 `json:"expectedResourceVersion"`
	// ExpectTargetsHash and ConfirmEnvironment are those of an assignment
	// update.
	ExpectTargetsHash  string                    `json:"expectTargetsHash,omitempty"`
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty" swaggertype:"array,string"`
}

func (r configMoveRequest) request() service.ConfigMoveRequest {
	return service.ConfigMoveRequest{ExpectedResourceVersion: r.ExpectedResourceVersion,
		ExpectTargetsHash: r.ExpectTargetsHash, ConfirmEnvironment: r.ConfirmEnvironment}
}

type configPromoteRequest struct {
	// From is the assignment, by ID or name, whose revision is promoted.
	From string `json:"from"`
	configMoveRequest
}

type configRollbackRequest struct {
	// To is an earlier revision number, or the string "sha256:<digest>".
	To revisionRef `json:"to" swaggertype:"integer"`
	configMoveRequest
}

// configMoveResponse is the moved assignment with its plan, or with why no plan
// could be created.
type configMoveResponse struct {
	Assignment *resource.ConfigAssignment `json:"assignment"`
	Plan       *service.ConfigPlanView    `json:"plan,omitempty"`
	PlanError  string                     `json:"planError,omitempty"`
}

func moveResponse(c echo.Context, moved *service.ConfigMove, err error) (*configMoveResponse, error) {
	if err != nil {
		return nil, err
	}
	response := &configMoveResponse{Assignment: moved.Assignment, Plan: moved.Plan}
	if moved.PlanError != nil {
		response.PlanError = httperr.Message(c, moved.PlanError,
			httperr.Map(domain.ErrProtectedEnvironmentConfirmation, http.StatusConflict, ""))
	}
	return response, nil
}

// @Summary Promote a config assignment
// @Description Moves the assignment to the revision the assignment "from" pins now, then plans it; nothing is applied. Permissions, confirmations and approval rules are those of updating the assignment. Refused with 400 when the two use different configurations or already pin the same revision, and with 409 while a plan, apply or rollout of the assignment is unfinished. If the plan cannot be created, the move stands and planError says why.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Assignment ID"
// @Param request body configPromoteRequest true "Request"
// @Success 200 {object} configMoveResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/promote [post]
func (h *Handler) PromoteConfigAssignment(c echo.Context) error {
	var id resource.ID
	var request configPromoteRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*configMoveResponse, error) {
		moved, err := h.assignments.PromoteConfigAssignment(ctx, p, id, request.From, request.request())
		return moveResponse(c, moved, err) //nolint:contextcheck // c carries the context of the request
	})
}

// @Summary Roll back a config assignment
// @Description Moves the assignment to an earlier revision, then plans it; nothing is applied. Permissions, confirmations and approval rules are those of updating the assignment. Refused with 400 when the revision is not earlier than the pinned one, and with 409 while a plan, apply or rollout of the assignment is unfinished. If the plan cannot be created, the move stands and planError says why.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Assignment ID"
// @Param request body configRollbackRequest true "Request"
// @Success 200 {object} configMoveResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/rollback [post]
func (h *Handler) RollbackConfigAssignment(c echo.Context) error {
	var id resource.ID
	var request configRollbackRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*configMoveResponse, error) {
		moved, err := h.assignments.RollbackConfigAssignment(ctx, p, id, request.To.number, request.To.digest, request.request())
		return moveResponse(c, moved, err) //nolint:contextcheck // c carries the context of the request
	})
}
