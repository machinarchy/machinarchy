package grpc

import (
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// setUserTimeout ends a connection whose sent data stays unacknowledged. The
// library does this only for a *net.TCPConn, which limitedConn hides.
func setUserTimeout(conn net.Conn, timeout time.Duration) {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return
	}
	// Without the option the keepalive ping still ends a dead connection.
	_ = raw.Control(func(fd uintptr) { //nolint:errcheck // best effort, see above
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(timeout/time.Millisecond)) //nolint:errcheck // #nosec G115 -- a file descriptor fits in int
	})
}
