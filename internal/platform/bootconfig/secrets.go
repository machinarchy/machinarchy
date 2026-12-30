package bootconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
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
func secretSetting(get getter, name string) (string, error) {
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

// loadSignIn reads the session keys, how long a session lasts and what limits
// a sign-in.
func (c *Config) loadSignIn(get getter) error {
	var wrong Mistakes
	var err error
	c.SessionSigningKey, err = loadSessionKey(get)
	wrong.add(err)
	c.SessionPreviousKeys, err = loadPreviousSessionKeys(get, c.SessionSigningKey)
	wrong.add(err)
	c.SessionTTL, err = durationSetting(get, "MACHINARCHY_SESSION_TTL", 24*time.Hour, 5*time.Minute, 7*24*time.Hour)
	wrong.add(err)
	c.OwnerSecondFactorRequired, err = loadOwnerSecondFactorRequired(get)
	wrong.add(err)
	c.LoginThrottle, err = loadLoginThrottle(get)
	wrong.add(err)
	return wrong.err()
}

// loadLoginThrottle reads MACHINARCHY_LOGIN_*. Its bounds are those of
// LoginThrottlePolicy.Validate, said for each setting.
func loadLoginThrottle(get getter) (domain.LoginThrottlePolicy, error) {
	throttle := domain.DefaultLoginThrottlePolicy()
	var wrong Mistakes
	for _, setting := range []struct {
		name        string
		into        *int
		least, most int
	}{
		{"MACHINARCHY_LOGIN_FREE_FAILURES", &throttle.FreeFailures, 1, 100},
		{"MACHINARCHY_LOGIN_IP_MAX_FAILURES", &throttle.IPMaxFailures, 1, 10000},
		{"MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES", &throttle.AccountMaxFailures, 1, 100000},
	} {
		value, err := numberSetting(get, setting.name, *setting.into, setting.least, setting.most)
		wrong.add(err)
		*setting.into = value
	}
	var err error
	throttle.MaxDelay, err = durationSetting(get, "MACHINARCHY_LOGIN_MAX_BACKOFF", throttle.MaxDelay, throttle.BaseDelay, 24*time.Hour)
	wrong.add(err)
	throttle.Window, err = durationSetting(get, "MACHINARCHY_LOGIN_FAILURE_WINDOW", throttle.Window, time.Minute, domain.MaxLoginFailureWindow)
	wrong.add(err)
	if throttle.AccountMaxFailures < throttle.FreeFailures {
		wrong.add(errors.New("MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES must not be lower than MACHINARCHY_LOGIN_FREE_FAILURES"))
	}
	if len(wrong) == 0 {
		wrong.add(throttle.Validate())
	}
	return throttle, wrong.err()
}

// loadSessionKey reads the key that signs login sessions. Configuration
// loading returns errors to the caller; it must never exit the process or
// silently substitute a predictable signing or encryption secret.
func loadSessionKey(get getter) (string, error) {
	key, err := secretSetting(get, sessionKeySetting)
	if err != nil {
		return "", err
	}
	// Both names with one value are fine, so that a deployment can go back to
	// a release that knows only the old one.
	if old := GetEnv(oldSessionKeySetting); key == "" {
		key = old
	} else if old != "" && old != key {
		return "", fmt.Errorf("%s (or %s_FILE) and its old name %s have different values; keep one", sessionKeySetting, sessionKeySetting, oldSessionKeySetting)
	}
	if key == "" {
		return "", fmt.Errorf("%s or %s_FILE is required (the old name %s still works)", sessionKeySetting, sessionKeySetting, oldSessionKeySetting)
	}
	if !validSessionKey(key) {
		return "", fmt.Errorf("%s (old name %s) must be at least 32 characters with no whitespace", sessionKeySetting, oldSessionKeySetting)
	}
	return key, nil
}

// loadPreviousSessionKeys reads the earlier keys that still verify sessions,
// without the one that signs now.
func loadPreviousSessionKeys(get getter, key string) ([]string, error) {
	list, err := secretSetting(get, previousKeysSetting)
	if err != nil {
		return nil, err
	}
	var previous []string
	for _, entry := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '\n' }) {
		if entry = strings.TrimSpace(entry); entry == "" || entry == key {
			continue
		}
		if !validSessionKey(entry) {
			return nil, errors.New(previousKeysSetting + " entries must be at least 32 characters with no whitespace")
		}
		previous = append(previous, entry)
	}
	return previous, nil
}

