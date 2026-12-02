package middleware

import "time"

// SetDenialClock replaces the auditor's clock in tests.
func SetDenialClock(a *DenialAuditor, now func() time.Time) { a.now = now }

// SetTokenClock replaces the token auditor's clock in tests.
func SetTokenClock(a *TokenAuditor, now func() time.Time) { a.now = now }
