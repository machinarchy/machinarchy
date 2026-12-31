package http

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/web"
)

// uiContentSecurityPolicy replaces the API's policy on UI responses: scripts,
// styles, fonts, images, requests and the web app manifest of this origin only,
// nothing inline (ADR-105 §2).
const uiContentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// reservedPaths belong to the server: an unknown address under them is a 404,
// never the UI's page.
var reservedPaths = []string{"/api", "/healthz", "/metrics", "/openapi.json", "/scalar", "/debug", "/install"}

// registerUI serves the built web UI. An address that is not a file is one of
// the UI's own routes and gets index.html. Without a built UI nothing is
// registered.
// hasUI reports whether this build carries the web UI, so a client only points
// to pages that exist.
func hasUI() bool {
	files, err := web.Files()
	if err != nil {
		return false
	}
	_, err = fs.Stat(files, "index.html")

	return err == nil
}

func registerUI(e *echo.Echo, files fs.FS) {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return
	}
	assets := http.FileServerFS(files)
	handler := func(c echo.Context) error {
		requested := c.Request().URL.Path
		for _, reserved := range reservedPaths {
			if requested == reserved || strings.HasPrefix(requested, reserved+"/") {
				return echo.ErrNotFound
			}
		}
		header := c.Response().Header()
		header.Set("Content-Security-Policy", uiContentSecurityPolicy)
		name := strings.TrimPrefix(path.Clean(requested), "/")
		if info, err := fs.Stat(files, name); err == nil && !info.IsDir() && name != "index.html" {
			// Vite names everything under assets/ by its content.
			if strings.HasPrefix(name, "assets/") {
				header.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			assets.ServeHTTP(c.Response(), c.Request())
			return nil
		}
		// A missing asset is missing, not a page.
		if strings.HasPrefix(name, "assets/") {
			return echo.ErrNotFound
		}
		header.Set("Cache-Control", "no-cache")
		return c.HTMLBlob(http.StatusOK, index)
	}
	e.GET("/*", handler)
	e.HEAD("/*", handler)
}
