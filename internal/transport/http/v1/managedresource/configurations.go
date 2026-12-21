package managedresource

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// configurationRequest carries the document as YAML or JSON text (ADR-077).
type configurationRequest struct {
	Name     string `json:"name"`
	Document string `json:"document"`
	// Source is the commit the document was read from, as the caller says it;
	// the server checks its form only.
	Source *resource.ConfigSource `json:"source,omitempty"`
	// Review is who the caller says reviewed the document; it needs source.
	Review *resource.ConfigReview `json:"review,omitempty"`
}

type configurationRevisionRequest struct {
	// ExpectedRevision is the latest revision the caller saw.
	ExpectedRevision uint64 `json:"expectedRevision"`
	Document         string `json:"document"`
	// Source is the commit the document was read from, as the caller says it.
	Source *resource.ConfigSource `json:"source,omitempty"`
	// Review is who the caller says reviewed the document; it needs source.
	Review *resource.ConfigReview `json:"review,omitempty"`
	// IfChanged publishes nothing when the latest revision already holds the
	// document, and answers 200 with that revision. A request with a review
	// publishes when that revision has none.
	IfChanged bool `json:"ifChanged,omitempty"`
}

// assignmentDefinition is a Config Assignment as a caller writes it. Its
// confirmEnvironment is stored as the standing confirmation.
type assignmentDefinition struct {
	ConfigurationID resource.ID `json:"configurationId"`
	// Revision is a revision number, or the string "sha256:<digest>", which
	// pins the highest-numbered revision with that document digest.
	Revision   revisionRef       `json:"revision" swaggertype:"integer"`
	Mode       string            `json:"mode,omitempty"`
	Targets    domain.TargetRule `json:"targets"`
	MaxTargets int               `json:"maxTargets"`
	// MaxBatchSize, if set, is the most Hosts one apply or rollout batch may
	// change. Detect mode only.
	MaxBatchSize int `json:"maxBatchSize,omitempty"`
	// ExpectTargetsHash, from a preview, binds the rule to the reviewed Hosts.
	// Required when the revision has secret references.
	ExpectTargetsHash  string                    `json:"expectTargetsHash,omitempty"`
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
	// LocalConvergence lets agents re-apply a signed catalog of an enforce
	// assignment on their own; the interval and window are in seconds.
	LocalConvergence     bool `json:"localConvergence,omitempty"`
	LocalIntervalSeconds int  `json:"localIntervalSeconds,omitempty"`
	LocalWindowSeconds   int  `json:"localWindowSeconds,omitempty"`
}

// revisionRef is how a request names a revision: by number, or by document
// digest (ADR-094 §4).
type revisionRef struct {
	number uint64
	digest string
}

func (r *revisionRef) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &r.digest); err != nil {
			return err
		}
		_, err := resource.ParseRevisionDigest(r.digest)
		return err
	}
	return json.Unmarshal(data, &r.number)
}

// assignmentSpec is the spec of d, with a revision named by digest resolved to
// its number.
func (h *Handler) assignmentSpec(ctx context.Context, p domain.Principal, d assignmentDefinition) (resource.ConfigAssignmentSpec, error) {
	spec := d.spec()
	if d.Revision.digest != "" {
		revision, err := h.configurations.GetConfigurationRevisionByDigest(ctx, p, string(d.ConfigurationID), d.Revision.digest)
		if err != nil {
			return spec, err
		}
		spec.Revision = revision.Number
	}
	return spec, nil
}

func (d assignmentDefinition) spec() resource.ConfigAssignmentSpec {
	return resource.ConfigAssignmentSpec{ConfigurationID: d.ConfigurationID, Revision: d.Revision.number, Mode: d.Mode,
		Targets: d.Targets, MaxTargets: d.MaxTargets, MaxBatchSize: d.MaxBatchSize, ConfirmEnvironment: d.ConfirmEnvironment,
		LocalConvergence: d.LocalConvergence, LocalIntervalSeconds: d.LocalIntervalSeconds, LocalWindowSeconds: d.LocalWindowSeconds}
}

type assignmentRequest struct {
	Name string `json:"name"`
	assignmentDefinition
}

