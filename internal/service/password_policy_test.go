package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestCheckPasswordPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, password string
		ids            []string
		refused        bool
	}{
		{"common", "123qweasdzxc", nil, true},
		{"common mixed case", "1QAZ2wsx3EDC", nil, true},
		{"repeated", "aaaaaaaaaaaa", nil, true},
		{"digit sequence", "123456789012", nil, true},
		{"letter sequence", "abcdefghijkl", nil, true},
		{"descending sequence", "zyxwvutsrqpo", nil, true},
		{"contains username", "xx-alice-xx-yy-zz", []string{"Alice"}, true},
		{"contains email local part", "my.bobsmith.secret", []string{"", "bobsmith@example.com"}, true},
		{"passphrase", "correct horse battery staple", []string{"alice", "alice@example.com"}, false},
		{"short identifier ignored", "xx-al-xx-yy-zz-pp", []string{"al"}, false},
		{"no composition rule", "lowercaseonlyphrase", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkPasswordPolicy(tc.password, tc.ids...)
			if tc.refused != (err != nil) {
				t.Fatalf("refused = %v, err = %v", tc.refused, err)
			}
			if err != nil && !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("error %v does not wrap ErrInvalidInput", err)
			}
		})
	}
}

func TestCommonPasswordListIsLowercaseAndInRange(t *testing.T) {
	t.Parallel()
	lines := strings.Split(strings.TrimSpace(commonPasswordsRaw), "\n")
	if len(lines) < 9000 {
		t.Fatalf("list has %d entries", len(lines))
	}
	for _, line := range lines {
		if line != strings.ToLower(line) || len(line) < 12 || len(line) > 72 {
			t.Fatalf("bad entry %q", line)
		}
	}
}
