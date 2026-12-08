package resource_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestSanitizeConfigOutput(t *testing.T) {
	result := func(id string) configv1.ItemResult {
		return configv1.ItemResult{ID: id, Type: configv1.TypeFile, Status: configv1.StatusDrifted,
			Error:   &configv1.ItemError{Class: configv1.ClassIOError, Message: "said s3cret-value"},
			Changes: []configv1.Change{{Property: "content", From: "s3cret-value", To: "x"}, {Property: "mode", From: "0600", To: "0644"}}}
	}
	output, err := json.Marshal(configv1.TaskOutput{Items: []configv1.ItemResult{result("key"), result("motd")}})
	if err != nil {
		t.Fatal(err)
	}
	clean := func(masker *resource.OutputMasker) configv1.TaskOutput {
		t.Helper()
		got, err := resource.SanitizeConfigOutput(output, map[string]bool{"key": true}, masker)
		if err != nil || strings.Contains(string(got), "s3cret-value") {
			t.Fatalf("sanitized = %s, %v", got, err)
		}
		var decoded configv1.TaskOutput
		if err := json.Unmarshal(got, &decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}

	got := clean(resource.NewOutputMasker([][]byte{[]byte("s3cret-value")}))
	key, motd := got.Items[0], got.Items[1]
	if key.Error.Message != "" || key.Changes[0].From != "" || key.Changes[0].To != "" || key.Changes[1].From != "0600" {
		t.Errorf("secret-backed item = %+v %+v", key.Error, key.Changes)
	}
	if motd.Error.Message == "" || motd.Changes[1].To != "0644" {
		t.Errorf("other item = %+v %+v", motd.Error, motd.Changes)
	}

	// A value too long to mask leaves no free text at all.
	long := clean(resource.NewOutputMasker([][]byte{[]byte("s3cret-value"), make([]byte, resource.MaxMaskedFormBytes+1)}))
	if long.Items[1].Error.Message != "" || long.Items[1].Changes[1].From != "" {
		t.Errorf("withheld = %+v", long.Items[1])
	}

	if _, err := resource.SanitizeConfigOutput([]byte("s3cret-value"), nil, resource.NewOutputMasker(nil)); err == nil ||
		strings.Contains(err.Error(), "s3cret-value") {
		t.Errorf("not a result = %v", err)
	}
}
