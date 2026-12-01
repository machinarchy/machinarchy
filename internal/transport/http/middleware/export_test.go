package middleware

import "time"

// SetDenialClock replaces the auditor's clock in tests.
func SetDenialClock(a *DenialAuditor, now func() time.Time) { a.now = now }