func validSessionKey(key string) bool {
	return len(key) >= 32 && !strings.ContainsAny(key, " \t\r\n")
}

// loadEncryption reads the Secret Store's root of trust.
func (c *Config) loadEncryption(get getter) error {
	var wrong Mistakes
	c.KMSProvider = strings.ToLower(strings.TrimSpace(get("MACHINARCHY_KMS_PROVIDER", KMSProviderLocal)))
	if c.KMSProvider != KMSProviderLocal {
		wrong.add(errors.New("MACHINARCHY_KMS_PROVIDER must be " + KMSProviderLocal + ", the built-in provider; others are not available in this build"))
	}
	c.EncryptionKeyID = strings.TrimSpace(get("MACHINARCHY_ENCRYPTION_KEY_ID", "bootstrap-v1"))
	// Stored key IDs are "local:<id>" in a 128-character column, and ":"
	// separates a provider from its key (Phase 16).
	if c.EncryptionKeyID == "" || len(c.EncryptionKeyID) > 128-len("local:") || strings.ContainsAny(c.EncryptionKeyID, " \t\r\n:") {
		wrong.add(errors.New("MACHINARCHY_ENCRYPTION_KEY_ID must be a non-empty identifier of at most 122 characters without whitespace or ':'"))
	}
	var err error
	c.EncryptionSecret, err = loadEncryptionSecret(get)
	wrong.add(err)
	c.EncryptionPreviousKeys, err = loadEncryptionKeyring(get, c.EncryptionKeyID)
	wrong.add(err)
	return wrong.err()
}

func loadEncryptionSecret(get getter) (string, error) {
	secret := GetEnv("MACHINARCHY_ENCRYPTION_SECRET")
	source := "MACHINARCHY_ENCRYPTION_SECRET"
	if keyFile := strings.TrimSpace(get("MACHINARCHY_ENCRYPTION_SECRET_FILE")); keyFile != "" {
		data, err := readSecretFile(keyFile, "MACHINARCHY_ENCRYPTION_SECRET_FILE")
		if err != nil {
			return "", err
		}
		fileKey := strings.TrimSpace(string(data))
		if secret != "" && secret != fileKey {
			return "", errors.New("MACHINARCHY_ENCRYPTION_SECRET and MACHINARCHY_ENCRYPTION_SECRET_FILE have different values; keep one")
		}
		secret = fileKey
		source = "the key in the file named by MACHINARCHY_ENCRYPTION_SECRET_FILE"
	}
	if secret == "" {
		return "", errors.New("MACHINARCHY_ENCRYPTION_SECRET or MACHINARCHY_ENCRYPTION_SECRET_FILE is required and must be managed independently of the JWT signing secret")
	}
	if len([]byte(secret)) < 32 || strings.ContainsAny(secret, " \t\r\n") {
		return "", errors.New(source + " must be at least 32 bytes with no whitespace")
	}
	return secret, nil
}

// loadEncryptionKeyring reads the earlier keys, which still open what they
// closed; keyID is the one in use.
func loadEncryptionKeyring(get getter, keyID string) (map[string]string, error) {
	keys := map[string]string{}
	ringFile := strings.TrimSpace(get("MACHINARCHY_ENCRYPTION_KEYRING_FILE"))
	if ringFile == "" {
		return keys, nil
	}
	raw, err := readSecretFile(ringFile, "MACHINARCHY_ENCRYPTION_KEYRING_FILE")
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &keys) != nil {
		return nil, errors.New("the file named by MACHINARCHY_ENCRYPTION_KEYRING_FILE must contain a JSON object of key identifiers and values")
	}
	for id, key := range keys {
		if id == "" || id == keyID || len(id) > 128 || len([]byte(key)) < 32 || strings.ContainsAny(id+key, " \t\r\n") {
			return nil, errors.New("the file named by MACHINARCHY_ENCRYPTION_KEYRING_FILE has a wrong entry: an identifier has at most 128 characters and is not MACHINARCHY_ENCRYPTION_KEY_ID, a key has at least 32 bytes, and neither has whitespace")
		}
	}
	return keys, nil
}
