package bootconfig

import (
	"errors"
	"strings"
)

// BootstrapAdminConfig describes the optional first owner account. The account is
// only created when the default workspace has no owner, so leaving the password
// configured after the first start is harmless but unnecessary.
type BootstrapAdminConfig struct {
	Username string
	Email    string
	Password string
}

// DefaultBootstrapAdminUsername is the first owner's name when none is set.
const DefaultBootstrapAdminUsername = "admin"

// WithDefaults fills the unset username.
func (b BootstrapAdminConfig) WithDefaults() BootstrapAdminConfig {
	if b.Username == "" {
		b.Username = DefaultBootstrapAdminUsername
	}
	return b
}

// loadBootstrapAdmin reads MACHINARCHY_BOOTSTRAP_ADMIN_*. Validate checks the
// values.
func loadBootstrapAdmin(get func(string, ...string) string) (BootstrapAdminConfig, error) {
	password, err := secretSetting(get, "MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD")
	if err != nil {
		return BootstrapAdminConfig{}, err
	}
	return BootstrapAdminConfig{
		Username: strings.ToLower(get("MACHINARCHY_BOOTSTRAP_ADMIN_USERNAME", DefaultBootstrapAdminUsername)),
		Email:    strings.ToLower(get("MACHINARCHY_BOOTSTRAP_ADMIN_EMAIL")),
		Password: password,
	}.WithDefaults(), nil
}

// Validate checks the account when a password is configured; without one
// there is nothing to create.
func (b BootstrapAdminConfig) Validate() error {
	if b.Password == "" {
		return nil
	}
	if n := len([]byte(b.Password)); n < 12 || n > 72 {
		return errors.New("MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD must be between 12 and 72 bytes")
	}
	if strings.ContainsAny(b.Username, " \t\r\n") {
		return errors.New("MACHINARCHY_BOOTSTRAP_ADMIN_USERNAME must not contain whitespace")
	}
	return nil
}
