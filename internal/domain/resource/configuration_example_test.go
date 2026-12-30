package resource

import (
	"os"
	"strings"
	"testing"
)

// A wrong or missing apiVersion names the right one.
func TestConfigurationRefusalNamesTheAPIVersion(t *testing.T) {
	for _, document := range []string{"apiVersion: v1\nitems: []\n", "items: []\n"} {
		_, err := ParseConfigurationDocument([]byte(document))
		if err == nil || !strings.Contains(err.Error(), "machinarchy.io/config/v1") {
			t.Errorf("%q: %v", document, err)
		}
	}
}

// The example of the user documentation is accepted as it stands.
func TestConfigurationExampleOfTheDocsIsAccepted(t *testing.T) {
	text, err := os.ReadFile("../../../docs/user/examples/configuration.yaml")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseConfigurationDocument(text)
	if err != nil || len(parsed.Document.Items) != 3 {
		t.Fatalf("example: %v", err)
	}
}
