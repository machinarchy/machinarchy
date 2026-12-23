//go:build !linux

package grpc

import (
	"net"
	"time"
)

func setUserTimeout(net.Conn, time.Duration) {}
