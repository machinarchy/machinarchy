package resource_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestParseRevisionDigest(t *testing.T) {
	full := strings.Repeat("0a", 32)
	if got, err := resource.ParseRevisionDigest("sha256:" + full); err != nil || got != full {
		t.Fatalf("full digest = %q, %v", got, err)
	}
	for _, ref := range []string{"", full, "sha256:", "sha256:" + full[:12], "sha256:" + full + "0a",
		"sha256:" + strings.ToUpper(full), "sha256:" + full[:63] + "g", "sha512:" + full} {
		if _, err := resource.ParseRevisionDigest(ref); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%q = %v", ref, err)
		}
	}
}
