package managedresource

import "github.com/labstack/echo/v4"

// RegisterRoutes mounts /managed on the authenticated v1 group. Access is
// decided per call by the service from the caller's principal.
func RegisterRoutes(v1 *echo.Group, h *Handler) {
	g := v1.Group("/managed")
	g.GET("/hosts", h.ListHosts)
	g.POST("/hosts", h.CreateHost)
	g.POST("/hosts/batch", h.CreateHostsBatch)
	g.GET("/hosts/:id", h.GetHost)
	g.GET("/hosts/:id/facts/history", h.GetHostFactsHistory)
	g.GET("/hosts/:id/packages", h.GetHostPackages)
	g.PUT("/hosts/:id", h.UpdateHost)
	g.DELETE("/hosts/:id", h.DeleteHost)
	g.PATCH("/hosts/:id/labels", h.SetHostLabels)
	g.POST("/hosts/:id/trust", h.TrustHostKeys)
	g.POST("/hosts/:id/check", h.CheckHost)
	g.GET("/access-profiles", h.ListProfiles)
	g.POST("/access-profiles", h.CreateProfile)
	g.GET("/access-profiles/:id", h.GetProfile)
	g.PUT("/access-profiles/:id", h.UpdateProfile)
	g.POST("/access-profiles/:id/rotate-credential", h.RotateProfileCredential)
	g.DELETE("/access-profiles/:id", h.DeleteProfile)
	g.GET("/groups", h.ListGroups)
	g.POST("/groups", h.CreateGroup)
	g.GET("/groups/:id", h.GetGroup)
	g.PUT("/groups/:id", h.UpdateGroup)
	g.DELETE("/groups/:id", h.DeleteGroup)
	g.GET("/operations", h.ListOperations)
	g.POST("/operations", h.SubmitOperation)
	g.POST("/operations/preview", h.PreviewOperation)
	g.GET("/operations/:id", h.GetOperation)
	g.GET("/operations/:id/export", h.ExportOperation)
	g.POST("/operations/:id/cancel", h.CancelOperation)
	g.POST("/operations/:id/approve", h.ApproveOperation)
	g.POST("/operations/:id/reject", h.RejectOperation)
	g.GET("/operations/:id/targets/:hostId/output", h.TargetOutput)
}
