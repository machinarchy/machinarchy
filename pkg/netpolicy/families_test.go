package netpolicy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

var (
	v6 = netip.MustParseAddr("2001:db8::1")
	v4 = netip.MustParseAddr("192.0.2.1")
	b4 = netip.MustParseAddr("192.0.2.2")
)

// dialLog answers each address as told: connect, refuse, or stay silent.
type dialLog struct {
	mu      sync.Mutex
	answers map[netip.Addr]string
	dialed  []netip.Addr
	open    []*closing
}

type closing struct {
	net.Conn
	closed bool
}

func (c *closing) Close() error { c.closed = true; return nil }

var (
	errRefused = errors.New("refused")
	errNoRoute = errors.New("no route to network")
)

func (d *dialLog) dial(ctx context.Context, addr netip.Addr) (net.Conn, error) {
	d.mu.Lock()
	d.dialed = append(d.dialed, addr)
	answer := d.answers[addr]
	d.mu.Unlock()
	switch answer {
	case "refuse":
		return nil, errRefused
	case "no route":
		return nil, errNoRoute
	case "silent":
		<-ctx.Done()
		return nil, ctx.Err()
	case "slow":
		select {
		case <-time.After(2 * fallbackDelay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	conn := &closing{}
	d.mu.Lock()
	d.open = append(d.open, conn)
	d.mu.Unlock()
	return conn, nil
}

func TestASilentIPv6AddressDoesNotHoldUpIPv4(t *testing.T) {
	log := &dialLog{answers: map[netip.Addr]string{v6: "silent", v4: "connect"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	conn, err := dialFamilies(ctx, []netip.Addr{v6, v4}, log.dial)
	if err != nil || conn == nil || time.Since(started) > 2*time.Second {
		t.Fatalf("conn %v, error %v after %v", conn, err, time.Since(started))
	}
}

func TestDialFamilies(t *testing.T) {
	for name, tc := range map[string]struct {
		addrs   []netip.Addr
		answers map[netip.Addr]string
		dialed  int
		fails   bool
	}{
		"the first answers at once":      {[]netip.Addr{v6, v4}, map[netip.Addr]string{v6: "connect", v4: "connect"}, 1, false},
		"a refusal starts the other":     {[]netip.Addr{v6, v4}, map[netip.Addr]string{v6: "refuse", v4: "connect"}, 2, false},
		"a slow first, a refused second": {[]netip.Addr{v6, v4}, map[netip.Addr]string{v6: "slow", v4: "refuse"}, 2, false},
		"both slow":                      {[]netip.Addr{v4, v6}, map[netip.Addr]string{v4: "slow", v6: "slow"}, 2, false},
		"both refuse":                    {[]netip.Addr{v4, v6}, map[netip.Addr]string{v4: "refuse", v6: "refuse"}, 2, true},
		"IPv4 says why":                  {[]netip.Addr{v6, v4}, map[netip.Addr]string{v6: "no route", v4: "refuse"}, 2, true},
		"one family, in turn":            {[]netip.Addr{v4, b4}, map[netip.Addr]string{v4: "refuse", b4: "connect"}, 2, false},
	} {
		t.Run(name, func(t *testing.T) {
			log := &dialLog{answers: tc.answers}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := dialFamilies(ctx, tc.addrs, log.dial)
			if (err != nil) != tc.fails || (conn == nil) != tc.fails || tc.fails && !errors.Is(err, errRefused) {
				t.Fatalf("conn %v, error %v", conn, err)
			}
			log.mu.Lock()
			defer log.mu.Unlock()
			if len(log.dialed) != tc.dialed {
				t.Fatalf("dialed %v", log.dialed)
			}
			// Only the returned connection stays open.
			for _, other := range log.open {
				if other != conn && !other.closed {
					t.Fatal("a second connection was left open")
				}
			}
		})
	}
}
