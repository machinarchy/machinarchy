package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// OnlyOwnerWait is how long after an owner was removed or lost the role the only
// one left cannot confirm changes alone: otherwise removing the other owner would
// be a quick way around them (ADR-123 §6). A constant, as OnePersonWait.
const OnlyOwnerWait = 7 * 24 * time.Hour

// ErrOnlyOwnerWait refuses a confirmation during OnlyOwnerWait. The error is an
// *OnlyOwnerWaitError, whose text is safe to show.
var ErrOnlyOwnerWait = errors.New("the only owner cannot confirm changes yet")

// OnlyOwnerWaitError says from when the only owner can confirm.
type OnlyOwnerWaitError struct{ From time.Time }

func (e *OnlyOwnerWaitError) Error() string {
	from := e.From.UTC().Add(time.Minute - time.Nanosecond).Truncate(time.Minute)
	return fmt.Sprintf("another owner was removed or lost the role less than 7 days ago, so you cannot confirm this alone. You can from %s UTC, and a second owner can approve it",
		from.Format("2006-01-02 15:04"))
}

func (e *OnlyOwnerWaitError) Unwrap() error { return ErrOnlyOwnerWait }

// OnlyOwnerNote says why the only owner could confirm a change: refusal is why
// they could not approve it. It is kept with the change.
func OnlyOwnerNote(refusal error) string {
	var set *OnePersonError
	if !errors.As(refusal, &set) {
		return "confirmed by the only owner, who also asked for it"
	}
	links := make([]string, len(set.Grants))
	for i, grant := range set.Grants {
		links[i] = grantText(grant)
	}
	return "confirmed by the only owner; " + strings.Join(links, ", ")
}

func grantText(grant MemberGrant) string {
	return fmt.Sprintf("%s set up %s on %s", grant.GrantedByName, grant.Username, grant.GrantedAt.UTC().Format(time.DateOnly))
}
