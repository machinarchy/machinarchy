package domain

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Who may do what, in one list (ADR-131 §4). The services decide; this list
// says what they decide, for a refusal and for people who ask. The
// authorization test fails when a line says something else than a route does.

// RightsWhere says where a role is needed.
type RightsWhere string

const (
	// RightsInWorkspace needs the role in the workspace: a role in one
	// environment does not count.
	RightsInWorkspace RightsWhere = "workspace"
	// RightsSomewhere needs it in one environment at least.
	RightsSomewhere RightsWhere = "somewhere"
	// RightsInEnvironments needs it in every environment of the hosts concerned.
	RightsInEnvironments RightsWhere = "environments"
)

// RightsLine is one line of the list.
type RightsLine struct {
	Text  string
	Needs Role
	Where RightsWhere
	// Routes are the routes the line stands for, as "METHOD /path".
	Routes []string
}

const managedPrefix = "/api/v1/managed/"

func managedRoutes(routes ...string) []string {
	for i, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		if !strings.HasPrefix(path, "/") {
			routes[i] = method + " " + managedPrefix + path
		}
	}
	return routes
}

// Rights is the list, the widest rights last.
func Rights() []RightsLine {
	line := func(needs Role, where RightsWhere, text string, routes ...string) RightsLine {
		return RightsLine{Text: text, Needs: needs, Where: where, Routes: managedRoutes(routes...)}
	}
	operatorThere := func(text string, routes ...string) RightsLine {
		return line(RoleOperator, RightsInEnvironments, text, routes...)
	}
	operator := func(text string, routes ...string) RightsLine {
		return line(RoleOperator, RightsInWorkspace, text, routes...)
	}
	owner := func(text string, routes ...string) RightsLine {
		return line(RoleOwner, RightsInWorkspace, text, routes...)
	}
	everybody := func(text string, routes ...string) RightsLine {
		return line(RoleReader, RightsInWorkspace, text, routes...)
	}
	return []RightsLine{
		everybody("Sign in, see your own rights, and change your own password and second factor",
			"GET /api/v1/me", "GET /api/v1/rights", "POST /api/v1/me/password", "GET /api/v1/me/second-factor",
			"POST /api/v1/me/second-factor", "POST /api/v1/me/second-factor/confirm", "POST /api/v1/me/second-factor/remove",
			"GET /api/v1/sessions", "DELETE /api/v1/sessions", "DELETE /api/v1/sessions/{id}"),
		everybody("See hosts, what was found on them, groups, environments and agents",
			"GET hosts", "GET hosts/{id}", "GET hosts/events", "GET hosts/{id}/facts/history", "GET hosts/{id}/packages",
			"GET hosts/{id}/drift", "GET hosts/{id}/explain", "GET host-relationships", "GET groups", "GET groups/{id}",
			"GET /api/v1/environments", "GET /api/v1/agents", "GET /api/v1/agents/controller-key",
			"GET access-profiles", "GET access-profiles/{id}"),
		everybody("See runs, schedules, templates and workflows, without what was printed",
			"GET operations", "GET operations/{id}", "GET operations/{id}/events", "GET operations/{id}/provenance",
			"POST operations/preview", "GET schedules", "GET schedules/{id}", "GET run-templates", "GET run-templates/{id}",
			"GET workflows", "GET workflows/{id}", "GET workflows/{id}/versions", "GET workflows/{id}/versions/{number}",
			"GET workflows/{id}/runs", "GET workflow-runs/{id}"),
		everybody("See configurations, assignments, plans, rollouts, policies and imports",
			"GET configurations", "GET configurations/{id}", "GET configurations/{id}/revisions",
			"GET configurations/{id}/revisions/{number}", "GET config-assignments", "GET config-assignments/{id}",
			"GET config-assignments/{id}/drift", "GET config-assignments/{id}/items/{item}/explain",
			"GET config-assignments/{id}/decisions", "GET config-assignments/{id}/allow-list", "GET config-assignments/{id}/pauses",
			"GET config-plans", "GET config-plans/{id}", "GET config-plans/{id}/apply", "GET config-plans/{id}/provenance",
			"GET config-rollouts", "GET config-rollouts/{id}", "GET config-policies", "GET config-policies/{id}",
			"GET config-policies/{id}/revisions", "GET config-policies/{id}/revisions/{number}", "POST config-policy-tests",
			"GET files", "GET files/entry", "GET compliance-packs", "GET compliance-report", "GET imports", "GET imports/{id}", "GET imports/{id}/numbers",
			"GET imports/{id}/numbers/{number}"),
		operatorThere("Add, change, move, check and remove hosts",
			"POST hosts", "POST hosts/batch", "PUT hosts/{id}", "PATCH hosts/{id}/labels", "DELETE hosts/{id}", "POST hosts/{id}/check"),
		operatorThere("Run commands and templates, cancel runs, and read what they printed",
			"POST operations", "POST operations/{id}/cancel", "GET operations/{id}/targets/{hostId}/output", "GET operations/{id}/export"),
		operatorThere("Start, pause, resume and stop workflow runs",
			"POST workflows/{id}/runs", "POST workflow-runs/{id}/pause", "POST workflow-runs/{id}/resume", "POST workflow-runs/{id}/abort"),
		operatorThere("Make, change, switch on and off, and delete schedules",
			"POST schedules", "PUT schedules/{id}", "DELETE schedules/{id}", "POST schedules/{id}/enable", "POST schedules/{id}/disable"),
		operatorThere("Put configurations on hosts: plan, apply, roll out, pause, promote and go back",
			"POST config-assignments", "PUT config-assignments/{id}", "DELETE config-assignments/{id}",
			"POST config-assignments/{id}/plans", "POST config-assignments/{id}/promote", "POST config-assignments/{id}/rollback",
			"POST config-assignments/{id}/pauses", "DELETE config-assignments/{id}/pauses/{pauseId}", "POST config-plans/{id}/apply",
			"POST config-rollouts/{id}/pause", "POST config-rollouts/{id}/resume", "POST config-rollouts/{id}/abort"),
		operatorThere("Import a file, go back to an earlier one, and remove what it brought",
			"POST imports", "POST imports/{id}/rollback", "POST imports/{id}/remove"),
		line(RoleOperator, RightsSomewhere, "Write configurations and publish new versions",
			"POST configurations", "POST configurations/validate", "POST configurations/{id}/revisions"),
		line(RoleOperator, RightsSomewhere, "Read templates and workflows in full",
			"GET run-templates/{id}/revisions/{number}"),
		operator("Delete configurations", "DELETE configurations/{id}"),
		operator("Make, change and delete templates and workflows",
			"POST run-templates", "POST run-templates/validate", "POST run-templates/{id}/revisions", "DELETE run-templates/{id}",
			"POST workflows", "POST workflows/{id}/versions"),
		operator("Make, change and delete environments, groups and relationships between hosts",
			"POST /api/v1/environments", "PUT /api/v1/environments/{id}", "DELETE /api/v1/environments/{id}",
			"POST groups", "PUT groups/{id}", "DELETE groups/{id}", "POST host-relationships", "DELETE host-relationships/{id}"),
		operator("Export everything into one file", "GET export"),
		owner("Approve or reject what waits for approval",
			"POST operations/{id}/approve", "POST operations/{id}/reject", "POST workflow-runs/{id}/approve", "POST workflow-runs/{id}/reject",
			"POST config-rollouts/{id}/approve", "POST config-rollouts/{id}/reject", "POST config-assignments/{id}/approval"),
		owner("Keep secrets and access entries, trust host keys, prepare hosts and manage agents",
			"GET /api/v1/secrets", "POST /api/v1/secrets", "GET /api/v1/secrets/{id}", "DELETE /api/v1/secrets/{id}",
			"GET /api/v1/secrets/{id}/versions", "POST /api/v1/secrets/{id}/rotate", "DELETE /api/v1/secrets/{id}/versions/{version}",
			"POST /api/v1/secrets/rewrap", "POST access-profiles", "PUT access-profiles/{id}", "DELETE access-profiles/{id}",
			"POST access-profiles/{id}/rotate-credential", "POST hosts/{id}/trust", "POST hosts/{id}/trust-agent", "POST host-preparations", "POST host-permissions",
			"POST /api/v1/agents/{id}/revoke", "GET /api/v1/agents/enrollment-tokens", "POST /api/v1/agents/enrollment-tokens",
			"DELETE /api/v1/agents/enrollment-tokens/{id}", "GET /api/v1/agents/signing-keys", "POST /api/v1/agents/signing-keys/next",
			"POST /api/v1/agents/signing-keys/next/activate", "DELETE /api/v1/agents/signing-keys/next",
			"GET /api/v1/agents/join-tokens", "POST /api/v1/agents/join-tokens", "DELETE /api/v1/agents/join-tokens/{id}"),
		owner("Invite and remove people, give roles and make API tokens",
			"GET /api/v1/members", "POST /api/v1/members", "PUT /api/v1/members/{id}/role", "DELETE /api/v1/members/{id}",
			"DELETE /api/v1/members/{id}/second-factor", "POST /api/v1/members/{id}/link",
			"PUT /api/v1/members/{id}/environments/{environmentId}/role", "DELETE /api/v1/members/{id}/environments/{environmentId}/role",
			"GET /api/v1/members/invitations", "POST /api/v1/members/invitations", "DELETE /api/v1/members/invitations/{id}",
			"GET /api/v1/tokens", "POST /api/v1/tokens", "DELETE /api/v1/tokens/{id}"),
		owner("Change policies and settings, and read the audit trail",
			"POST config-policies", "POST config-policies/{id}/revisions", "DELETE config-policies/{id}",
			"GET /api/v1/runtime-config", "PUT /api/v1/runtime-config", "GET /api/v1/runtime-config/revisions",
			"GET /api/v1/runtime-config/revisions/{revision}", "GET /api/v1/runtime-config/status",
			"POST /api/v1/runtime-config/rollback", "POST /api/v1/runtime-config/validate",
			"GET /api/v1/audit/events", "GET /api/v1/audit/verify", "POST /api/v1/audit/prune"),
	}
}

