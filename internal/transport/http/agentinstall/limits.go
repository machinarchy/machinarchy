package agentinstall

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Limits keep downloads from filling the server (ADR-135 §3). They are per
// process, like the request limits.
type Limits struct {
	// AtOnce and AtOnceFrom are the downloads that run at the same time, in
	// total and to one client network. The others wait their turn, Waiting of
	// them, for at most Wait.
	AtOnce, AtOnceFrom, Waiting int
	Wait                        time.Duration
	// Step is how long the client may take for the next 32 KiB, and Whole for
	// the whole file: the time limit of a normal answer is too short for 5 MB
	// on a slow line.
	Step, Whole time.Duration
}

// DefaultLimits let 200 machines behind one address install at the same time.
// Wait stays below the minute after which the installer gives a silent
// connection up; it then tries four more times.
var DefaultLimits = Limits{AtOnce: 512, AtOnceFrom: 64, Waiting: 2048, Wait: 45 * time.Second, Step: 30 * time.Second, Whole: 15 * time.Minute}

// ErrBusy means that no turn came in time.
var ErrBusy = errors.New("too many downloads at once")

// Gate hands out the turns.
type Gate struct {
	limits Limits
	all    chan struct{}

	mu      sync.Mutex
	waiting int
	from    map[string]*turns
}

type turns struct {
	slots chan struct{}
	users int
}

// NewGate returns a gate with nobody in it.
func NewGate(limits Limits) *Gate {
	return &Gate{limits: limits, all: make(chan struct{}, limits.AtOnce), from: map[string]*turns{}}
}

// Enter waits for a turn of client. The caller calls leave when it is done.
func (g *Gate) Enter(ctx context.Context, client string) (leave func(), err error) {
	g.mu.Lock()
	if g.waiting >= g.limits.Waiting {
		g.mu.Unlock()
		return nil, ErrBusy
	}
	g.waiting++
	mine := g.from[client]
	if mine == nil {
		mine = &turns{slots: make(chan struct{}, g.limits.AtOnceFrom)}
		g.from[client] = mine
	}
	mine.users++
	g.mu.Unlock()
	forget := func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if mine.users--; mine.users == 0 {
			delete(g.from, client)
		}
	}
	defer func() {
		g.mu.Lock()
		g.waiting--
		g.mu.Unlock()
	}()

	timer := time.NewTimer(g.limits.Wait)
	defer timer.Stop()
	// Its own turn first, so that one network in the queue holds no turn of the others.
	for _, slots := range []chan struct{}{mine.slots, g.all} {
		select {
		case slots <- struct{}{}:
			continue
		case <-timer.C:
			err = ErrBusy
		case <-ctx.Done():
			err = ctx.Err()
		}
		if slots == g.all {
			<-mine.slots
		}
		forget()
		return nil, err
	}
	return sync.OnceFunc(func() {
		<-g.all
		<-mine.slots
		forget()
	}), nil
}

// paced moves the write deadline on with each piece the client takes.
type paced struct {
	http.ResponseWriter
	control *http.ResponseController
	step    time.Duration
	end     time.Time
}

// Paced returns w for one download. It replaces the listener's time limits,
// which are made for small answers, by those of limits.
func Paced(w http.ResponseWriter, limits Limits) http.ResponseWriter {
	return &paced{ResponseWriter: w, control: http.NewResponseController(w), step: limits.Step, end: time.Now().Add(limits.Whole)}
}

func (p *paced) Write(data []byte) (int, error) {
	deadline := time.Now().Add(p.step)
	if deadline.After(p.end) {
		deadline = p.end
	}
	// A writer without deadlines, as in a test, has no limit to move either.
	if err := p.control.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	return p.ResponseWriter.Write(data)
}
