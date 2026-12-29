package http

import (
	"net"
	nethttp "net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// refuseForwardedJoin guards the address of a joining server, which becomes
// the address of a host (ADR-129 §3). X-Forwarded-For is believed only when a
// trusted proxy sent it, it names one address, and that address is not itself
// inside the trusted ranges: a proxy appends to what its caller sent, and a
// range that also holds servers would let one of them name any address in it.
// A caller inside a listed range that connects itself cannot be told from a
// proxy, so the list has to name proxies only. With two proxies in a chain the
// outer one has to overwrite the header, and the inner one pass it on as it is.
func refuseForwardedJoin(trusted []netip.Prefix) echo.MiddlewareFunc {
	listed := func(value string) bool {
		address, err := netip.ParseAddr(value)

		return err == nil && slices.ContainsFunc(trusted, func(prefix netip.Prefix) bool { return prefix.Contains(address.Unmap().WithZone("")) })
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			request := c.Request()
			forwarded := request.Header.Values(echo.HeaderXForwardedFor)
			if c.Path() != "/api/v1/join" || len(forwarded) == 0 {
				return next(c)
			}
			refuse := func(why string) error { return httperr.Status(c, nethttp.StatusBadRequest, why) }
			peer, _, err := net.SplitHostPort(request.RemoteAddr)
			if err != nil || !listed(peer) {
				return refuse("a proxy that is not trusted forwarded this request; add its address to MACHINARCHY_TRUSTED_PROXIES")
			}
			if len(forwarded) != 1 || strings.Contains(forwarded[0], ",") {
				return refuse("X-Forwarded-For names more than one address; the outer proxy has to overwrite it with the address of its caller " +
					"(see MACHINARCHY_TRUSTED_PROXIES)")
			}
			if listed(c.RealIP()) {
				return refuse("the address of this server is inside MACHINARCHY_TRUSTED_PROXIES, so it cannot be told from a proxy; list only your proxies there")
			}

			return next(c)
		}
	}
}
