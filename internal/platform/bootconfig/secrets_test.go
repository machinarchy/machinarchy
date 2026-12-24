package bootconfig

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	testSessionKey  = "file-session-key-0123456789abcdef0123"
	testPreviousKey = "file-previous-key-0123456789abcdef012"
	testDatabaseURL = "postgres://app:file-db-password@db.example.test/app?sslmode=disable"
	testAdminSecret = "file admin passphrase"
)

func writeSecret(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// fileSecrets are the settings that take a value or a file, not both.
var fileSecrets = []struct {
	name, value string
	read        func(Config) string
}{
	{"MACHINARCHY_SESSION_SIGNING_KEY", testSessionKey, func(c Config) string { return c.SessionSigningKey }},
	{"MACHINARCHY_SESSION_PREVIOUS_KEYS", testPreviousKey, func(c Config) string { return strings.Join(c.SessionPreviousKeys, ",") }},
	{"MACHINARCHY_DATABASE_URL", testDatabaseURL, func(c Config) string { return c.Database.URL }},
	{"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD", testAdminSecret, func(c Config) string { return c.BootstrapAdmin.Password }},
}

func setSecretEnv(t *testing.T, name string) {
	t.Helper()
	setCommonEnv(t)
	if name == "MACHINARCHY_SESSION_SIGNING_KEY" {
		t.Setenv("MACHINARCHY_OPERATOR_TOKEN", "")
	}
	if name == "MACHINARCHY_DATABASE_URL" {
		t.Setenv("MACHINARCHY_DATABASE_ENGINE", "postgres")
	}
}

// refused checks that a start fails, names the settings and shows no secret.
func refused(t *testing.T, secret string, names ...string) {
	t.Helper()
	_, err := Load()
	if err == nil {
		t.Fatal("the configuration was accepted")
	}
	for _, name := range names {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
	if secret != "" && strings.Contains(err.Error(), secret) {
		t.Errorf("the error shows the secret")
	}
}

func TestSecretsComeFromFiles(t *testing.T) {
	for _, s := range fileSecrets {
		t.Run(s.name, func(t *testing.T) {
			setSecretEnv(t, s.name)
			t.Setenv(s.name+"_FILE", writeSecret(t, s.value+"\n", 0o600))
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if got := s.read(cfg); got != s.value {
				t.Errorf("read %q, want %q", got, s.value)
			}
		})
	}
}

func TestSecretValueAndFileTogetherAreRefused(t *testing.T) {
	for _, s := range fileSecrets {
		t.Run(s.name, func(t *testing.T) {
			setSecretEnv(t, s.name)
			t.Setenv(s.name, s.value)
			// Also when both say the same: one of them would go stale unseen.
			t.Setenv(s.name+"_FILE", writeSecret(t, s.value, 0o600))
			refused(t, s.value, s.name+" ", s.name+"_FILE")
		})
	}
}

func TestSecretFileRules(t *testing.T) {
	for _, s := range fileSecrets {
		t.Run(s.name, func(t *testing.T) {
			setSecretEnv(t, s.name)
			setting := s.name + "_FILE"

			t.Setenv(setting, writeSecret(t, s.value, 0o640))
			refused(t, s.value, setting)

			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(writeSecret(t, s.value, 0o600), link); err != nil {
				t.Fatal(err)
			}
			t.Setenv(setting, link)
			refused(t, s.value, setting)

			t.Setenv(setting, t.TempDir())
			refused(t, "", setting)
			t.Setenv(setting, filepath.Join(t.TempDir(), "missing"))
			refused(t, "", setting)
			t.Setenv(setting, writeSecret(t, " \n", 0o600))
			refused(t, "", setting)
		})
	}
}

func TestInvalidSecretFromFileIsNotShown(t *testing.T) {
	for name, bad := range map[string]string{
		"MACHINARCHY_SESSION_SIGNING_KEY":      "too-short-key",
		"MACHINARCHY_SESSION_PREVIOUS_KEYS":    "too-short-key",
		"MACHINARCHY_DATABASE_URL":             "mysql://app:hidden-password@db/app",
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD": "too-short",
	} {
		t.Run(name, func(t *testing.T) {
			setSecretEnv(t, name)
			t.Setenv(name+"_FILE", writeSecret(t, bad, 0o600))
			refused(t, bad, name)
		})
	}
}

func TestPreviousKeysFileTakesOnePerLine(t *testing.T) {
	setCommonEnv(t)
	t.Setenv("MACHINARCHY_SESSION_PREVIOUS_KEYS_FILE", writeSecret(t, testPreviousKey+"\n"+testSessionKey+","+testPreviousKey+"2\n", 0o600))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{testPreviousKey, testSessionKey, testPreviousKey + "2"}; !slices.Equal(cfg.SessionPreviousKeys, want) {
		t.Errorf("previous keys = %q", cfg.SessionPreviousKeys)
	}
}

func TestSessionSigningKeyNames(t *testing.T) {
	const old = "0123456789abcdef0123456789abcdef" // set by setCommonEnv as MACHINARCHY_OPERATOR_TOKEN

	t.Run("the old name still works", func(t *testing.T) {
		setCommonEnv(t)
		if cfg, err := Load(); err != nil || cfg.SessionSigningKey != old {
			t.Fatalf("key = %q, %v", cfg.SessionSigningKey, err)
		}
	})
	t.Run("the new name works", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_OPERATOR_TOKEN", "")
		t.Setenv("MACHINARCHY_SESSION_SIGNING_KEY", testSessionKey)
		if cfg, err := Load(); err != nil || cfg.SessionSigningKey != testSessionKey {
			t.Fatalf("key = %q, %v", cfg.SessionSigningKey, err)
		}
	})
	t.Run("both names with one value work", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SESSION_SIGNING_KEY", old)
		if _, err := Load(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("both names with two values are refused", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SESSION_SIGNING_KEY", testSessionKey)
		refused(t, testSessionKey, "MACHINARCHY_SESSION_SIGNING_KEY", "MACHINARCHY_OPERATOR_TOKEN")
	})
	t.Run("the old name and a file with another value are refused", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SESSION_SIGNING_KEY_FILE", writeSecret(t, testSessionKey, 0o600))
		refused(t, testSessionKey, "MACHINARCHY_SESSION_SIGNING_KEY_FILE", "MACHINARCHY_OPERATOR_TOKEN")
	})
	t.Run("none is refused", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_OPERATOR_TOKEN", "")
		refused(t, "", "MACHINARCHY_SESSION_SIGNING_KEY", "_FILE")
	})
}

