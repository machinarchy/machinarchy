package controlmanager

import "time"

// SetClock lets a test move past a deadline without waiting for it.
func (c *OperationController) SetClock(now func() time.Time) { c.now = now }
