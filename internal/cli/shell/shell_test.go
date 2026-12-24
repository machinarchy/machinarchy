package shell

import "testing"

func TestQuotePowerShell(t *testing.T) {
	t.Parallel()

	for arg, want := range map[string]string{
		"web-01":             "web-01",
		`C:\Users\ann\key`:   `C:\Users\ann\key`,
		"tier=web":           "tier=web",
		"--dry-run":          "--dry-run",
		"--file=a.yaml":      "'--file=a.yaml'",
		"-l:x":               "'-l:x'",
		"":                   "''",
		`C:\My Files\key`:    `'C:\My Files\key'`,
		"it's":               "'it''s'",
		"a\u2019; calc":      "'a\u2019\u2019; calc'",
		"\u2018\u201a\u201b": "'\u2018\u2018\u201a\u201a\u201b\u201b'",
		"$(calc)":            "'$(calc)'",
		"`calc`":             "'`calc`'",
		"@splat":             "'@splat'",
		"a,b":                "'a,b'",
		"~/key":              "'~/key'",
		"a;b|c&d":            "'a;b|c&d'",
		`x" --yes "y`:        NotQuotable,
		`dir\" --yes`:        NotQuotable,
		`"a b"`:              NotQuotable,
		"\"a\tb\"":           NotQuotable,
		`x "y z"`:            `'x \"y z\"'`,
		`{"a": 1}`:           `'{\"a\": 1}'`,
		`dir\"x`:             `'dir\\\"x'`,
		"line\nbreak":        "'line\nbreak'",
		"\u00e4":             "'\u00e4'",
	} {
		if got := QuotePowerShell(arg); got != want {
			t.Errorf("QuotePowerShell(%q) = %s, want %s", arg, got, want)
		}
	}
}

func TestPipe(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		powerShell bool
		variables  []string
		want       string
	}{
		{false, []string{"TOKEN"}, `printf '%s' "$TOKEN" | machinarchy x`},
		{false, []string{"OLD", "NEW"}, `printf '%s\n%s\n' "$OLD" "$NEW" | machinarchy x`},
		{true, []string{"TOKEN"}, `$env:TOKEN | machinarchy x`},
		{true, []string{"OLD", "NEW"}, `$env:OLD, $env:NEW | machinarchy x`},
	} {
		if got := pipe(tc.powerShell, "machinarchy x", tc.variables); got != tc.want {
			t.Errorf("pipe(%t, %v) = %s, want %s", tc.powerShell, tc.variables, got, tc.want)
		}
	}
}

func TestMove(t *testing.T) {
	t.Parallel()

	if got, want := move(false, "/a b/c.yaml", "/a b/c.yaml.old"), `mv "/a b/c.yaml" "/a b/c.yaml.old"`; got != want {
		t.Errorf("POSIX: %s, want %s", got, want)
	}
	if got, want := move(true, `C:\a b\c.yaml`, `C:\a b\c.yaml.old`), `Move-Item -LiteralPath 'C:\a b\c.yaml' -Destination 'C:\a b\c.yaml.old'`; got != want {
		t.Errorf("PowerShell: %s, want %s", got, want)
	}
}
