package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The rule of ADR-122. Both are constants on purpose: a setting could be put
// to zero by the person it should stop.
const (
	// OnePersonWait is how long a grant ties two accounts together.
	OnePersonWait = 7 * 24 * time.Hour
	// firstDay is how long after the oldest account grants do not count, for
	// good, so that the people who set up a server never wait for each other.
	firstDay = 24 * time.Hour
)

// ErrOnePerson refuses an approval between accounts that one person set up in
// the last 7 days (ADR-122). The error is a *OnePersonError, whose text is safe
// to show to the approver.
var ErrOnePerson = errors.New("the approver and the requester count as one person")

// OnePersonError says why two accounts count as one person, and until when.
type OnePersonError struct {
	// Grants lead from the account both trails share to the requester, then to
	// the approver. They are the ones that hold longest, so they match From.
	Grants []MemberGrant
	// From is when this approver may approve for this requester, unless
	// somebody sets up one of the accounts again.
	From time.Time
}

func (e *OnePersonError) Error() string {
	links := make([]string, len(e.Grants))
	for i, grant := range e.Grants {
		links[i] = fmt.Sprintf("%s set up %s on %s", grant.GrantedByName, grant.Username, grant.GrantedAt.UTC().Format(time.DateOnly))
	}
	// Rounded up: at the minute shown the approval works.
	from := e.From.UTC().Add(time.Minute - time.Nanosecond).Truncate(time.Minute)
	return fmt.Sprintf("you and the person who asked count as one person for now: %s. Another owner can approve this; you can from %s UTC",
		strings.Join(links, ", "), from.Format("2006-01-02 15:04"))
}

func (e *OnePersonError) Unwrap() error { return ErrOnePerson }

// CheckOnePerson refuses with a *OnePersonError when requester and approver,
// two different accounts, count as one person at now: the grants of the last 7
// days are followed back from each, and the two trails, each starting with the
// account itself, share an account. grants are those of the workspace;
// firstAccount is when the oldest account of the server was created.
func CheckOnePerson(requester, approver int, grants []MemberGrant, firstAccount, now time.Time) error {
	byAccount := map[int][]MemberGrant{}
	var ends []time.Time
	for _, grant := range grants {
		end := grant.GrantedAt.Add(OnePersonWait)
		if grant.GrantedAt.Before(firstAccount.Add(firstDay)) || !now.Before(end) {
			continue
		}
		byAccount[grant.UserID] = append(byAccount[grant.UserID], grant)
		ends = append(ends, end)
	}
	slices.SortFunc(ends, time.Time.Compare)

	// Trails only get shorter as grants end, so the first end after which
	// nothing is shared is the answer.
	var refusal *OnePersonError
	for at := now; ; {
		path, shared := sharedTrail(requester, approver, byAccount, at)
		if !shared {
			break
		}
		next := slices.IndexFunc(ends, at.Before)
		if next < 0 {
			return ErrOnePerson // the same account; callers refuse that before
		}
		at = ends[next]
		refusal = &OnePersonError{Grants: path, From: at}
	}
	if refusal == nil {
		return nil
	}
	return refusal
}

// sharedTrail returns the shortest way over the grants that hold at at from an
// account in both trails to a, then to b.
func sharedTrail(a, b int, byAccount map[int][]MemberGrant, at time.Time) ([]MemberGrant, bool) {
	fromA, _ := trail(a, byAccount, at)
	fromB, order := trail(b, byAccount, at)
	best, found := []MemberGrant(nil), false
	for _, account := range order {
		toA, ok := fromA[account]
		if !ok {
			continue
		}
		if path := slices.Concat(toA, fromB[account]); !found || len(path) < len(best) {
			best, found = path, true
		}
	}
	return best, found
}

// trail follows the grants that hold at at back from account. For each account
// it reaches, itself included, it gives the grants that lead from there to
// account; order lists them nearest first. An account is visited once, so two
// that raised each other make no loop.
func trail(account int, byAccount map[int][]MemberGrant, at time.Time) (paths map[int][]MemberGrant, order []int) {
	paths, order = map[int][]MemberGrant{account: nil}, []int{account}
	for i := 0; i < len(order); i++ {
		for _, grant := range byAccount[order[i]] {
			if _, seen := paths[grant.GrantedBy]; seen || !at.Before(grant.GrantedAt.Add(OnePersonWait)) {
				continue
			}
			paths[grant.GrantedBy] = slices.Concat([]MemberGrant{grant}, paths[order[i]])
			order = append(order, grant.GrantedBy)
		}
	}
	return paths, order
}