// RightsShown is the list for people. With runRequests, where the server lets
// people ask an owner for a command (ADR-139), it says so after what everybody
// may do. The line has no route of its own: a submission needs the role
// operator, or asks.
func RightsShown(runRequests bool) []RightsLine {
	lines := Rights()
	if !runRequests {
		return lines
	}
	end := slices.IndexFunc(lines, func(line RightsLine) bool { return line.Needs != RoleReader })
	return slices.Insert(lines, end, RightsLine{Needs: RoleReader, Where: RightsInWorkspace,
		Text: "Ask an owner to run a command, and see whether it worked; an API token cannot ask"})
}

var routeParameter = regexp.MustCompile(`(:[A-Za-z]+|\{[A-Za-z]+\})`)

// routeKey is a route without the names of its parameters, so that the router's
// form and the documented one are the same.
func routeKey(route string) string { return routeParameter.ReplaceAllString(route, "*") }

// EnvironmentRolesAbove keeps the environment roles that give more than role,
// which are the only ones that change anything (ADR-111 §2).
func EnvironmentRolesAbove(role Role, in []MemberEnvironmentRole) []MemberEnvironmentRole {
	return slices.DeleteFunc(slices.Clone(in), func(r MemberEnvironmentRole) bool { return !RoleRaised(role, r.Role) })
}

