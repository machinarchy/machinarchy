package domain

// Bounds of the dispatcher's slots (ADR-074 §2), known to the settings and to
// the dispatcher. A probe slot holds one Host check.
const (
	DefaultProbeSlots = 16
	MaxDispatchSlots  = 128
)
