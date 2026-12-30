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
