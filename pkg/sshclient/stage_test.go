package sshclient

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

func failingDialer(err error) func(context.Context, string, string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) { return nil, err }
}

// A failed connection says how far it came, and keeps its reason and text.
func TestStageOfAFailedConnection(t *testing.T) {
	server := sshtest.Start(t, sshtest.Options{Password: serverPassword})
	slow := sshtest.Start(t, sshtest.Options{Password: serverPassword, LoginDelay: 5 * time.Second})
	mute, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen on loopback: %v", err)
	}
	t.Cleanup(func() { _ = mute.Close() }) // the kernel accepts; nobody ever answers
	for name, tc := range map[string]struct {
		server *sshtest.Server
		change func(*DialParams)
		stage  Stage
		reason error
	}{
		"unknown name": {server, func(p *DialParams) {
			p.Dialer = failingDialer(&net.DNSError{Err: "no such host", IsNotFound: true})
		}, StageName, domain.ErrNameNotResolved},
		"DNS does not answer": {server, func(p *DialParams) {
			p.Dialer = failingDialer(&net.DNSError{Err: "i/o timeout", IsTimeout: true})
		}, StageName, domain.ErrConnectionTimeout},
		"closed port": {server, func(p *DialParams) { p.Dialer = failingDialer(domain.ErrConnectionRefused) }, StagePort, nil},
		"nobody speaks": {server, func(p *DialParams) { p.Port = mute.Addr().(*net.TCPAddr).Port },
			StageHostKey, domain.ErrConnectionTimeout},
		"other key":      {server, func(p *DialParams) { p.ExpectedFingerprint = "SHA256:" + strings.Repeat("B", 43) }, StageHostKey, nil},
		"wrong password": {server, func(p *DialParams) { p.SecretData = "wrong" }, StageLogin, domain.ErrAuthenticationFailed},
		"slow login":     {slow, func(*DialParams) {}, StageLogin, domain.ErrConnectionTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			params := passwordParams(tc.server)
			params.HandshakeTimeout = 300 * time.Millisecond
			tc.change(&params)
			err := TestConnection(timeout(t, 10*time.Second), params)
			if got := StageOf(err); got != tc.stage || (tc.reason != nil && !errors.Is(err, tc.reason)) {
				t.Fatalf("stage %d, error %v; want stage %d, %v", got, err, tc.stage, tc.reason)
			}
		})
	}
	if err := TestConnection(timeout(t, 5*time.Second), DialParams{}); StageOf(err) != StageUnknown {
		t.Errorf("nothing was dialed, yet the stage is %d", StageOf(err))
	}
	if StageOf(nil) != StageUnknown {
		t.Error("no error has a stage")
	}
}
