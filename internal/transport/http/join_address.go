package http

import (
	"net"
	nethttp "net/http"
	"net/netip"
	"slices"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// refuseForwardedJoin guards the address of a joining server, which becomes
// the address of a host (ADR-129 §3). X-Forwarded-For is believed only when a
// trusted proxy sent it and the address it names is not itself inside the
// trusted ranges: a range that also holds servers would let one of them name
// any address in it. A list that names client ranges still lets a caller
// inside them name an address outside, so it has to name proxies only.
func refuseForwardedJoin(trusted []netip.Prefix) echo.MiddlewareFunc {
	listed := func(value string) bool {
		address, err := netip.ParseAddr(value)

		return err == nil && slices.ContainsFunc(trusted, func(prefix netip.Prefix) bool { return prefix.Contains(address.Unmap().WithZone("")) })
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			request := c.Request()
			if c.Path() != "/api/v1/join" || len(request.Header.Values(echo.HeaderXForwardedFor)) == 0 {
				return next(c)
			}
			peer, _, err := net.SplitHostPort(request.RemoteAddr)
			if err != nil || !listed(peer) {
				return httperr.Status(c, nethttp.StatusBadRequest,
					"a proxy that is not trusted forwarded this request; add its address to MACHINARCHY_TRUSTED_PROXIES")
			}
			if listed(c.RealIP()) {
				return httperr.Status(c, nethttp.StatusBadRequest,
					"the address of this server is inside MACHINARCHY_TRUSTED_PROXIES, so it cannot be told from a proxy; list only your proxies there")
			}

			return next(c)
		}
	}
}
