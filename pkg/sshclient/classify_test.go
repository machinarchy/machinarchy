package sshclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// A timeout, a name that is not in DNS and a closed port each get their own
// error, so the Host's reason says which one it was.
func TestClassifyNetworkErrorTellsTimeoutDNSAndRefusedApart(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"closed port", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, domain.ErrConnectionRefused},
		{"name not in DNS", &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "nope.invalid", IsNotFound: true}}, domain.ErrNameNotResolved},
		{"timeout", &net.OpError{Op: "dial", Err: timeoutError{}}, domain.ErrConnectionTimeout},
		{"DNS server timeout", &net.OpError{Op: "dial", Err: &net.DNSError{Err: "i/o timeout", Name: "slow.example", IsTimeout: true}}, domain.ErrConnectionTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyNetworkError(context.Background(), fmt.Errorf("dial: %w", tc.err))
			if !errors.Is(got, tc.want) {
				t.Fatalf("classifyNetworkError = %v, want %v", got, tc.want)
			}
		})
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }
