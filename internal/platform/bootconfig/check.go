package bootconfig

import "errors"

// CheckCommandLine loads the configuration a monolith started with args would
// use and returns what would stop it. It opens no database and no port. The
// error names the setting and never holds a secret.
func CheckCommandLine(args []string) error {
	cfg, err := LoadCommandLine(args)
	if err != nil {
		return err
	}
	// Loading leaves this to the API server, because a Control Manager on its
	// own does not need origins. A monolith does.
	if cfg.Environment == Production && len(cfg.HTTP.CORSAllowedOrigins) == 0 {
		return errors.New("MACHINARCHY_CORS_ALLOWED_ORIGINS is required in production")
	}
	return nil
}