// assignmentUpdateRequest replaces the whole definition; the name is immutable.
type assignmentUpdateRequest struct {
	ExpectedResourceVersion uint64 `json:"expectedResourceVersion"`
	assignmentDefinition
}

func queryUint(c echo.Context, name string, target *uint64) func() error {
	return func() (err error) {
		if raw := c.QueryParam(name); raw != "" {
			*target, err = strconv.ParseUint(raw, 10, 63)
		}
		return err
	}
}

// @Summary List configurations
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.Configuration]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Router /api/v1/managed/configurations [get]
func (h *Handler) ListConfigurations(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.Configuration], error) {
		return h.configurations.ListConfigurations(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a configuration
// @Description Stores the document, YAML or JSON text, as revision 1 (ADR-076, ADR-077). Nothing happens on any host. A document with secret references needs an owner session. An optional source (repository, commit, path) is stored as the caller states it (ADR-090), as is an optional review (url, approvers), which needs a source (ADR-094).
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body configurationRequest true "Request"
// @Success 201 {object} resource.Configuration
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/configurations [post]
func (h *Handler) CreateConfiguration(c echo.Context) error {
	var request configurationRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.Configuration, error) {
		return h.configurations.CreateConfiguration(ctx, p, request.Name, []byte(request.Document), request.Source, request.Review)
	})
}

// @Summary Get a configuration
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Configuration ID or name"
// @Success 200 {object} resource.Configuration
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/configurations/{id} [get]
func (h *Handler) GetConfiguration(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.Configuration, error) {
		return h.configurations.GetConfiguration(ctx, p, c.Param("id"))
	})
}

// @Summary Delete a configuration and its revisions
// @Description Refused with 409 while an assignment uses it.
// @Tags Managed
// @Security BearerAuth
// @Param id path string true "Configuration ID"
// @Param revision query int true "Latest revision"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/configurations/{id} [delete]
func (h *Handler) DeleteConfiguration(c echo.Context) error {
	var id resource.ID
	var revision uint64
	return call(c, http.StatusNoContent, all(pathID(c, &id), func() (err error) {
		revision, err = strconv.ParseUint(c.QueryParam("revision"), 10, 64)
		return err
	}), func(ctx context.Context, p domain.Principal) (struct{}, error) {
		return struct{}{}, h.configurations.DeleteConfiguration(ctx, p, id, revision)
	})
}

// @Summary List the revisions of a configuration
// @Description Without their documents.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Configuration ID or name"
// @Param cursor query int false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigurationRevision]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/configurations/{id}/revisions [get]
func (h *Handler) ListConfigurationRevisions(c echo.Context) error {
	var limit int
	var after uint64
	return call(c, http.StatusOK, all(queryInt(c, "limit", &limit), queryUint(c, "cursor", &after)),
		func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigurationRevision], error) {
			return h.configurations.ListConfigurationRevisions(ctx, p, c.Param("id"), after, limit)
		})
}

// @Summary Publish a revision
// @Description Revisions are immutable and no assignment moves to a new one by itself. A stale expectedRevision is refused with 409; a document with secret references needs an owner session. An optional source (repository, commit, path) is stored as the caller states it (ADR-090). An optional review (url, approvers) needs a source (ADR-094). With ifChanged, a document the latest revision already holds answers 200 with that revision, unless the request has a review and that revision has none.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Configuration ID"
// @Param request body configurationRevisionRequest true "Request"
// @Success 200 {object} resource.ConfigurationRevision "Unchanged, with ifChanged"
// @Success 201 {object} resource.ConfigurationRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/configurations/{id}/revisions [post]
func (h *Handler) PublishConfigurationRevision(c echo.Context) error {
	var id resource.ID
	var request configurationRevisionRequest
	return call(c, http.StatusCreated, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (any, error) {
		revision, err := h.configurations.PublishConfigurationRevision(ctx, p, id, request.ExpectedRevision, []byte(request.Document),
			request.Source, request.Review, request.IfChanged)
		if err == nil && revision.Number == request.ExpectedRevision {
			return withStatus{status: http.StatusOK, body: revision}, nil
		}
		return revision, err
	})
}

