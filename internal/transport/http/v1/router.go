// Package v1 provides version 1 of the Machinarchy HTTP API,
// including its routes, handlers, and request/response types.
package v1

import (
	"time"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/platform/sessionkey"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"

	// Sub-domain packages
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/agents"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/audit"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/auth"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/configuration"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/environments"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/managedresource"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/members"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/rights"
	secretapi "github.com/machinarchy/machinarchy/internal/transport/http/v1/secret"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/tokens"
)

// Repositories groups the domain ports required by the v1 HTTP transport.
// Concrete database adapters are assembled at the process composition root.
type Repositories struct {
	Users domain.UserStore
	// Invitations is nil where email invitations are not wired.
	Invitations  domain.InvitationService
	Environments domain.EnvironmentStore
	Access       domain.AccessStore
	Sessions     domain.SessionStore
	// SessionKeys signs and verifies login sessions; SessionTTL is their lifetime.
	SessionKeys *sessionkey.Keyring
	SessionTTL  time.Duration
	// AllowedOrigins are the browser origins, besides the API's own, whose
	// cookie-authenticated requests may change state.
	AllowedOrigins []string
	// PlainHTTPOrigins also accepts the API's own origin over plain HTTP, for
	// development; otherwise such an origin has to be in AllowedOrigins.
	PlainHTTPOrigins bool
	Audit            domain.AuditStore
	// DenialAudit records authz.denied events; nil disables them.
	DenialAudit *middleware.DenialAuditor
	// TokenAudit records credentials refused with 401; nil disables it.
	TokenAudit *middleware.TokenAuditor
	// AnchorGuard refuses an audit prune while the external anchor is stale;
	// nil when anchoring is not required (ADR-063).
	AnchorGuard   domain.AnchorGuard
	Configuration *runtimeconfig.Service
	Secrets       *secrets.Service
	// OperationData is rewrapped together with secrets (AUDIT S-07).
	OperationData    secretapi.OperationDataRewrapper
	ManagedResources *service.ManagedResourceService
	// RunApproval says who can ask an owner for a command, for /me and /rights;
	// ManagedResources decides with its own.
	RunApproval domain.RunApprovalPolicy
	// Agents lists enrolled agents; AgentGateway is nil where the gateway
	// does not run; AgentKeys is nil when it is not configured.
	Agents       agents.Lister
	AgentGateway agents.Gateway
	AgentKeys    agents.SigningKeys
	// AgentURL is the address agents connect to; empty when none is set.
	AgentURL string
	// AgentRelease is the agent release the server carries, "" when none.
	AgentRelease string
	// AgentFiles is that release, for machines that join; nil when none.
	AgentFiles *agentinstall.Release
	// AgentInstaller hands it out; nil when agents are off. The server sets it.
	AgentInstaller *agentinstall.Installer
	SignupEnabled  func() bool
	// OwnerSecondFactor is set where owners need a second factor; nil asks for
	// none (ADR-123 §3).
	OwnerSecondFactor middleware.SecondFactorReader
	// Stopping closes when the server shuts down; event streams end then.
	Stopping <-chan struct{}
}

// RegisterRoutes mounts the public /auth routes and the authenticated /v1
// routes on the API group. Each package's routes.go owns its prefix and its
// access rule (permission, owner, human session); this function only builds
// the handlers and mounts the packages in one place. The session keys and TTL
// come from repos. Optional packages are mounted only when their dependency is
// configured.
func RegisterRoutes(
	api *echo.Group,
	repos Repositories,
	authServ domain.AuthService,
	secureCookies bool,
	signupEnabled bool,
	tokenService domain.APITokenService,
	memberService domain.MemberService,
	auditService domain.AuditService,
) {
	authHandler := auth.NewHandler(authServ, secureCookies, signupEnabled, repos.SessionTTL)
	if repos.SignupEnabled != nil {
		authHandler.SetSignupEnabledProvider(repos.SignupEnabled)
	}

	authHandler.SetOwnerSecondFactor(repos.OwnerSecondFactor)
	authHandler.SetEnvironments(repos.Environments)
	authHandler.SetRunApproval(repos.RunApproval)
	if repos.Access != nil {
		authHandler.SetTokenLookup(repos.Access)
	}

	// Public: no authentication middleware.
	auth.RegisterRoutes(api, authHandler, middleware.SameOriginUnlessBearer(repos.AllowedOrigins, !repos.PlainHTTPOrigins))

	// Everything else needs a valid session or API token.
	chain := []echo.MiddlewareFunc{
		middleware.JWTAuth(repos.SessionKeys, repos.SessionTTL, secureCookies, repos.Access, repos.Sessions, repos.TokenAudit)}
	if repos.Users != nil {
		// Before AuditActor and the denial auditor, which read the principal.
		chain = append(chain, middleware.EnvironmentRoles(repos.Users), middleware.ExplainRefusals(repos.Environments))
	}
	chain = append(chain, middleware.AuditActor(), middleware.FreshCode())
	if repos.DenialAudit != nil {
		chain = append(chain, repos.DenialAudit.Middleware())
	}
	// After the denial auditor, which records what it refuses.
	chain = append(chain, middleware.ScopedTokenRoutes())
	if repos.OwnerSecondFactor != nil {
		chain = append(chain, middleware.RequireOwnerSecondFactor(repos.OwnerSecondFactor))
	}
	chain = append(chain, middleware.SameOrigin(repos.AllowedOrigins, !repos.PlainHTTPOrigins))
	v1 := api.Group("/v1", chain...)
	auth.RegisterSessionRoutes(v1, authHandler)
	environment := environments.NewHandler(repos.Environments)
	if repos.ManagedResources != nil {
		environment.WithDefaultAccess(repos.ManagedResources)
	}
	environments.RegisterRoutes(v1, environment)
	tokens.RegisterRoutes(v1, tokens.NewHandler(tokenService))
	// Without all three stores there is nothing to say.
	if who, err := service.NewRightsService(repos.Users, repos.Access, repos.Environments); err == nil {
		rights.RegisterRoutes(v1, rights.NewHandler(who).WithRunRequests(repos.RunApproval.Requests))
	}
	members.RegisterRoutes(v1, members.NewHandler(memberService))
	members.RegisterSecondFactorRoutes(v1, members.NewSecondFactorHandler(authServ))
	if repos.Invitations != nil {
		members.RegisterInvitationRoutes(api, v1, members.NewInvitationHandler(repos.Invitations))
	}
	audit.RegisterRoutes(v1, audit.NewHandler(auditService))
	if repos.Configuration != nil {
		configuration.RegisterRoutes(v1, configuration.NewHandler(repos.Configuration))
	}
	if repos.Secrets != nil {
		secretapi.RegisterRoutes(v1, secretapi.NewHandler(repos.Secrets, repos.OperationData))
	}
	if repos.Agents != nil {
		handler := agents.NewHandler(repos.Agents, repos.AgentGateway, repos.AgentKeys).
			WithAgentURL(repos.AgentURL).WithAgentRelease(repos.AgentRelease).WithInstaller(repos.AgentInstaller)
		if repos.ManagedResources != nil {
			handler.WithJoinTokens(repos.ManagedResources)
			agents.RegisterJoinRoute(api, handler)
		}
		agents.RegisterRoutes(v1, handler)
	}
	if repos.ManagedResources != nil {
		managed := managedresource.NewHandler(repos.ManagedResources)
		managed.SetStopping(repos.Stopping)
		managedresource.RegisterRoutes(v1, managed)
	}
}