// DescribeRoles says what somebody is: "a reader, and operator in staging".
func DescribeRoles(role Role, in []MemberEnvironmentRole) string {
	article := "a "
	if role == RoleOwner || role == RoleOperator {
		article = "an "
	}
	raised := EnvironmentRolesAbove(role, in)
	if len(raised) == 0 {
		return article + string(role)
	}
	names := make([]string, len(raised))
	for i, r := range raised {
		names[i] = r.Environment
	}
	where := names[0]
	if last := len(names) - 1; last > 0 {
		where = strings.Join(names[:last], ", ") + " and " + names[last]
	}
	return article + string(role) + ", and " + string(RoleOperator) + " in " + where
}

// Refusal says what is missing for a route and who can help, to a signed-in
// person who was refused with err. "" when their role is not the reason, and
// for API tokens.
func Refusal(method, route string, principal Principal, roles []MemberEnvironmentRole, err error) string {
	if principal.APITokenID != 0 || principal.Role == RoleOwner || !ValidRole(principal.Role) {
		return ""
	}
	var needs string
	var environment *EnvironmentRoleError
	if errors.As(err, &environment) {
		needs = "the operator role there"
		if !RoleOperator.Allows(environment.Permission) {
			needs = "the owner role"
		}
	} else {
		needs = missingFor(routeKey(method+" "+route), principal)
	}
	if needs == "" {
		return ""
	}
	return "This needs " + needs + ". You are " + DescribeRoles(principal.Role, roles) + ". An owner can change that."
}

func missingFor(route string, principal Principal) string {
	for _, line := range Rights() {
		if !slices.ContainsFunc(line.Routes, func(r string) bool { return routeKey(r) == route }) {
			continue
		}
		switch {
		case line.Needs == RoleReader:
		case line.Needs == RoleOwner:
			return "the owner role"
		case line.Where != RightsInWorkspace:
			if !principal.AllowsSomewhere(PermissionRunsExecute) {
				return "the operator role"
			}
		case !principal.Role.Allows(PermissionRunsExecute):
			if principal.AllowsSomewhere(PermissionRunsExecute) {
				return "the operator role in the whole workspace"
			}
			return "the operator role"
		}
		return ""
	}
	return ""
}

// NamedEnvironmentRoles gives a principal's environment roles the names of the
// environments, in the order of environments.
func NamedEnvironmentRoles(roles map[int]Role, environments []*Environment) []MemberEnvironmentRole {
	var named []MemberEnvironmentRole
	for _, e := range environments {
		if role, ok := roles[e.ID]; ok {
			named = append(named, MemberEnvironmentRole{EnvironmentID: e.ID, Environment: e.Name, Role: role})
		}
	}
	return named
}
