package controlmanager

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/time/rate"
)

// Bounds of the per-controller settings (ADR-074 §2).
const (
	MaxControllerWorkers = 128
	MaxTotalWorkers      = 512 // across all registered controllers
	MaxQueueCapacity     = 100000
	MaxRatePerSecond     = 10000
	MaxRateBurst         = 10000
	MinStepDuration      = time.Millisecond
	MaxStepTimeout       = time.Hour
	MaxRetryBaseDelay    = time.Hour
	MaxRetryDelay        = 24 * time.Hour
	MaxResyncInterval    = 24 * time.Hour
)

// ErrInvalidControllerConfig reports a setting outside its range.
var ErrInvalidControllerConfig = errors.New("controller setting is out of range")

// ControllerConfig bounds one controller's queue and workers. A zero field
// takes the engine's value from Config.
type ControllerConfig struct {
	Workers            int
	QueueCapacity      int
	RateLimitPerSecond rate.Limit
	RateBurst          int
	StepTimeout        time.Duration
	RetryBaseDelay     time.Duration
	RetryMaxDelay      time.Duration
	// ResyncInterval is the time between two scans of the controller's lister;
	// zero keeps the engine's.
	ResyncInterval time.Duration
}

func (c ControllerConfig) withDefaults(d Config) ControllerConfig {
	if c.Workers == 0 {
		c.Workers = d.Workers
	}
	if c.QueueCapacity == 0 {
		c.QueueCapacity = d.QueueCapacity
	}
	if c.RateLimitPerSecond == 0 {
		c.RateLimitPerSecond = d.RateLimitPerSecond
	}
	if c.RateBurst == 0 {
		c.RateBurst = d.RateBurst
	}
	if c.StepTimeout == 0 {
		c.StepTimeout = d.ReconcileTimeout
	}
	if c.RetryBaseDelay == 0 {
		c.RetryBaseDelay = d.RetryBaseDelay
	}
	if c.RetryMaxDelay == 0 {
		c.RetryMaxDelay = d.RetryMaxDelay
	}
	return c
}

func (c ControllerConfig) validate() error {
	refuse := func(name string, value, bounds any) error {
		return fmt.Errorf("%w: %s is %v, allowed %v", ErrInvalidControllerConfig, name, value, bounds)
	}
	switch {
	case c.Workers < 1 || c.Workers > MaxControllerWorkers:
		return refuse("workers", c.Workers, fmt.Sprintf("1 to %d", MaxControllerWorkers))
	case c.QueueCapacity < 1 || c.QueueCapacity > MaxQueueCapacity:
		return refuse("queue capacity", c.QueueCapacity, fmt.Sprintf("1 to %d", MaxQueueCapacity))
	case !(c.RateLimitPerSecond > 0 && c.RateLimitPerSecond <= MaxRatePerSecond):
		return refuse("rate limit", c.RateLimitPerSecond, fmt.Sprintf("above 0 to %d per second", MaxRatePerSecond))
	case c.RateBurst < 1 || c.RateBurst > MaxRateBurst:
		return refuse("rate burst", c.RateBurst, fmt.Sprintf("1 to %d", MaxRateBurst))
	case c.StepTimeout < MinStepDuration || c.StepTimeout > MaxStepTimeout:
		return refuse("step timeout", c.StepTimeout, fmt.Sprintf("%s to %s", MinStepDuration, MaxStepTimeout))
	case c.RetryBaseDelay < MinStepDuration || c.RetryBaseDelay > MaxRetryBaseDelay:
		return refuse("retry base delay", c.RetryBaseDelay, fmt.Sprintf("%s to %s", MinStepDuration, MaxRetryBaseDelay))
	case c.RetryMaxDelay < c.RetryBaseDelay || c.RetryMaxDelay > MaxRetryDelay:
		return refuse("retry maximum delay", c.RetryMaxDelay, fmt.Sprintf("the base delay (%s) to %s", c.RetryBaseDelay, MaxRetryDelay))
	case c.ResyncInterval != 0 && c.ResyncInterval < MinStepDuration || c.ResyncInterval > MaxResyncInterval:
		return refuse("resync interval", c.ResyncInterval, fmt.Sprintf("%s to %s", MinStepDuration, MaxResyncInterval))
	}
	return nil
}
