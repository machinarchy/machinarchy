package service

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// passwordCost is the bcrypt cost of new password hashes. One comparison takes
// about 0.2 s on one CPU of a small server. An account with a cheaper hash gets
// a new one at its next sign-in. Only UseCheapPasswordHashesInTests changes it.
var passwordCost = 12

// UseCheapPasswordHashesInTests makes sign-ins quick for the tests of a whole
// server: at the real cost, one takes seconds under the race detector. Call it
// from TestMain, before anything reads the cost. It panics outside a test
// binary, so no server can weaken its hashes with it.
func UseCheapPasswordHashesInTests() {
	if !testing.Testing() {
		panic("cheap password hashes are for tests only")
	}
	passwordCost = bcrypt.MinCost
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), passwordCost)
	return string(hash), err
}

// passwordChecker compares passwords with stored hashes. Every refusal costs
// the work of one comparison at cost, whatever the account has: a cheaper hash
// from before, a value that is no hash (a locked account), or no account.
type passwordChecker struct {
	cost    int
	dummies map[int][]byte // hashes of nothing, by cost
	compare func(hash, password []byte) bool
}

func newPasswordChecker(cost int) (*passwordChecker, error) {
	c := &passwordChecker{cost: cost, dummies: map[int][]byte{}, compare: func(hash, password []byte) bool {
		return bcrypt.CompareHashAndPassword(hash, password) == nil
	}}
	for cost := bcrypt.MinCost; cost <= c.cost; cost++ {
		dummy, err := dummyHash(cost)
		if err != nil {
			return nil, err
		}
		c.dummies[cost] = dummy
	}
	return c, nil
}

// matches reports whether password is the one of hash; renew is true when it is
// and the hash is cheaper than new ones. An empty hash stands for no account.
func (c *passwordChecker) matches(hash, password string) (ok, renew bool) {
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil {
		c.compare(c.dummies[c.cost], []byte(password))
		return false, false
	}
	if c.compare([]byte(hash), []byte(password)) {
		return true, cost < c.cost
	}
	// The work doubles with each cost, so a hash of cost n and one dummy each of
	// n, n+1, … below c.cost add up to one comparison at c.cost.
	for ; cost < c.cost; cost++ {
		c.compare(c.dummies[cost], []byte(password))
	}
	return false, false
}

// dummyHash is a well-formed bcrypt hash that no known password has: its salt
// and its digest are random.
func dummyHash(cost int) ([]byte, error) {
	var random [16 + 23]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("generate dummy password hash: %w", err)
	}
	encoding := base64.NewEncoding("./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789").WithPadding(base64.NoPadding)
	return fmt.Appendf(nil, "$2a$%02d$%s%s", cost, encoding.EncodeToString(random[:16]), encoding.EncodeToString(random[16:])), nil
}
