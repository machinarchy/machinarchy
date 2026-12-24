package managedresource

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// configPolicyRequest carries the rules as YAML or JSON text (ADR-089 §2).
type configPolicyRequest struct {
	Name     string `json:"name"`
	Document string `json:"document"`
}

type configPolicyRevisionRequest struct {
	// ExpectedRevision is the latest revision the caller saw.
	ExpectedRevision uint64 `json:"expectedRevision"`
	Document         string `json:"document"`
}

// @Summary List config policies
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigPolicy]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies [get]
func (h *Handler) ListConfigPolicies(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigPolicy], error) {
		return h.policies.ListConfigPolicies(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a config policy
// @Description Stores the rules, YAML or JSON text, as revision 1 (ADR-089). Needs an owner session, not an API token; audited. 409 when the name is taken or the workspace already has 20. Plans evaluate config policies and show violations (ADR-089).
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body configPolicyRequest true "Request"
// @Success 201 {object} resource.ConfigPolicy
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies [post]
func (h *Handler) CreateConfigPolicy(c echo.Context) error {
	var request configPolicyRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.ConfigPolicy, error) {
		return h.policies.CreateConfigPolicy(ctx, p, request.Name, []byte(request.Document))
	})
}

// @Summary Get a config policy
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Config policy ID or name"
// @Success 200 {object} resource.ConfigPolicy
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies/{id} [get]
func (h *Handler) GetConfigPolicy(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.ConfigPolicy, error) {
		return h.policies.GetConfigPolicy(ctx, p, c.Param("id"))
	})
}

// @Summary Delete a config policy and its revisions
// @Description Needs an owner session; audited. 409 when revision is not the latest.
// @Tags Managed
// @Security BearerAuth
// @Param id path string true "Config policy ID"
// @Param revision query int true "Latest revision"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies/{id} [delete]
func (h *Handler) DeleteConfigPolicy(c echo.Context) error {
	var id resource.ID
	var revision uint64
	return call(c, http.StatusNoContent, all(pathID(c, &id), func() (err error) {
		revision, err = strconv.ParseUint(c.QueryParam("revision"), 10, 64)
		return err
	}), func(ctx context.Context, p domain.Principal) (struct{}, error) {
		return struct{}{}, h.policies.DeleteConfigPolicy(ctx, p, id, revision)
	})
}

// @Summary List the revisions of a config policy
// @Description Without their rules.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Config policy ID or name"
// @Param cursor query int false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigPolicyRevision]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies/{id}/revisions [get]
func (h *Handler) ListConfigPolicyRevisions(c echo.Context) error {
	var limit int
	var after uint64
	return call(c, http.StatusOK, all(queryInt(c, "limit", &limit), queryUint(c, "cursor", &after)),
		func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigPolicyRevision], error) {
			return h.policies.ListConfigPolicyRevisions(ctx, p, c.Param("id"), after, limit)
		})
}

// @Summary Publish a config policy revision
// @Description Revisions are immutable. Needs an owner session; audited. A stale expectedRevision is refused with 409.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Config policy ID"
// @Param request body configPolicyRevisionRequest true "Request"
// @Success 201 {object} resource.ConfigPolicyRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies/{id}/revisions [post]
func (h *Handler) PublishConfigPolicyRevision(c echo.Context) error {
	var id resource.ID
	var request configPolicyRevisionRequest
	return call(c, http.StatusCreated, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.ConfigPolicyRevision, error) {
		return h.policies.PublishConfigPolicyRevision(ctx, p, id, request.ExpectedRevision, []byte(request.Document))
	})
}

// @Summary Get a config policy revision with its rules
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Config policy ID or name"
// @Param number path int true "Revision number"
// @Success 200 {object} resource.ConfigPolicyRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policies/{id}/revisions/{number} [get]
func (h *Handler) GetConfigPolicyRevision(c echo.Context) error {
	var number uint64
	return call(c, http.StatusOK, func() (err error) {
		number, err = strconv.ParseUint(c.Param("number"), 10, 63)
		return err
	}, func(ctx context.Context, p domain.Principal) (*resource.ConfigPolicyRevision, error) {
		return h.policies.GetConfigPolicyRevision(ctx, p, c.Param("id"), number)
	})
}

// A test resolves the hosts of every assignment, and everyone who may read can
// start one, so only a few run at once on each server (ADR-092 §6).
const (
	maxPolicyTestsPerUser = 2
	maxPolicyTests        = 4
	// policyTestRetryAfter is the Retry-After in seconds of a test over a limit.
	policyTestRetryAfter = "2"
)

var errTooManyPolicyTests = errors.New("too many config policy tests are running; retry after the time in Retry-After")

type configPolicyTestRequest struct {
	Document string `json:"document"`
}

// @Summary Test a config policy document before publishing it
// @Description Evaluates the document, as it would be published, against every assignment as it is now and lists the violations and the hosts that would be blocked if it were enforced (ADR-092 §6). Read-only: it stores nothing and contacts no host. At most 100 assignments are listed, violating ones first. A server runs at most 2 tests of one user and 4 in total at once.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body configPolicyTestRequest true "Request"
// @Success 200 {object} service.ConfigPolicyTestResult
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-policy-tests [post]
func (h *Handler) TestConfigPolicy(c echo.Context) error {
	var request configPolicyTestRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*service.ConfigPolicyTestResult, error) {
		if !h.policyTests.take(p.UserID, maxPolicyTestsPerUser, maxPolicyTests) {
			c.Response().Header().Set("Retry-After", policyTestRetryAfter)
			return nil, errTooManyPolicyTests
		}
		defer h.policyTests.release(p.UserID)
		return h.policies.TestConfigPolicy(ctx, p, []byte(request.Document))
	})
}

// @Summary List the config policy decisions of a config assignment
// @Description What the enforcing config policy revisions said when hosts of this assignment were about to be changed, allowed or blocked, newest first (ADR-092 §5). The latest 100 are kept, and an identical decision is stored once.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Success 200 {array} resource.ConfigPolicyDecision
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/decisions [get]
func (h *Handler) ListConfigPolicyDecisions(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) ([]resource.ConfigPolicyDecision, error) {
		return h.policies.ListConfigPolicyDecisions(ctx, p, c.Param("id"))
	})
}
