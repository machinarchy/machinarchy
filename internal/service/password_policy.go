package service

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// common_passwords.txt: the 10,000 most frequent passwords of 12 to 72 bytes
// in the xato-net-10-million-passwords list of SecLists (MIT licence,
// Copyright (c) 2018 Daniel Miessler; common_passwords.LICENSE), lowercased,
// one per line. Shorter entries are not listed because the length rule already
// refuses them.
//
//go:embed common_passwords.txt
var commonPasswordsRaw string

var (
	commonPasswordsOnce sync.Once
	commonPasswords     map[string]struct{}
)

const errContainsIdentity = "This password contains your username or email. Try a longer phrase of a few random words."

const errTooCommon = "This password is too common. Try a longer phrase of a few random words."

func isCommonPassword(password string) bool {
	commonPasswordsOnce.Do(func() {
		lines := strings.Split(commonPasswordsRaw, "\n")
		commonPasswords = make(map[string]struct{}, len(lines))
		for _, line := range lines {
			if line = strings.TrimSpace(line); line != "" {
				commonPasswords[line] = struct{}{}
			}
		}
	})
	_, found := commonPasswords[strings.ToLower(password)]
	return found
}

// isRepeatedOrSequence reports a password made of one repeated character or
// a straight ascending or descending run such as 123456789012 or abcdefghijkl.
func isRepeatedOrSequence(password string) bool {
	runes := []rune(strings.ToLower(password))
	if len(runes) < 2 {
		return false
	}
	step := runes[1] - runes[0]
	if step != 0 && step != 1 && step != -1 {
		return false
	}
	for i := 1; i < len(runes); i++ {
		if runes[i]-runes[i-1] != step {
			return false
		}
	}
	return true
}

// checkPasswordPolicy refuses passwords that are easy to guess. It adds no
// composition rules (NIST SP 800-63B). The length rule is checked by
// validPassword; identifiers are the username and email of the account.
func checkPasswordPolicy(password string, identifiers ...string) error {
	if isCommonPassword(password) || isRepeatedOrSequence(password) {
		return &domain.WeakPasswordError{Message: errTooCommon}
	}
	lower := strings.ToLower(password)
	for _, id := range identifiers {
		id = strings.ToLower(strings.TrimSpace(id))
		if at := strings.IndexByte(id, '@'); at > 0 {
			id = id[:at]
		}
		if len(id) >= 3 && strings.Contains(lower, id) {
			return &domain.WeakPasswordError{Message: errContainsIdentity}
		}
	}
	return nil
}
