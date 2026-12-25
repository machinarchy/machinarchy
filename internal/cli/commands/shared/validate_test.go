package shared

import (
	"strings"
	"testing"
)

func TestDocumentPlace(t *testing.T) {
	const document = "apiVersion: v1\nitems:\n  - id: a\n    spec:\n      path: x\n  - id: b\n    spec: {state: gone}\n"
	for message, want := range map[string]string{
		`"/items/0/spec/path" invalid_value (item a); "/items/1/spec/state" invalid_value`: "line 5, line 7",
		// A field that is missing: the part of the way that is there.
		`"/items/0/spec/mode" required`:                                "line 4",
		`"/items/9" x; "/items/-1" x; "/items/99999999999999999999" x`: "line 2",
		`"/items/0/spec/path/deeper" x; "/items/0/spec/path" x`:        "line 5",
		`"" invalid_document`:                                          "",
		`no field`:                                                     "",
	} {
		if got := documentPlace(document, message); got != want {
			t.Errorf("place of %s = %q, want %q", message, got, want)
		}
	}
	if got := documentPlace("items: [\n", `"" invalid_document`); !strings.HasPrefix(got, "line ") {
		t.Errorf("place in broken YAML = %q", got)
	}
	if got := documentPlace("", `"/items" x`); got != "" {
		t.Errorf("place in nothing = %q", got)
	}
}
