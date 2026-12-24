package bootconfig

import (
	"errors"
	"fmt"
	"strings"
)

// Settings of the key that signs login sessions. The old name still works.
const (
	sessionKeySetting    = "MACHINARCHY_SESSION_SIGNING_KEY"
	oldSessionKeySetting = "MACHINARCHY_OPERATOR_TOKEN"
	previousKeysSetting  = "MACHINARCHY_SESSION_PREVIOUS_KEYS"
)

// secretSetting reads a secret from the setting name or from the file that
// name_FILE points to, under the rules of readSecretFile. Both together are
// refused, even when they agree: one would go stale unseen. Errors name the
// settings and never show a value.
func secretSetting(get func(string, ...string) string, name string) (string, error) {
	value, setting := get(name), name+"_FILE"
	path := strings.TrimSpace(get(setting))
	if path == "" {
		return value, nil
	}
	if value != "" {
		return "", fmt.Errorf("%s and %s are both set; keep one", name, setting)
	}
	data, err := readSecretFile(path, setting)
	if err != nil {
		return "", err
	}
	if value = strings.TrimSpace(string(data)); value == "" {
		return "", fmt.Errorf("the file named by %s is empty", setting)
	}
	return value, nil
}

// loadSessionKeys reads the key that signs login sessions and the earlier
// keys that still verify them.
func loadSessionKeys(get func(string, ...string) string) (key string, previous []string, err error) {
	if key, err = secretSetting(get, sessionKeySetting); err != nil {
		return "", nil, err
	}
	// Both names with one value are fine, so that a deployment can go back to
	// a release that knows only the old one.
	if old := GetEnv(oldSessionKeySetting); key == "" {
		key = old
	} else if old != "" && old != key {
		return "", nil, fmt.Errorf("%s (or %s_FILE) and its old name %s have different values; keep one", sessionKeySetting, sessionKeySetting, oldSessionKeySetting)
	}
	if key == "" {
		return "", nil, fmt.Errorf("%s or %s_FILE is required (the old name %s still works)", sessionKeySetting, sessionKeySetting, oldSessionKeySetting)
	}
	if !validSessionKey(key) {
		return "", nil, fmt.Errorf("%s (old name %s) must be at least 32 characters with no whitespace", sessionKeySetting, oldSessionKeySetting)
	}
	list, err := secretSetting(get, previousKeysSetting)
	if err != nil {
		return "", nil, err
	}
	for _, entry := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '\n' }) {
		if entry = strings.TrimSpace(entry); entry == "" || entry == key {
			continue
		}
		if !validSessionKey(entry) {
			return "", nil, errors.New(previousKeysSetting + " entries must be at least 32 characters with no whitespace")
		}
		previous = append(previous, entry)
	}
	return key, previous, nil
}

func validSessionKey(key string) bool {
	return len(key) >= 32 && !strings.ContainsAny(key, " \t\r\n")
}
