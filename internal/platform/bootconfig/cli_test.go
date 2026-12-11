package bootconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBootstrapSourcesPrecedenceAndSecretRejection(t *testing.T) {
	setCommonEnv(t)
	path := filepath.Join(t.TempDir(), "bootstrap.json")
	if err := os.WriteFile(path, []byte(`{"MACHINARCHY_LISTEN_ADDR":":9000","MACHINARCHY_LOG_LEVEL":"warn"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MACHINARCHY_LISTEN_ADDR", ":7000")
	cfg, err := LoadCommandLine([]string{"--config", path, "--listen-addr", ":6000"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":6000" || cfg.LogLevel != "warn" {
		t.Fatalf("precedence result=%+v", cfg)
	}
	if err = os.WriteFile(path, []byte(`{"MACHINARCHY_OPERATOR_TOKEN":"0123456789abcdef0123456789abcdef"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadWithOptions(LoadOptions{FilePath: path}); err == nil {
		t.Fatal("bootstrap file accepted secret material")
	}
}

func TestLogLevelIsPinnedOnlyWhenSet(t *testing.T) {
	setCommonEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogLevelPinned || cfg.LogLevel != "info" {
		t.Fatalf("unset: level=%q pinned=%v", cfg.LogLevel, cfg.LogLevelPinned)
	}
	t.Setenv("MACHINARCHY_LOG_LEVEL", "DEBUG")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if !cfg.LogLevelPinned || cfg.LogLevel != "debug" {
		t.Fatalf("variable: level=%q pinned=%v", cfg.LogLevel, cfg.LogLevelPinned)
	}
	t.Setenv("MACHINARCHY_LOG_LEVEL", "")
	if cfg, err = LoadCommandLine([]string{"--log-level", "info"}); err != nil {
		t.Fatal(err)
	}
	if !cfg.LogLevelPinned || cfg.LogLevel != "info" {
		t.Fatalf("flag: level=%q pinned=%v", cfg.LogLevel, cfg.LogLevelPinned)
	}
}
