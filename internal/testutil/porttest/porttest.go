// Package porttest finds TCP ports for servers that tests start as processes.
package porttest

import (
	"fmt"
	mathrand "math/rand/v2"
	"net"
	"sync"
	"testing"
)

// The ports lie below those the kernel hands out by itself (32768 and up on
// Linux, 49152 and up on macOS). A port from there can go to any connection or
// listener between the moment a test picks it and the moment its server binds.
const (
	first = 20000
	count = 12000
)

var (
	mu   sync.Mutex
	used = map[int]bool{}
)

// Free returns a loopback port that nothing listens on. It never returns the
// same one twice in a test binary.
func Free(t testing.TB) int {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	for range 1000 {
		port := first + mathrand.N(count) // #nosec G404 -- a test port
		if used[port] {
			continue
		}
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			continue
		}
		_ = listener.Close()
		used[port] = true
		return port
	}
	t.Fatal("no free port found")
	return 0
}
