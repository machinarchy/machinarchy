package bootconfig

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// getter returns a setting, or the fallback when it is not set.
type getter func(key string, fallback ...string) string

// GetEnv retrieves the value of the environment variable named by the key. If the variable is present in the environment, its value is returned. Otherwise, it returns the provided default value if specified, or an empty string if no default is given.
func GetEnv(key string, defaultVal ...string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	if len(defaultVal) > 0 {
		return defaultVal[0]
	}
	return ""
}

// writtenLike shows how a duration is written.
const writtenLike = "written like 90s, 30m or 24h"

// boolSetting reads a setting that is true or false.
func boolSetting(get getter, key string, fallback bool) (bool, error) {
	value, err := strconv.ParseBool(get(key, strconv.FormatBool(fallback)))
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", key)
	}
	return value, nil
}

// numberSetting reads a whole number from least to most. A wrong one gives the
// fallback, so that nothing else finds fault with it.
func numberSetting(get getter, key string, fallback, least, most int) (int, error) {
	value, err := strconv.Atoi(get(key, strconv.Itoa(fallback)))
	if err != nil || value < least || value > most {
		return fallback, fmt.Errorf("%s must be a whole number from %d to %d", key, least, most)
	}
	return value, nil
}

// parseAtLeast parses a whole number that has only a lower bound.
func parseAtLeast(raw, key string, least int) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil || value < least {
		return 0, fmt.Errorf("%s must be a whole number, %d or more", key, least)
	}
	return value, nil
}

// durationSetting reads a duration from least to most. A wrong one gives the
// fallback, as in numberSetting.
func durationSetting(get getter, key string, fallback, least, most time.Duration) (time.Duration, error) {
	value, err := time.ParseDuration(get(key, fallback.String()))
	if err != nil || value < least || value > most {
		return fallback, fmt.Errorf("%s must be a duration from %s to %s, %s", key, shortDuration(least), shortDuration(most), writtenLike)
	}
	return value, nil
}

// parseDurationBounds parses a duration that has only a lower bound: above 0,
// or 0 itself when allowZero is set.
func parseDurationBounds(raw, key string, allowZero bool) (time.Duration, error) {
	value, err := time.ParseDuration(raw)
	if err != nil || value < 0 || (value == 0 && !allowZero) {
		if allowZero {
			return 0, fmt.Errorf("%s must be 0 or a duration, %s", key, writtenLike)
		}
		return 0, fmt.Errorf("%s must be a duration above 0, %s", key, writtenLike)
	}
	return value, nil
}

// parsePeriod parses a duration that is at least least. The text 0 has a
// meaning of its own, which zero says; the caller handles it before.
func parsePeriod(raw, key string, least time.Duration, zero string) (time.Duration, error) {
	value, err := time.ParseDuration(raw)
	if err != nil || value < least {
		return 0, fmt.Errorf("%s must be a duration of at least %s, %s (0 %s)", key, shortDuration(least), writtenLike, zero)
	}
	return value, nil
}

// shortDuration writes 24h for 24h0m0s.
func shortDuration(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

func readSecretFile(path, setting string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must be a regular file with permissions 0600 or stricter", setting)
	}
	// #nosec G304 -- the path is operator configuration, checked above.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("unable to read the file named by %s", setting)
	}
	return data, nil
}
