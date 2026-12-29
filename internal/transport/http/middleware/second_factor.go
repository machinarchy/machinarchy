package middleware

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// SecondFactorReader says whether an account has a second factor.
type SecondFactorReader interface {
	GetSecondFactor(ctx context.Context, userID int, now time.Time) (domain.SecondFactorState, error)
}

// setupRoutes are what an owner without a second factor may still use where
// one is required: who they are, and setting it up. A new route stays closed.
var setupRoutes = map[string]bool{
	"GET /me":                        true,
	"GET /me/second-factor":          true,
	"POST /me/second-factor":         true,
	"POST /me/second-factor/confirm": true,
}

// DeniedNoSecondFactor marks a request refused by RequireOwnerSecondFactor.
const DeniedNoSecondFactor = "second_factor"

// RequireOwnerSecondFactor limits the session of an owner without a second
// factor to setting one up (MACHINARCHY_OWNER_SECOND_FACTOR=required). It looks
// at every request, so it also holds for sessions from before the setting, for
// somebody who has just become an owner, and after a removal. API tokens are
// never owners. Place it after JWTAuth.
func RequireOwnerSecondFactor(factors SecondFactorReader) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			principal, ok := Principal(c)
			if !ok || principal.Role != domain.RoleOwner || principal.APITokenID != 0 {
				return next(c)
			}
			route := c.Path()
			if i := strings.Index(route, "/v1/"); i >= 0 {
				route = route[i+len("/v1"):]
			}
			if setupRoutes[c.Request().Method+" "+route] {
				return next(c)
			}
			state, err := factors.GetSecondFactor(c.Request().Context(), principal.UserID, time.Now())
			if err != nil {
				return httperr.Unexpected(c, err, "unable to validate authorization")
			}
			if state.Enabled {
				return next(c)
			}
			markDenied(c, DeniedNoSecondFactor)
			return httperr.Write(c, http.StatusForbidden, httperr.CodeSecondFactorSetupRequired,
				"this server requires a second factor of its owners: sign in to the web UI and set one up in your account; until then this session can do nothing else")
		}
	}
}
