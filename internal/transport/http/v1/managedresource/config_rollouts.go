package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// configRolloutResumeRequest confirms the protected environments again.
type configRolloutResumeRequest struct {
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty" swaggertype:"array,string"`
}

// configRolloutDecisionRequest names the approval stage a decision is about.
type configRolloutDecisionRequest struct {
	// Stage is 1 or 2; left out, it is 1.
	Stage int `json:"stage,omitempty" enums:"1,2"`
}

// @Summary List config rollouts
// @Description Newest first, without Hosts; state=pending_approval finds the ones that wait for a decision. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param state query string false "Rollout state" Enums(pending_approval, running, paused, completed, aborted)
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigRolloutSummary]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts [get]
func (h *Handler) ListConfigRollouts(c echo.Context) error {
	filter := resource.ConfigRolloutListFilter{State: resource.ConfigRolloutState(c.QueryParam("state")), After: c.QueryParam("cursor")}
	return call(c, http.StatusOK, queryInt(c, "limit", &filter.Limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigRolloutSummary], error) {
		return h.rollouts.ListConfigRollouts(ctx, p, filter)
	})
}

// @Summary Get a config rollout
// @Description State, reason for a pause or abort, and the results of every batch and Host. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Rollout ID"
// @Success 200 {object} service.ConfigRolloutView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts/{id} [get]
func (h *Handler) GetConfigRollout(c echo.Context) error {
	return h.rollout(c, h.rollouts.GetConfigRollout)
}

// @Summary Pause a config rollout
// @Description Releases no further batch; Operations already released go on. Needs runs:execute; audited. 409 unless the rollout is running.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Rollout ID"
// @Success 200 {object} service.ConfigRolloutView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts/{id}/pause [post]
func (h *Handler) PauseConfigRollout(c echo.Context) error {
	return h.rollout(c, h.rollouts.PauseConfigRollout)
}

// @Summary Resume a paused config rollout
// @Description Starts a new failure count; the rollout acts for the caller from now on. Needs runs:execute, and confirmEnvironment for the protected environments of the Hosts not yet released; audited. 409 unless the rollout is paused, or when its assignment changed, its lifetime ended or its approval no longer holds.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Rollout ID"
// @Param request body configRolloutResumeRequest true "Confirmation"
// @Success 200 {object} service.ConfigRolloutView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts/{id}/resume [post]
func (h *Handler) ResumeConfigRollout(c echo.Context) error {
	var id resource.ID
	var request configRolloutResumeRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*service.ConfigRolloutView, error) {
		return h.rollouts.ResumeConfigRollout(domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment), p, id)
	})
}

// @Summary Abort a config rollout
// @Description Ends the rollout; Operations already released are not cancelled. Needs runs:execute; audited. 409 when it is already completed or aborted.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Rollout ID"
// @Success 200 {object} service.ConfigRolloutView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts/{id}/abort [post]
func (h *Handler) AbortConfigRollout(c echo.Context) error {
	return h.rollout(c, h.rollouts.AbortConfigRollout)
}

// @Summary Approve a config rollout
// @Description Approves the stage a rollout waits for: 1 (the default; the whole rollout, or only the canary when it has two stages) or 2 (the other Hosts, after the canary). Needs runs:approve, by someone other than whoever started the rollout or last resumed it, or by the only owner with a fresh code; audited. 409 when it does not wait for that stage.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Rollout ID"
// @Param Machinarchy-Code header string false "Fresh code of the authenticator app, only for the only owner, who confirms a rollout of their own or of an account they set up (ADR-123). Without it: 403 fresh_code_required, and nothing has changed. A recovery code is refused."
// @Param request body configRolloutDecisionRequest false "Stage"
// @Success 200 {object} service.ConfigRolloutView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts/{id}/approve [post]
func (h *Handler) ApproveConfigRollout(c echo.Context) error {
	return h.decideRollout(c, h.rollouts.ApproveConfigRollout)
}

// @Summary Reject a config rollout
// @Description Aborts a rollout that waits for approval of the named stage (default 1). At stage 1 nothing was sent; at stage 2 the canary Hosts stay changed. Needs runs:approve, by someone other than whoever started the rollout or last resumed it; audited. 409 when it does not wait for that stage.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Rollout ID"
// @Param request body configRolloutDecisionRequest false "Stage"
// @Success 200 {object} service.ConfigRolloutView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-rollouts/{id}/reject [post]
func (h *Handler) RejectConfigRollout(c echo.Context) error {
	return h.decideRollout(c, h.rollouts.RejectConfigRollout)
}

// decideRollout serves approve and reject.
func (h *Handler) decideRollout(c echo.Context, decide func(context.Context, domain.Principal, resource.ID, int) (*service.ConfigRolloutView, error)) error {
	var id resource.ID
	var request configRolloutDecisionRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*service.ConfigRolloutView, error) {
		if request.Stage == 0 {
			request.Stage = resource.RolloutStageFirst
		}
		return decide(ctx, p, id, request.Stage)
	})
}

// rollout serves a route that takes only the rollout's ID.
func (h *Handler) rollout(c echo.Context, do func(context.Context, domain.Principal, resource.ID) (*service.ConfigRolloutView, error)) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigRolloutView, error) {
		return do(ctx, p, id)
	})
}
