package bootconfig

import (
	"errors"
	"strings"
)

// loadOwnerSecondFactorRequired reads MACHINARCHY_OWNER_SECOND_FACTOR (ADR-123
// §3): "optional", the default, or "required".
func loadOwnerSecondFactorRequired(get func(string, ...string) string) (bool, error) {
	switch strings.TrimSpace(get("MACHINARCHY_OWNER_SECOND_FACTOR")) {
	case "", "optional":
		return false, nil
	case "required":
		return true, nil
	}
	return false, errors.New("MACHINARCHY_OWNER_SECOND_FACTOR must be 'optional' or 'required'")
}
