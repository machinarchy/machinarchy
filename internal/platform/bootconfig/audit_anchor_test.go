package bootconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAuditAnchor(t *testing.T) {
	t.Run("off by default", func(t *testing.T) {
		setCommonEnv(t)
		cfg, err := Load()
		if err != nil || cfg.AuditAnchor.Enabled() || cfg.AuditAnchor.Sink != AuditAnchorOff {
			t.Fatalf("anchor = %+v, %v", cfg.AuditAnchor, err)
		}
	})
	t.Run("file sink", func(t *testing.T) {
		setCommonEnv(t)
		path := filepath.Join(t.TempDir(), "anchors.jsonl")
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_SINK", "file")
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_FILE", path)
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_INTERVAL", "90s")
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_REQUIRED", "true")
		cfg, err := Load()
		a := cfg.AuditAnchor
		if err != nil || !a.Enabled() || a.File != path || a.Interval != 90*time.Second || !a.Required {
			t.Fatalf("anchor = %+v, %v", a, err)
		}
	})
	t.Run("http sink reads the token from a private file", func(t *testing.T) {
		setCommonEnv(t)
		tokenFile := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(tokenFile, []byte("tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_SINK", "http")
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_URL", "https://worm.example.test/anchor")
		t.Setenv("MACHINARCHY_AUDIT_ANCHOR_TOKEN_FILE", tokenFile)
		cfg, err := Load()
		if err != nil || cfg.AuditAnchor.Token != "tok" || cfg.AuditAnchor.Interval != DefaultAuditAnchorInterval {
			t.Fatalf("anchor = %+v, %v", cfg.AuditAnchor, err)
		}
	})
	refused := map[string]map[string]string{
		"unknown sink":         {"MACHINARCHY_AUDIT_ANCHOR_SINK": "s3"},
		"file without a path":  {"MACHINARCHY_AUDIT_ANCHOR_SINK": "file"},
		"relative file":        {"MACHINARCHY_AUDIT_ANCHOR_SINK": "file", "MACHINARCHY_AUDIT_ANCHOR_FILE": "anchors.jsonl"},
		"http without a url":   {"MACHINARCHY_AUDIT_ANCHOR_SINK": "http"},
		"url with credentials": {"MACHINARCHY_AUDIT_ANCHOR_SINK": "http", "MACHINARCHY_AUDIT_ANCHOR_URL": "https://u:p@worm.example.test/"},
		"plain http in prod":   {"MACHINARCHY_AUDIT_ANCHOR_SINK": "http", "MACHINARCHY_AUDIT_ANCHOR_URL": "http://worm.example.test/", "MACHINARCHY_ENVIRONMENT": "production"},
		"interval too short":   {"MACHINARCHY_AUDIT_ANCHOR_SINK": "file", "MACHINARCHY_AUDIT_ANCHOR_FILE": "/var/log/a", "MACHINARCHY_AUDIT_ANCHOR_INTERVAL": "1s"},
		"required while off":   {"MACHINARCHY_AUDIT_ANCHOR_REQUIRED": "true"},
		"bad interval":         {"MACHINARCHY_AUDIT_ANCHOR_SINK": "file", "MACHINARCHY_AUDIT_ANCHOR_FILE": "/var/log/a", "MACHINARCHY_AUDIT_ANCHOR_INTERVAL": "soon"},
	}
	for name, env := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			setCommonEnv(t)
			for k, v := range env {
				t.Setenv(k, v)
			}
			if _, err := loadAuditAnchorForTest(); err == nil || !strings.Contains(err.Error(), "MACHINARCHY_AUDIT_ANCHOR") {
				t.Fatalf("error = %v, want one naming the setting", err)
			}
		})
	}
}

// loadAuditAnchorForTest loads only this section, so a production-only rule
// elsewhere cannot mask or cause the failure under test.
func loadAuditAnchorForTest() (AuditAnchorConfig, error) {
	environment := Environment(strings.ToLower(os.Getenv("MACHINARCHY_ENVIRONMENT")))
	cfg, err := loadAuditAnchor(func(key string, def ...string) string { return GetEnv(key, def...) })
	if err != nil {
		return AuditAnchorConfig{}, err
	}
	cfg = cfg.WithDefaults()
	return cfg, cfg.Validate(environment)
}

func TestAuditAnchorConfigValidate(t *testing.T) {
	valid := map[string]AuditAnchorConfig{
		"off":         {Sink: AuditAnchorOff},
		"file":        {Sink: AuditAnchorFile, File: "/var/log/a", Interval: time.Minute},
		"https":       {Sink: AuditAnchorHTTP, URL: "https://anchor.example/a", Interval: time.Minute},
		"http in dev": {Sink: AuditAnchorHTTP, URL: "http://127.0.0.1:9/a", Interval: time.Minute},
	}
	for name, cfg := range valid {
		if err := cfg.Validate(Development); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	invalid := map[string]AuditAnchorConfig{
		"required while off": {Sink: AuditAnchorOff, Required: true},
		"relative file":      {Sink: AuditAnchorFile, File: "a.log", Interval: time.Minute},
		"url credentials":    {Sink: AuditAnchorHTTP, URL: "https://u:p@anchor.example/a", Interval: time.Minute},
		"short interval":     {Sink: AuditAnchorFile, File: "/var/log/a", Interval: time.Second},
		"unknown sink":       {Sink: "s3"},
	}
	for name, cfg := range invalid {
		if err := cfg.Validate(Development); err == nil || !strings.Contains(err.Error(), "MACHINARCHY_AUDIT_ANCHOR") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if err := (AuditAnchorConfig{Sink: AuditAnchorHTTP, URL: "http://anchor.example/a", Interval: time.Minute}).Validate(Production); err == nil {
		t.Error("plain http outside development was accepted")
	}
	if got := (AuditAnchorConfig{Sink: AuditAnchorFile}).WithDefaults().Interval; got != DefaultAuditAnchorInterval {
		t.Errorf("default interval = %v", got)
	}
}