func TestBootstrapFileTakesSecretPathsNotSecrets(t *testing.T) {
	load := func(t *testing.T, key, value string) (Config, error) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "bootstrap.json")
		if err := os.WriteFile(path, []byte(`{"`+key+`":"`+value+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadCommandLine([]string{"--config", path})
	}
	for _, name := range []string{"MACHINARCHY_SESSION_SIGNING_KEY", "MACHINARCHY_SESSION_PREVIOUS_KEYS", "MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD"} {
		setSecretEnv(t, name)
		if _, err := load(t, name, testSessionKey); err == nil || strings.Contains(err.Error(), testSessionKey) {
			t.Errorf("%s in the bootstrap file: %v", name, err)
		}
	}
	for _, s := range fileSecrets {
		setSecretEnv(t, s.name)
		cfg, err := load(t, s.name+"_FILE", writeSecret(t, s.value, 0o600))
		if err != nil || s.read(cfg) != s.value {
			t.Errorf("%s_FILE in the bootstrap file: %v", s.name, err)
		}
	}
}

func TestSecretFileFlags(t *testing.T) {
	for flag, s := range map[string]int{
		"--session-signing-key-file":      0,
		"--session-previous-keys-file":    1,
		"--database-url-file":             2,
		"--bootstrap-admin-password-file": 3,
	} {
		secret := fileSecrets[s]
		setSecretEnv(t, secret.name)
		cfg, err := LoadCommandLine([]string{flag, writeSecret(t, secret.value, 0o600)})
		if err != nil || secret.read(cfg) != secret.value {
			t.Errorf("%s: %v", flag, err)
		}
	}
}
