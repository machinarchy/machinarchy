package porttest

import (
	"fmt"
	"net"
	"testing"
)

func TestFreePortsAreDistinctAndOutsideTheKernelsRange(t *testing.T) {
	seen := map[int]bool{}
	for range 200 {
		port := Free(t)
		if seen[port] || port < first || port >= 32768 {
			t.Fatalf("port %d: seen %v", port, seen[port])
		}
		seen[port] = true
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", Free(t)))
	if err != nil {
		t.Fatal(err)
	}
	_ = listener.Close()
}
