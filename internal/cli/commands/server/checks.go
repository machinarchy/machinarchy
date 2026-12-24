package server

import (
	"context"
	"errors"
	"net"
	"strconv"
	"syscall"
	"time"
)

// portTaken asks twice, because each way misses something: without root,
// Linux does not let us listen on 80 or 443, and a program that listens on
// another address of this computer does not answer on loopback.
func portTaken(ctx context.Context, port int) bool {
	for _, host := range []string{"", loopback} {
		listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			_ = listener.Close()
		} else if errors.Is(err, syscall.EADDRINUSE) {
			return true
		}
	}
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(loopback, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()

	return true
}

// ownAddress is the address this computer would send from. Opening a UDP
// socket sends nothing; 192.0.2.1 is a documentation address.
func ownAddress() string {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	address, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || address.IP.IsLoopback() || address.IP.IsUnspecified() {
		return ""
	}

	return address.IP.String()
}
