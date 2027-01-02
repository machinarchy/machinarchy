package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Limits of asking an owner for a command (ADR-139 §5, §8). They are fixed.
const (
	// MaxRunRequestBytes is the longest command, its arguments with one space
	// between them, so that an owner can read all of it.
	MaxRunRequestBytes = 1000
	// MaxWaitingRunRequests is how many requests of one person wait at once.
	MaxWaitingRunRequests = 5
	// MaxRunRequests is how often one person asks within RunRequestWindow.
	MaxRunRequests   = 20
	RunRequestWindow = 24 * time.Hour
)

var (
	// ErrRunRequestLimit: this person has asked as often as they may.
	ErrRunRequestLimit = errors.New("too many requests for a run")
	// ErrRunNotGranted is a refused run that says what the person can do instead.
	// It is also ErrPermissionDenied.
	ErrRunNotGranted = errors.New("this run was not started")
)

// MayRequestRuns reports whether p can ask an owner for a command. An API token
// never can: nobody is behind it to answer for a request.
func (p RunApprovalPolicy) MayRequestRuns(principal Principal) bool {
	return p.Requests && principal.UserID > 0 && principal.WorkspaceID > 0 && principal.APITokenID == 0 &&
		principal.Role.Allows(PermissionRunsRequest)
}

// RunNotGrantedError is Err, the missing right, with the way out.
type RunNotGrantedError struct {
	Err    error
	WayOut string
}

func (e *RunNotGrantedError) Error() string { return e.Err.Error() + ": " + e.WayOut }

func (e *RunNotGrantedError) Unwrap() error { return e.Err }

// Is makes the error match ErrRunNotGranted.
func (e *RunNotGrantedError) Is(target error) bool { return target == ErrRunNotGranted }

// CheckRunRequest refuses a command that an owner could not read in full, or not
// as it is. The command has passed ValidateArgv.
func CheckRunRequest(argv []string) error {
	size := len(argv) - 1
	for _, arg := range argv {
		size += len(arg)
		if strings.ContainsFunc(arg, Invisible) {
			return fmt.Errorf("%w: the command holds a character that nobody sees, so an owner could not read it as it is", ErrInvalidInput)
		}
	}
	if size > MaxRunRequestBytes {
		return fmt.Errorf("%w: a command that an owner is asked for has at most %d bytes, this one has %d", ErrInvalidInput, MaxRunRequestBytes, size)
	}
	return nil
}

// Invisible reports whether r shows nothing or changes how the text around it
// is read: control and formatting characters, fillers, variation selectors, the
// empty Braille pattern and every space but the plain one. The web UI spells the
// same out (web/src/visible.ts), except for the spaces.
func Invisible(r rune) bool {
	return !unicode.IsPrint(r) || r == 0x2800 || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// AuditReasonMemberRemoved is the reason of what ended because whoever started
// it is no longer a member (ADR-139 §6).
const AuditReasonMemberRemoved = "member_removed"
