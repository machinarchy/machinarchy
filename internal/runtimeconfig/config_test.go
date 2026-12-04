package runtimeconfig

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNextRetryDelayDoublesAndCaps(t *testing.T) {
	delay := time.Second
	for i := 0; i < 5; i++ {
		delay = nextRetryDelay(delay)
	}
	if want := 30 * time.Second; delay != want {
		t.Fatalf("retry delay=%s, want capped delay %s", delay, want)
	}
	if got := nextRetryDelay(delay); got != delay {
		t.Fatalf("retry delay exceeded cap: got %s after %s", got, delay)
	}
}

func TestSSHAllowedPortsRequireExplicitBoundedUniqueValues(t *testing.T) {
	config := Defaults()
	if err := config.Validate(); err != nil {
		t.Fatalf("default configuration is invalid: %v", err)
	}
	config.SSH.AllowedPorts = []int{22, 2222}
	if err := config.Validate(); err != nil {
		t.Fatalf("valid SSH port allowlist was rejected: %v", err)
	}
	if Classifications()["ssh.allowedPorts"] != HotReloadable {
		t.Fatal("SSH allowed ports must be classified as hot-reloadable")
	}
	for _, ports := range [][]int{{0}, {65536}, {22, 22}} {
		config.SSH.AllowedPorts = ports
		if err := config.Validate(); err == nil {
			t.Errorf("invalid allowed ports %v were accepted", ports)
		}
	}
}

func TestSSHHostCheckSeconds(t *testing.T) {
	c := Defaults()
	if got := c.Reconciliation.SSHHostCheckInterval(); got != 7*24*time.Hour {
		t.Fatalf("default = %v", got)
	}
	for seconds, ok := range map[int]bool{-1: false, 0: true, 299: false, 300: true, 2592000: true, 2592001: false} {
		c.Reconciliation.SSHHostCheckSeconds = seconds
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("sshHostCheckSeconds %d: err = %v", seconds, err)
		}
	}
	// A revision stored before the setting existed keeps its document, and so
	// its checksum, and means the default.
	c.Reconciliation.SSHHostCheckSeconds = 0
	document, err := json.Marshal(c)
	if err != nil || strings.Contains(string(document), "sshHostCheckSeconds") {
		t.Fatalf("unset setting is written: %s, %v", document, err)
	}
	if fields := RestartFields(c, Defaults()); len(fields) != 0 {
		t.Fatalf("unset and default differ: %v", fields)
	}
}
