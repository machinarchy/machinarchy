package auth

import (
	"github.com/labstack/echo/v4"
)

// RegisterRoutes mounts the public /auth routes on the API group (no
// authentication middleware). logoutChecks run before logout, which acts on the
// session cookie and so needs its own cross-origin check.
func RegisterRoutes(api *echo.Group, h *Handler, logoutChecks ...echo.MiddlewareFunc) {
	g := api.Group("/auth")
	g.POST("/signup", h.SignUp)
	g.POST("/login", h.Login)
	g.POST("/logout", h.Logout, logoutChecks...)
}

// RegisterSessionRoutes mounts the authenticated self-service routes (the
// caller's profile, sessions and password) on the v1 group.
func RegisterSessionRoutes(v1 *echo.Group, h *Handler) {
	v1.GET("/me", h.GetMe)
	v1.GET("/sessions", h.ListSessions)
	v1.DELETE("/sessions", h.RevokeAllSessions)
	v1.DELETE("/sessions/:id", h.RevokeSession)
	v1.POST("/me/password", h.ChangePassword)
}
