package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestConfigurationErrorIsLoggedAsJSON(t *testing.T) {
	if os.Getenv("MACHINARCHY_TEST_RUN_MAIN") == "1" {
		os.Args = os.Args[:1]
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfigurationErrorIsLoggedAsJSON$")
	cmd.Env = append(os.Environ(), "MACHINARCHY_TEST_RUN_MAIN=1", "MACHINARCHY_LOG_LEVEL=invalid", "MACHINARCHY_SESSION_TTL=1y", "MACHINARCHY_HOST_PROBE_SLOTS=0")
	out, err := cmd.Output()
	if err == nil {
		t.Fatal("main succeeded with an invalid configuration")
	}
	// One line for each wrong setting.
	for _, setting := range []string{"MACHINARCHY_LOG_LEVEL", "MACHINARCHY_SESSION_TTL", "MACHINARCHY_HOST_PROBE_SLOTS"} {
		if count := strings.Count(string(out), "load configuration: "+setting+" "); count != 1 {
			t.Errorf("%s is named %d times: %q", setting, count, out)
		}
	}
	for text := range strings.Lines(string(out)) {
		var line struct {
			Level string `json:"level"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatalf("not a JSON log line: %v: %q", err, text)
		}
		if line.Level != "ERROR" || line.Error == "" {
			t.Errorf("unexpected log line: %q", text)
		}
	}
}

// check-config ends with an answer and starts nothing: no JSON log, no
// database file.
func TestCheckConfig(t *testing.T) {
	if os.Getenv("MACHINARCHY_TEST_RUN_MAIN") == "1" {
		os.Args = []string{os.Args[0], "check-config"}
		main()
		return
	}
	dir, coverage := t.TempDir(), t.TempDir()
	run := func(cidrs string) (string, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCheckConfig$")
		cmd.Env = []string{
			"MACHINARCHY_TEST_RUN_MAIN=1", "MACHINARCHY_DATABASE_PATH=" + dir + "/server.db",
			"MACHINARCHY_SESSION_SIGNING_KEY=0123456789abcdef0123456789abcdef",
			"MACHINARCHY_ENCRYPTION_SECRET=fedcba9876543210fedcba9876543210",
			"MACHINARCHY_CORS_ALLOWED_ORIGINS=https://m.example.test",
			"MACHINARCHY_SSH_ALLOWED_CIDRS=" + cidrs,
			// Without it, a binary built for coverage adds a warning to the output.
			"GOCOVERDIR=" + coverage,
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("10.0.0.0/8"); err != nil || out != "The settings are valid.\n" {
		t.Errorf("valid settings: %v: %q", err, out)
	}
	if out, err := run("10.0.0.0/99"); err == nil || !strings.HasPrefix(out, "The settings are not valid: MACHINARCHY_SSH_ALLOWED_CIDRS") {
		t.Errorf("wrong settings: %v: %q", err, out)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("check-config wrote %v (%v)", entries, err)
	}
}
