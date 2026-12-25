package sshclient

import (
	"errors"
	"net"
)

// Stage is a part of opening a connection.
type Stage int

// The stages, in the order they happen.
const (
	StageUnknown Stage = iota // nothing was dialed
	StageName                 // looking up the host name
	StagePort                 // the TCP connection
	StageHostKey              // the SSH handshake up to an accepted host key
	StageLogin                // everything after it: a credential may have been sent
)

// stageError adds the stage to an error without changing its text.
type stageError struct {
	stage Stage
	error
}

func (e stageError) Unwrap() error { return e.error }

func atStage(stage Stage, err error) error { return stageError{stage, err} }

// StageOf returns the stage at which opening a connection failed.
func StageOf(err error) Stage {
	var staged stageError
	if errors.As(err, &staged) {
		return staged.stage
	}
	return StageUnknown
}

// dialStage is the stage of an error of the dialer.
func dialStage(err error) Stage {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return StageName
	}
	return StagePort
}
