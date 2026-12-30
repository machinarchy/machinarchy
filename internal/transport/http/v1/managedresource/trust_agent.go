package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// trustAgentRequest is the body of TrustAgentIdentity.
type trustAgentRequest struct {
	// ExpectedRevision is the revision of the Host the caller saw.
	ExpectedRevision uint64 `json:"expectedRevision"`
	// AgentID and ExpectedAddress are the agent of the host and the address of
	// the machine that the caller saw, "" when the server did not know it.
	AgentID         string `json:"agentId"`
	ExpectedAddress string `json:"expectedAddress"`
	// ConfirmEnvironment names the host's environment when it is protected.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}

// @Summary Settle which machine is a Host
// @Description Owner in a login session only. For a Host whose agent identity two machines used (AgentOnTwoMachines): once one
// @Description of them alone has renewed for ten minutes, the Host takes work again with that one. It is refused with
// @Description agent_on_two_machines while the other was seen within that time; the message names both addresses.
// @Description The request names the agent and the address the caller saw; when another machine renews now, it is refused
// @Description and the message says where that one is. A copy that comes back is found again.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Param body body trustAgentRequest true "The revision the caller saw"
// @Success 200 {object} resource.Host
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/trust-agent [post]
func (h *Handler) TrustAgentIdentity(c echo.Context) error {
	var id resource.ID
	var request trustAgentRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Host, error) {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		return h.hosts.TrustAgentIdentity(ctx, p, id, request.AgentID, request.ExpectedAddress, request.ExpectedRevision)
	})
}
