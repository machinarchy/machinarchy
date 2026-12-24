package netpolicy

import (
	"context"
	"net"
	"net/netip"
	"time"
)

// fallbackDelay is how long the first address family is tried alone before the
// other one is tried beside it (RFC 8305, as net.Dialer does).
const fallbackDelay = 300 * time.Millisecond

type dialAddr func(context.Context, netip.Addr) (net.Conn, error)

// dialFamilies connects to one of addrs, which the policy has already allowed.
// The addresses of the first one's family are tried in turn; those of the other
// family start after fallbackDelay, or at once when the first family failed, so
// that a silent IPv6 address does not use up the time for IPv4. The first
// connection wins and no other stays open. When none connects, the error is
// that of IPv4, the family a controller can more often reach: it says more
// than "no route to network".
func dialFamilies(ctx context.Context, addrs []netip.Addr, dial dialAddr) (net.Conn, error) {
	var first, other []netip.Addr
	for _, addr := range addrs {
		if addr.Unmap().Is4() == addrs[0].Unmap().Is4() {
			first = append(first, addr)
		} else {
			other = append(other, addr)
		}
	}
	if len(other) == 0 {
		return dialInTurn(ctx, first, dial)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
		ipv4 bool
	}
	results := make(chan result, 2)
	start := func(list []netip.Addr) {
		go func() {
			conn, err := dialInTurn(ctx, list, dial)
			results <- result{conn, err, list[0].Unmap().Is4()}
		}()
	}
	start(first)
	running, fallback := 1, time.NewTimer(fallbackDelay)
	defer fallback.Stop()
	startOther := func() {
		if other != nil {
			start(other)
			other, running = nil, running+1
		}
	}
	var winner net.Conn
	var failed error
	for running > 0 {
		select {
		case <-fallback.C:
			if winner == nil {
				startOther()
			}
		case got := <-results:
			running--
			switch {
			case got.err != nil:
				if got.ipv4 || failed == nil {
					failed = got.err
				}
				if winner == nil {
					startOther()
				}
			case winner == nil:
				winner, other = got.conn, nil
				cancel() // the other family stops dialing
			default:
				_ = got.conn.Close()
			}
		}
	}
	if winner != nil {
		return winner, nil
	}
	return nil, failed
}

func dialInTurn(ctx context.Context, addrs []netip.Addr, dial dialAddr) (net.Conn, error) {
	var lastErr error
	for _, addr := range addrs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dial(ctx, addr)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}