// @Summary Get a revision with its canonical document
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Configuration ID or name"
// @Param number path string true "Revision number, or sha256: and the full document digest"
// @Success 200 {object} resource.ConfigurationRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body "The stored document does not match its digest"
// @Router /api/v1/managed/configurations/{id}/revisions/{number} [get]
func (h *Handler) GetConfigurationRevision(c echo.Context) error {
	var number uint64
	raw := c.Param("number")
	byDigest := strings.HasPrefix(raw, resource.RevisionDigestPrefix)
	return call(c, http.StatusOK, func() (err error) {
		if !byDigest {
			number, err = strconv.ParseUint(raw, 10, 63)
		}
		return err
	}, func(ctx context.Context, p domain.Principal) (*resource.ConfigurationRevision, error) {
		if byDigest {
			return h.configurations.GetConfigurationRevisionByDigest(ctx, p, c.Param("id"), raw)
		}
		return h.configurations.GetConfigurationRevision(ctx, p, c.Param("id"), number)
	})
}

// @Summary List config assignments
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigAssignment]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Router /api/v1/managed/config-assignments [get]
func (h *Handler) ListConfigAssignments(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigAssignment], error) {
		return h.assignments.ListConfigAssignments(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a config assignment
// @Description Pins a revision to a target rule in detect mode (ADR-078), or in enforce mode, where the Control Manager applies drifted items on its own; Where applying needs approval, or a matched host is in a protected environment, an enforce assignment acts as detect until an owner other than its last editor approves it (POST .../approval). maxBatchSize (optional, detect mode only) limits how many hosts one apply or rollout batch may change. The rule must match 1 to maxTargets hosts now and confirmEnvironment must name every protected environment among them. A revision with secret references needs an owner session and expectTargetsHash, and the matched hosts are recorded as accepted.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body assignmentRequest true "Request"
// @Success 201 {object} resource.ConfigAssignment
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/config-assignments [post]
func (h *Handler) CreateConfigAssignment(c echo.Context) error {
	var request assignmentRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.ConfigAssignment, error) {
		spec, err := h.assignmentSpec(ctx, p, request.assignmentDefinition)
		if err != nil {
			return nil, err
		}
		return h.assignments.CreateConfigAssignment(ctx, p, request.Name, spec, request.ExpectTargetsHash)
	})
}

// @Summary Get a config assignment
// @Description acceptanceRequired lists accepted hosts that are gone or whose connector, endpoint, trust or agent binding changed.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Success 200 {object} resource.ConfigAssignment
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id} [get]
func (h *Handler) GetConfigAssignment(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.ConfigAssignment, error) {
		return h.assignments.GetConfigAssignment(ctx, p, c.Param("id"))
	})
}

// @Summary Replace a config assignment
// @Description The name is immutable and the caller becomes the last editor. The same checks as a create apply; replacing a revision with secret references also needs an owner session.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Assignment ID"
// @Param request body assignmentUpdateRequest true "Request"
// @Success 200 {object} resource.ConfigAssignment
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id} [put]
func (h *Handler) UpdateConfigAssignment(c echo.Context) error {
	var id resource.ID
	var request assignmentUpdateRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.ConfigAssignment, error) {
		spec, err := h.assignmentSpec(ctx, p, request.assignmentDefinition)
		if err != nil {
			return nil, err
		}
		return h.assignments.UpdateConfigAssignment(ctx, p, id, request.ExpectedResourceVersion, spec, request.ExpectTargetsHash)
	})
}

// @Summary Delete a config assignment
// @Tags Managed
// @Security BearerAuth
// @Param id path string true "Assignment ID"
// @Param resourceVersion query int true "Expected resource version"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id} [delete]
func (h *Handler) DeleteConfigAssignment(c echo.Context) error {
	var id resource.ID
	var version uint64
	return call(c, http.StatusNoContent, all(pathID(c, &id), func() (err error) {
		version, err = strconv.ParseUint(c.QueryParam("resourceVersion"), 10, 64)
		return err
	}), func(ctx context.Context, p domain.Principal) (struct{}, error) {
		return struct{}{}, h.assignments.DeleteConfigAssignment(ctx, p, id, version)
	})
}

