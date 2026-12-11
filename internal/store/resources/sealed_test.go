package resources

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/secrets"
)

// The rewrap finds values by a text prefix; it must match what Seal stores
// even for key IDs that JSON escapes.
func TestKeyPrefixesMatchSealedText(t *testing.T) {
	for _, keyID := range []string{"bootstrap-v1", "a<b>&c", `quo"te`, "100%_x"} {
		provider := &secrets.LocalProvider{KeyID: keyID, Key: make([]byte, 32)}
		cipher, err := NewDataCipher(provider)
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := cipher.Seal(context.Background(), []byte("x"), dataAAD(columnSpec, 1, "op", ""))
		if err != nil {
			t.Fatal(err)
		}
		prefixes, err := keyPrefixes(keyID)
		if err != nil {
			t.Fatal(err)
		}
		matched := false
		for _, prefix := range prefixes {
			matched = matched || strings.HasPrefix(sealed, prefix)
		}
		if !matched {
			t.Errorf("key ID %q: no prefix %q matches %.60s", keyID, prefixes, sealed)
		}
	}
}

// A value that is not in the sealed form is refused, not decrypted.
func TestUnsealedValueRefused(t *testing.T) {
	ctx := context.Background()
	cipher, err := NewDataCipher(&secrets.LocalProvider{KeyID: "v1", Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	aad := dataAAD(columnSpec, 1, "op", "")
	for _, text := range []string{"", "plain text", "bm90IHNlYWxlZCB2YWx1ZSBhdCBhbGw=", `{"k":"local:v1","v":2}`} {
		if plain, err := cipher.Open(ctx, text, aad); !errors.Is(err, ErrUnsealedData) || plain != nil {
			t.Errorf("Open(%q) = %q, %v", text, plain, err)
		}
		if next, changed, err := cipher.Rewrap(ctx, text, aad); !errors.Is(err, ErrUnsealedData) || changed || next != "" {
			t.Errorf("Rewrap(%q) = %q, %v, %v", text, next, changed, err)
		}
	}
}
