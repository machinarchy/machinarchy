package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func TestConfigurationErrorIsLoggedAsJSON(t *testing.T) {
	if os.Getenv("MACHINARCHY_TEST_RUN_MAIN") == "1" {
		os.Args = os.Args[:1]
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfigurationErrorIsLoggedAsJSON$")
	cmd.Env = append(os.Environ(), "MACHINARCHY_TEST_RUN_MAIN=1", "MACHINARCHY_LOG_LEVEL=invalid")
	out, err := cmd.Output()
	if err == nil {
		t.Fatal("main succeeded with an invalid configuration")
	}
	var line struct {
		Level string `json:"level"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(out, &line); err != nil {
		t.Fatalf("stdout is not one JSON log line: %v: %q", err, out)
	}
	if line.Level != "ERROR" || line.Error == "" {
		t.Fatalf("unexpected log line: %q", out)
	}
}