// enforcementApprovalRequest names the assignment version the owner reviewed.
type enforcementApprovalRequest struct {
	ExpectedResourceVersion uint64 `json:"expectedResourceVersion"`
}

// @Summary Approve enforcement of a config assignment
// @Description Standing approval (ADR-078 §3). Where config.apply needs approval under the run approval policy, or a matched host is in a protected environment, an enforce assignment acts as detect until an owner other than the one who last changed it approves it here. The approval holds only for this resourceVersion, the revision's document hash and maxTargets, and for protected environments names the exact hosts. Any change to the assignment needs a new approval. Owner login session only; refused with 403 for the last editor, with 409 when expectedResourceVersion is stale, and with 400 where enforcement needs no approval, in detect mode, or for a revision with secret references.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Param request body enforcementApprovalRequest true "Request"
// @Success 200 {object} resource.ConfigAssignment
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id}/approval [post]
func (h *Handler) ApproveConfigEnforcement(c echo.Context) error {
	var request enforcementApprovalRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.ConfigAssignment, error) {
		return h.enforcement.ApproveConfigEnforcement(ctx, p, c.Param("id"), request.ExpectedResourceVersion)
	})
}

// @Summary Plan a config assignment
// @Description Observes the Hosts the assignment matches now with config.observe; no Host is changed. Needs inventory:write and runs:execute, and uses the assignment's stored environment confirmations. The plan starts as pending: read it until its state changes. Refused with 409 while an earlier plan of the assignment is unfinished. For a revision with secret references, matched Hosts no owner accepted, or changed since, are failed with acceptance_required and sent nothing.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Success 201 {object} service.ConfigPlanView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id}/plans [post]
func (h *Handler) PlanConfigAssignment(c echo.Context) error {
	return call(c, http.StatusCreated, nil, func(ctx context.Context, p domain.Principal) (*service.ConfigPlanView, error) {
		return h.plans.PlanConfigAssignment(ctx, p, c.Param("id"))
	})
}

// @Summary List config plans
// @Description Newest first, without Hosts, items or changes: counts only, and whether the plan was applied. Read a plan for its Hosts and items, and its provenance for its applies, older ones included. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param assignmentId query string false "Only the plans of this assignment"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigPlanSummary]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Router /api/v1/managed/config-plans [get]
func (h *Handler) ListConfigPlans(c echo.Context) error {
	filter := resource.ConfigPlanListFilter{AssignmentID: resource.ID(c.QueryParam("assignmentId")), After: c.QueryParam("cursor")}
	return call(c, http.StatusOK, queryInt(c, "limit", &filter.Limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigPlanSummary], error) {
		return h.plans.ListConfigPlans(ctx, p, filter)
	})
}

// @Summary Get a config plan
// @Description Per Host and item statuses and error classes. Changes, messages, fingerprints and the plan hash also need runs:execute. The hash is set once every Host has finished.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Plan ID"
// @Success 200 {object} service.ConfigPlanView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/config-plans/{id} [get]
func (h *Handler) GetConfigPlan(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigPlanView, error) {
		return h.plans.GetConfigPlan(ctx, p, id)
	})
}

// configApplyRequest names the plan the caller reviewed by its hash.
type configApplyRequest struct {
	Hash string `json:"hash"`
	// ConfirmEnvironment confirms the protected environments of the Hosts, for
	// this apply only.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty" swaggertype:"array,string"`
	// Rollout releases the apply in batches that pause on failures.
	Rollout *resource.ConfigRolloutSettings `json:"rollout,omitempty"`
}

