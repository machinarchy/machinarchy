package bootconfig

// LoadServerCommandLine is LoadCommandLine for a process that serves the API:
// it also requires what only the API needs.
func LoadServerCommandLine(args []string) (Config, error) {
	options, err := parseCommandLine(args)
	if err != nil {
		return Config{}, err
	}
	return loadWithOptions(options, true)
}

// CheckCommandLine loads the configuration a monolith started with args would
// use and returns what would stop it. It opens no database and no port. The
// error names the settings and never holds a secret.
func CheckCommandLine(args []string) error {
	_, err := LoadServerCommandLine(args)
	return err
}
