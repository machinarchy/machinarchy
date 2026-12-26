package runtimeconfig

import (
	"reflect"
	"slices"
	"testing"
)

// limited is a configuration with every limit of ADR-123 §5 set.
func limited() Config {
	c := Defaults()
	c.Operations.Enabled = true
	c.Operations.AllowedPrograms = []string{"uptime", "systemctl status {unit}"}
	c.SSH.AllowedCIDRs = []string{"10.0.0.0/8", "192.0.2.0/24"}
	c.SSH.DeniedCIDRs = []string{"10.9.0.0/16"}
	c.SSH.AllowedPorts = []int{22, 2222}
	c.SSH.AllowPrivate, c.SSH.AllowLoopback = true, true
	return c
}

func TestWidens(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(from, to *Config)
		want   bool
	}{
		"nothing changes":              {func(_, _ *Config) {}, false},
		"other settings":               {func(_, to *Config) { to.Logging.Level, to.Operations.Workers = "debug", 9 }, false},
		"another order, other spaces":  {func(_, to *Config) { to.Operations.AllowedPrograms = []string{" systemctl  status {unit}", "uptime"} }, false},
		"the same network, other bits": {func(_, to *Config) { to.SSH.AllowedCIDRs[0] = "10.1.2.3/8" }, false},
		"execution off":                {func(_, to *Config) { to.Operations.Enabled = false }, false},
		"execution on":                 {func(from, _ *Config) { from.Operations.Enabled = false }, true},
		"a program less":               {func(_, to *Config) { to.Operations.AllowedPrograms = to.Operations.AllowedPrograms[:1] }, false},
		"a program more":               {func(_, to *Config) { to.Operations.AllowedPrograms = append(to.Operations.AllowedPrograms, "df") }, true},
		"a program more, execution off": {func(from, to *Config) {
			from.Operations.Enabled, to.Operations.Enabled = false, false
			to.Operations.AllowedPrograms = append(to.Operations.AllowedPrograms, "df")
		}, true},
		"a program for another": {func(_, to *Config) { to.Operations.AllowedPrograms[0] = "df" }, true},
		"wider arguments":       {func(_, to *Config) { to.Operations.AllowedPrograms[1] = "systemctl status *" }, true},
		"every program":         {func(_, to *Config) { to.Operations.AllowedPrograms = []string{"*"} }, true},
		// Narrower in fact, but not by the lists alone.
		"some programs for every one": {func(from, _ *Config) { from.Operations.AllowedPrograms = []string{"*"} }, true},
		"no program, execution off":   {func(_, to *Config) { to.Operations.Enabled, to.Operations.AllowedPrograms = false, nil }, true},
		"a network less":              {func(_, to *Config) { to.SSH.AllowedCIDRs = to.SSH.AllowedCIDRs[:1] }, false},
		"a network more":              {func(_, to *Config) { to.SSH.AllowedCIDRs = append(to.SSH.AllowedCIDRs, "198.51.100.0/24") }, true},
		"a larger network":            {func(_, to *Config) { to.SSH.AllowedCIDRs[1] = "192.0.0.0/16" }, true},
		"a smaller network":           {func(_, to *Config) { to.SSH.AllowedCIDRs[0] = "10.1.0.0/16" }, true},
		"no network list":             {func(_, to *Config) { to.SSH.AllowedCIDRs = nil }, true},
		"a first network list":        {func(from, _ *Config) { from.SSH.AllowedCIDRs = nil }, true},
		"a denied network more":       {func(_, to *Config) { to.SSH.DeniedCIDRs = append(to.SSH.DeniedCIDRs, "10.8.0.0/16") }, false},
		"a denied network less":       {func(_, to *Config) { to.SSH.DeniedCIDRs = nil }, true},
		"a smaller denied network":    {func(_, to *Config) { to.SSH.DeniedCIDRs[0] = "10.9.1.0/24" }, true},
		"a port less":                 {func(_, to *Config) { to.SSH.AllowedPorts = []int{22} }, false},
		"a port more":                 {func(_, to *Config) { to.SSH.AllowedPorts = append(to.SSH.AllowedPorts, 80) }, true},
		"no port list":                {func(_, to *Config) { to.SSH.AllowedPorts = nil }, true},
		"private addresses off":       {func(_, to *Config) { to.SSH.AllowPrivate = false }, false},
		"private addresses on":        {func(from, _ *Config) { from.SSH.AllowPrivate = false }, true},
		"this computer off":           {func(_, to *Config) { to.SSH.AllowLoopback = false }, false},
		"this computer on":            {func(from, _ *Config) { from.SSH.AllowLoopback = false }, true},
		"narrower and wider at once":  {func(_, to *Config) { to.SSH.AllowPrivate = false; to.SSH.AllowedPorts = []int{22, 80} }, true},
	} {
		t.Run(name, func(t *testing.T) {
			from, to := limited(), limited()
			tc.change(&from, &to)
			if got := Widens(from, to); got != tc.want {
				t.Errorf("Widens = %v, want %v", got, tc.want)
			}
		})
	}
}

// A new setting under ssh or operations may be a limit: whoever adds one decides
// in Widens whether it is, and then lists it here.
func TestWidensKnowsEveryLimit(t *testing.T) {
	known := []string{
		"SSH.AllowedCIDRs", "SSH.DeniedCIDRs", "SSH.AllowedPorts", "SSH.AllowPrivate", "SSH.AllowLoopback",
		"Operations.Enabled", "Operations.AllowedPrograms",
		// How fast and how much, not what or where.
		"SSH.ConnectTimeoutSeconds", "SSH.MaxConcurrent", "SSH.KeepaliveSeconds",
		"Operations.Workers", "Operations.TimeoutSeconds", "Operations.TargetLeaseSeconds",
	}
	for _, part := range []any{SSH{}, Operations{}} {
		for i := range reflect.TypeOf(part).NumField() {
			field := reflect.TypeOf(part).Name() + "." + reflect.TypeOf(part).Field(i).Name
			if !slices.Contains(known, field) {
				t.Errorf("%s is new: does a change of it need a fresh code?", field)
			}
		}
	}
}
