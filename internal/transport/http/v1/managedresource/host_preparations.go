package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// hostPreparationRequest says what hosts prepare should do (ADR-133).
type hostPreparationRequest struct {
	// LookID is a finished executor.look: it read the list of each Host.
	LookID resource.ID `json:"lookId"`
	// HostIDs are some of its Hosts; without them it is all.
	HostIDs []resource.ID `json:"hostIds,omitempty"`
	// AccessProfileID is a second Access Profile, whose login has sudo.
	AccessProfileID resource.ID `json:"accessProfileId"`
	// Assignments (IDs or names) whose lines are added.
	Assignments []string `json:"assignments,omitempty"`
	// Allow adds lines: a task name, or a configuration task for one exact target.
	Allow []string `json:"allow,omitempty"`
	// Drop takes out lines that an earlier preparation added.
	Drop []string `json:"drop,omitempty"`
	// DropUnused takes out the lines that no assignment needs any more.
	DropUnused bool `json:"dropUnused,omitempty"`
	// Remove uninstalls the root executor.
	Remove bool   `json:"remove,omitempty"`
	Reason string `json:"reason,omitempty"`
	// ValidateOnly says what would happen and stores nothing.
	ValidateOnly bool `json:"validateOnly,omitempty"`
	// ConfirmEnvironment names every protected environment the Hosts are in.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}

// @Summary Prepare hosts for tasks that need root
// @Description Owner login session only. Makes an executor.prepare run from a finished executor.look: it installs or updates the root executor service and adds the exact lines to each host's allow list; lines written by hand stay. The answer holds, for each host, the lines that stay, are added and are taken out. The run waits for another owner, or for the only owner to confirm it (at most 10 hosts), whatever the approval settings say, and a host whose list changed since the look refuses it (allow_list_changed). With validateOnly nothing is stored and the answer has status 200.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body hostPreparationRequest true "Request"
// @Success 200 {object} service.HostPreparation "validateOnly"
// @Success 201 {object} service.HostPreparation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/host-preparations [post]
func (h *Handler) PrepareHosts(c echo.Context) error {
	var request hostPreparationRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		prepared, err := h.preparations.PrepareHosts(ctx, p, service.HostPrepareRequest{LookID: request.LookID, HostIDs: request.HostIDs,
			AccessProfileID: request.AccessProfileID, Assignments: request.Assignments, Allow: request.Allow, Drop: request.Drop,
			DropUnused: request.DropUnused, Remove: request.Remove, Reason: request.Reason}, request.ValidateOnly)
		if err != nil {
			return nil, err
		}
		if request.ValidateOnly {
			return withStatus{status: http.StatusOK, body: prepared}, nil
		}
		return prepared, nil
	})
}

// hostPermissionRequest asks for the lines that Hosts with the agent need.
type hostPermissionRequest struct {
	HostIDs []resource.ID `json:"hostIds"`
	// Assignments (IDs or names) whose lines the Hosts need.
	Assignments []string `json:"assignments"`
	// Allow adds lines: a task name, or a configuration task for one exact target.
	Allow []string `json:"allow,omitempty"`
	// ValidateOnly answers without a record in the audit trail, to look only.
	ValidateOnly bool `json:"validateOnly,omitempty"`
	// ConfirmEnvironment names every protected environment the Hosts are in.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}

// @Summary Get the allow list lines for hosts with the agent
// @Description Owner login session only. Answers with the exact lines that each host needs for the named assignments, by the rules of POST /host-preparations: no folder, no exec.run, no executor.upgrade. Somebody who is root on the host pastes them there with the installer of the agent (--allow); the server cannot write them. For each host an audit event executor.lines_issued says which lines were handed out and to whom, and without it nothing is answered. With validateOnly nothing is recorded.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body hostPermissionRequest true "Request"
// @Success 200 {object} service.HostPermissions
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/host-permissions [post]
func (h *Handler) IssueHostPermissions(c echo.Context) error {
	var request hostPermissionRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		return h.preparations.IssueHostPermissions(domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment), p,
			service.HostPermissionRequest{HostIDs: request.HostIDs, Assignments: request.Assignments, Allow: request.Allow}, request.ValidateOnly)
	})
}
