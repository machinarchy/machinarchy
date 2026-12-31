package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

type previewRequest struct {
	Targets domain.TargetRule `json:"targets"`
	// Task names what would run. For exec.run the answer names apart, in
	// leftOut, the hosts that cannot run programs.
	Task string `json:"task,omitempty"`
	// Run is the run itself, in place of task. The answer then also says, in
	// run, whether it needs approval, why, and who could give it; to a caller
	// who may not run on these hosts it says nothing.
	Run *service.RunPreview `json:"run,omitempty"`
}

// @Summary Preview the hosts a target rule selects
// @Description targets.groups (Host Group names or IDs) selects the union of the groups' members, narrowed by selector; it cannot be combined with all. The response echoes the applied groups: a client that sends groups must require the echo and submit with expectTargetsHash.
// @Description With run (a task or a template, as in a submission) the answer also says whether it needs approval, why, who could give it, and whether the program is allowed. The submission decides again. A caller who may not run on these hosts gets no such answer.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body previewRequest true "Request"
// @Success 200 {object} resource.HostTargetSet
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/preview [post]
func (h *Handler) PreviewOperation(c echo.Context) error {
	var request previewRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.HostTargetSet, error) {
		if request.Run != nil {
			if request.Task != "" {
				return nil, domainInput("give either task or run, not both")
			}
			set, err := h.hosts.PreviewRun(ctx, p, request.Targets, request.Run.TaskName())
			if err != nil {
				return nil, err
			}
			set.Run, err = h.operations.ForecastRun(ctx, p, set.Matched, *request.Run)
			return set, err
		}
		if request.Task != "" {
			return h.hosts.PreviewRun(ctx, p, request.Targets, request.Task)
		}
		return h.hosts.PreviewTargets(ctx, p, request.Targets)
	})
}