// @Summary Apply a config plan
// @Description Creates config.apply Operations for the items the plan found drifted, each bound to what was observed: a Host that changed since refuses the item with stale_plan and writes nothing. Needs inventory:read, operations:read and runs:execute, the plan's hash, and confirmEnvironment for protected environments. Refused with 409 when the plan is not complete, anything it showed changed, it found nothing to change or an apply of the assignment is unfinished. The approval policy applies and may hold the Operations. With rollout (batchSize, required; failureThreshold, default 1; canarySize, optional; all counts of Hosts) nothing is sent by this request: the Control Manager releases one batch at a time and pauses when failures reach the threshold. With canarySize (1 to one less than the Hosts to change) the first batch has that size, and the rollout is aborted if any of its Hosts fails. The answer then has rolloutId and no Hosts; follow it at /config-rollouts/{id}. Where approval is required the whole rollout waits for it. Refused with 400 for an assignment in enforce mode.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Plan ID"
// @Param request body configApplyRequest true "Reviewed plan"
// @Success 201 {object} service.ConfigApplyView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Router /api/v1/managed/config-plans/{id}/apply [post]
func (h *Handler) ApplyConfigPlan(c echo.Context) error {
	var id resource.ID
	var request configApplyRequest
	return call(c, http.StatusCreated, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*service.ConfigApplyView, error) {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		if request.Rollout != nil {
			return h.rollouts.StartConfigRollout(ctx, p, id, request.Hash, *request.Rollout)
		}
		return h.applies.ApplyConfigPlan(ctx, p, id, request.Hash)
	})
}

// @Summary Get the apply of a config plan
// @Description The latest apply of the plan: per Host and item statuses and error classes. A rolled-out apply covers all its batches released so far and stays pending until the rollout is completed or aborted. Changes and messages also need runs:execute. Cancel it through its Operations. 404 when the plan was never applied.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Plan ID"
// @Success 200 {object} service.ConfigApplyView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/config-plans/{id}/apply [get]
func (h *Handler) GetConfigApply(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigApplyView, error) {
		return h.applies.GetConfigApply(ctx, p, id)
	})
}

// @Summary Trace a config plan to its revision and people
// @Description The revision the plan used and who published it, who requested the plan, every apply of it with its Operations, Hosts and approval decisions, and the audit events that name them. Needs inventory:read and operations:read; audit events need an owner login session. Applied plans can still be traced after their assignment or Configuration is deleted.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Plan ID"
// @Success 200 {object} service.ConfigProvenance
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/config-plans/{id}/provenance [get]
func (h *Handler) GetConfigPlanProvenance(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigProvenance, error) {
		return h.reports.GetConfigPlanProvenance(ctx, p, id)
	})
}

// @Summary Trace an apply Operation to its revision and people
// @Description Like the provenance of the plan the Operation applied. 404 when the Operation is not a config apply.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} service.ConfigProvenance
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/operations/{id}/provenance [get]
func (h *Handler) GetOperationProvenance(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigProvenance, error) {
		return h.reports.GetOperationProvenance(ctx, p, id)
	})
}

// @Summary Get the drift of a config assignment
// @Description What the latest periodic drift check found, classified as compliant, drift, error (the check could not observe; tried again at the next check), acknowledged (the assignment changed after the check) or checking, with the class of each matched Host and the recent history of checks. Only statuses and error classes are shown. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Success 200 {object} service.ConfigDriftView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id}/drift [get]
func (h *Handler) GetConfigAssignmentDrift(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*service.ConfigDriftView, error) {
		return h.drift.GetConfigAssignmentDrift(ctx, p, c.Param("id"))
	})
}

// @Summary Get the drift of a managed host
// @Description What the latest periodic drift checks of the config assignments that match the host found, with the class that needs attention first. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.HostDrift
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/hosts/{id}/drift [get]
func (h *Handler) GetHostDrift(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.HostDrift, error) {
		return h.drift.GetHostDrift(ctx, p, id)
	})
}

// @Summary Explain a managed host
// @Description Why the host is as it is, per config assignment that matches it or planned or applied on it: desired items, last plan, last apply, who made them, and why anything was skipped or failed. Needs inventory:read and operations:read. Changes and messages from the host need runs:execute; audit events need an owner login session.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.Explanation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/hosts/{id}/explain [get]
func (h *Handler) ExplainHost(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.Explanation, error) {
		return h.reports.ExplainHost(ctx, p, id)
	})
}

// @Summary Explain one item of a config assignment
// @Description Like the host explanation, limited to one item, for each host the assignment matches now or last planned.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Param item path string true "Item ID"
// @Success 200 {object} service.Explanation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Router /api/v1/managed/config-assignments/{id}/items/{item}/explain [get]
func (h *Handler) ExplainConfigItem(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*service.Explanation, error) {
		return h.reports.ExplainConfigItem(ctx, p, c.Param("id"), c.Param("item"))
	})
}
