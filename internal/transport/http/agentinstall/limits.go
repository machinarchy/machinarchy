package agentinstall

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Limits keep downloads from filling the server (ADR-135 §3). They are per
// process, like the request limits. From is a client network, see Network.
type Limits struct {
	// AtOnce and AtOnceFrom are the downloads that run at the same time, in
	// total and to one network. The others wait their turn, Waiting and
	// WaitingFrom of them, for at most Wait.
	AtOnce, AtOnceFrom, Waiting, WaitingFrom int
	Wait                                     time.Duration
	// Step is how long the client may take for the next 32 KiB, and Whole for
	// the whole file: the time limit of a normal answer is too short for 5 MB
	// on a slow line.
	Step, Whole time.Duration
	// Slowest is the bytes per second a download must reach on average, after
	// SlowFor, while all places are taken and others wait. A slow line is left
	// alone otherwise, and the installer goes on where it was cut off.
	Slowest int
	SlowFor time.Duration
}

// DefaultLimits let 200 machines behind one address install at the same time.
// Wait stays below the minute after which the installer gives a silent
// connection up; it then tries four more times.
var DefaultLimits = Limits{AtOnce: 512, AtOnceFrom: 64, Waiting: 2048, WaitingFrom: 192, Wait: 45 * time.Second,
	Step: 20 * time.Second, Whole: 15 * time.Minute, Slowest: 32 << 10, SlowFor: 10 * time.Second}

var (
	// ErrBusy means that no turn came in time.
	ErrBusy = errors.New("too many downloads at once")
	// ErrTooSlow ends a download whose place others wait for.
	ErrTooSlow = errors.New("the download is too slow while others wait")
)

// Network is what a limit counts as one client: an IPv4 address, or an IPv6 /48,
// because many providers give one customer that much (domain.ClientKey, for the
// sign-in, counts a /64).
func Network(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if addr = addr.Unmap(); err != nil || addr.Is4() {
		return domain.ClientKey(ip)
	}
	prefix, err := addr.WithZone("").Prefix(48)
	if err != nil {
		return domain.ClientKey(ip)
	}
	return prefix.String()
}

// Gate hands out the turns, so that no network keeps the others out: a place
// that gets free goes to the network with the fewest downloads, and in a full
// queue a network with less waiting takes the place of the one with the most.
type Gate struct {
	limits Limits

	mu               sync.Mutex
	running, waiting int
	arrived          uint64
	from             map[string]*network
}

type network struct {
	running int
	queue   []*turn
}

// turn is one download that waits. done gets nil for a place, else ErrBusy.
type turn struct {
	number uint64
	done   chan error
}

// NewGate returns a gate with nobody in it.
func NewGate(limits Limits) *Gate {
	return &Gate{limits: limits, from: map[string]*network{}}
}

// Enter waits for a turn of client. The caller calls leave when it is done.
func (g *Gate) Enter(ctx context.Context, client string) (leave func(), err error) {
	leave = sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.free(client)
	})
	mine, err := g.join(client)
	if err != nil {
		return nil, err
	}
	timer := time.NewTimer(g.limits.Wait)
	defer timer.Stop()
	select {
	case err = <-mine.done:
	case <-timer.C:
		err = g.giveUp(client, mine, ErrBusy)
	case <-ctx.Done():
		err = g.giveUp(client, mine, ctx.Err())
	}
	if err != nil {
		return nil, err
	}
	return leave, nil
}

// Crowded says that all places are taken and somebody waits for one.
func (g *Gate) Crowded() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running >= g.limits.AtOnce && g.waiting > 0
}

// join puts a download into the queue of its network. It has its turn at once
// when a place is free.
func (g *Gate) join(client string) (*turn, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	mine := g.from[client]
	if mine == nil {
		mine = &network{}
	}
	if len(mine.queue) >= g.limits.WaitingFrom {
		return nil, ErrBusy
	}
	if g.waiting >= g.limits.Waiting && !g.dropFromLongerThan(len(mine.queue)+1) {
		return nil, ErrBusy
	}
	g.arrived++
	waits := &turn{number: g.arrived, done: make(chan error, 1)}
	mine.queue = append(mine.queue, waits)
	g.from[client] = mine
	g.waiting++
	g.next()
	return waits, nil
}

// dropFromLongerThan sends the last one of the longest queue away.
func (g *Gate) dropFromLongerThan(length int) bool {
	var name string
	for client, other := range g.from {
		if len(other.queue) > length {
			name, length = client, len(other.queue)
		}
	}
	if name == "" {
		return false
	}
	longest := g.from[name]
	last := longest.queue[length-1]
	longest.queue = longest.queue[:length-1]
	g.waiting--
	last.done <- ErrBusy
	return true
}

// next gives free places away: to the network with the fewest downloads, and of
// those to the one that waits longest.
func (g *Gate) next() {
	for g.running < g.limits.AtOnce {
		var best *network
		for _, other := range g.from {
			if len(other.queue) == 0 || other.running >= g.limits.AtOnceFrom {
				continue
			}
			if best == nil || other.running < best.running || other.running == best.running && other.queue[0].number < best.queue[0].number {
				best = other
			}
		}
		if best == nil {
			return
		}
		first := best.queue[0]
		best.queue = best.queue[1:]
		best.running++
		g.running++
		g.waiting--
		first.done <- nil
	}
}

func (g *Gate) free(client string) {
	g.from[client].running--
	g.running--
	g.next()
	g.forget(client)
}

func (g *Gate) forget(client string) {
	if mine := g.from[client]; mine != nil && mine.running == 0 && len(mine.queue) == 0 {
		delete(g.from, client)
	}
}

// giveUp takes a turn back. It may have come, or been dropped, just now.
func (g *Gate) giveUp(client string, mine *turn, why error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	select {
	case err := <-mine.done:
		if err == nil {
			g.free(client)
		}
		return why
	default:
	}
	waits := g.from[client]
	waits.queue = slices.DeleteFunc(waits.queue, func(other *turn) bool { return other == mine })
	g.waiting--
	g.forget(client)
	return why
}

// paced moves the write deadline on with each piece the client takes.
type paced struct {
	http.ResponseWriter
	control *http.ResponseController
	limits  Limits
	crowded func() bool
	start   time.Time
	sent    int64
}

// Paced returns w for one download. It replaces the listener's time limits,
// which are made for small answers, by those of the gate.
func (g *Gate) Paced(w http.ResponseWriter) http.ResponseWriter {
	return &paced{ResponseWriter: w, control: http.NewResponseController(w), limits: g.limits, crowded: g.Crowded, start: time.Now()}
}

func (p *paced) Write(data []byte) (int, error) {
	now := time.Now()
	if took := now.Sub(p.start); took > p.limits.SlowFor && float64(p.sent) < took.Seconds()*float64(p.limits.Slowest) && p.crowded() {
		return 0, ErrTooSlow
	}
	deadline := now.Add(p.limits.Step)
	if end := p.start.Add(p.limits.Whole); deadline.After(end) {
		deadline = end
	}
	// A writer without deadlines, as in a test, has no limit to move either.
	if err := p.control.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	n, err := p.ResponseWriter.Write(data)
	p.sent += int64(n)
	return n, err
}
