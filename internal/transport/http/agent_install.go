package http

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	custommw "github.com/machinarchy/machinarchy/internal/transport/http/middleware"
	v1 "github.com/machinarchy/machinarchy/internal/transport/http/v1"
)

// What one client network (agentinstall.Network) may ask for. The packed agent:
// 600 at once, so 200 machines with two more tries each, then one in two
// seconds, about 21 Mbit/s. The small script has a budget of its own, so that
// asking for it stops no download: 600 at once, then ten a second, about
// 3 Mbit/s.
var (
	archiveRequests = custommw.Config{RequestsPerSec: 0.5, Burst: 600, Network: agentinstall.Network}
	scriptRequests  = custommw.Config{RequestsPerSec: 10, Burst: 600, Network: agentinstall.Network}
)

// agentInstall serves the installer and the packed agent. installer is nil
// where agents are off or the server carries no release.
type agentInstall struct {
	installer *agentinstall.Installer
	limits    agentinstall.Limits
	gate      *agentinstall.Gate
}

// newAgentInstall is nil unless agents are on in this process and it carries a
// release of the agent.
func newAgentInstall(cfg bootconfig.Config, repositories v1.Repositories) (*agentinstall.Installer, error) {
	if !cfg.AgentGateway.Enabled() || repositories.AgentFiles == nil || repositories.AgentKeys == nil {
		return nil, nil
	}
	installer, err := agentinstall.New(*repositories.AgentFiles, agentinstall.Config{
		WebURLs: append([]string{cfg.AgentGateway.PublicURL}, cfg.HTTP.CORSAllowedOrigins...),
		// A configured address counts more than the one of the request.
		AnyHost: cfg.Environment != bootconfig.Production && cfg.AgentGateway.PublicURL == "",
		// The same order as the CLI and the web UI: the setting, the name of
		// the public URL, else the address of the server itself.
		AgentURL: func(webURL string) string {
			if known := cfg.AgentGateway.WithURLFrom(webURL).URL; known != "" {
				return known
			}
			parsed, err := url.Parse(webURL)
			if err != nil {
				return ""
			}
			return parsed.Scheme + "://" + parsed.Host
		},
		Keys: repositories.AgentKeys.PublicKeys,
	})
	if err != nil {
		return nil, fmt.Errorf("hand out the agent: %w", err)
	}
	return installer, nil
}

// register adds the routes also when there is nothing to hand out: they are the
// server's, so the web UI does not answer there.
func (a *agentInstall) register(e *echo.Echo, scripts, archives *custommw.RateLimiter) {
	e.GET("/install/agent.sh", a.script, scripts.Middleware())
	e.GET("/install/:file", a.archive, archives.Middleware())
}

// script hands out the installer of this server.
// @Summary Installer of the agent
// @Description The shell script that installs the agent and joins with a one-time token. It knows the address and the public keys of this
// @Description server and the checksums of the packed agent, and holds no secret. 404 when agents are off.
// @Tags Agents
// @Produce plain
// @Success 200 {string} string "Shell script"
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /install/agent.sh [get]
func (a *agentInstall) script(c echo.Context) error {
	if a.installer == nil {
		return echo.ErrNotFound
	}
	offer, ok := a.installer.Offer(c.Request())
	if !ok {
		slog.Warn("the agent installer is not handed out: this server knows no usable web address, address for agents or signing key",
			"settings", "MACHINARCHY_PUBLIC_URL, MACHINARCHY_AGENT_GATEWAY_URL")
		return echo.ErrNotFound
	}
	// no-transform: a changed byte does not pass the checksum of the command.
	c.Response().Header().Set("Cache-Control", "no-store, no-transform")
	return c.Blob(http.StatusOK, "text/x-shellscript; charset=utf-8", offer.Script)
}

// archive hands out a packed agent.
// @Summary Packed agent
// @Description machinarchy-agent_vX.Y.Z_linux_amd64.tar.gz or _arm64, as it was released. The installer fetches it. Ranges are answered, so a
// @Description download that broke off goes on. Many downloads at once wait their turn. 404 when agents are off.
// @Tags Agents
// @Produce octet-stream
// @Param file path string true "File name"
// @Success 200 {file} file
// @Success 206 {file} file
// @Failure 404 {object} httperr.Body
// @Failure 416 {string} string "The range is outside the file"
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Header 503 {integer} Retry-After "Seconds to wait before the next request"
// @Router /install/{file} [get]
func (a *agentInstall) archive(c echo.Context) error {
	if a.installer == nil {
		return echo.ErrNotFound
	}
	data, ok := a.installer.Archive(c.Param("file"))
	if !ok {
		return echo.ErrNotFound
	}
	// The listener's read limit would end the request while it waits. There is
	// nothing more to read.
	limits := http.NewResponseController(c.Response())
	if err := errors.Join(limits.SetReadDeadline(time.Time{}), limits.SetWriteDeadline(time.Now().Add(a.limits.Wait+a.limits.Step))); err != nil {
		slog.Debug("a download keeps the time limits of a normal answer", "error", err)
	}
	leave, err := a.gate.Enter(c.Request().Context(), agentinstall.Network(c.RealIP()))
	if err != nil {
		c.Response().Header().Set("Retry-After", strconv.Itoa(10))
		return httperr.Status(c, http.StatusServiceUnavailable, "too many downloads at once; try again")
	}
	defer leave()
	header := c.Response().Header()
	// Not Content-Encoding: the machine checks the packed bytes.
	header.Set("Content-Type", "application/gzip")
	header.Set("Cache-Control", "public, max-age=86400, no-transform")
	http.ServeContent(a.gate.Paced(c.Response()), c.Request(), "", time.Time{}, bytes.NewReader(data))
	return nil
}
