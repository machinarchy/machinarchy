package resource

import (
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

func TestNewEnrollmentToken(t *testing.T) {
	now := time.Now()
	secret, token, err := NewEnrollmentToken(" Web-01.Example. ", 0, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case !strings.HasPrefix(secret, "mae_") || len(secret) < agentv1.MinEnrollmentToken:
		t.Fatalf("secret %q", secret)
	case token.Hash != HashEnrollmentToken(secret) || strings.Contains(token.Hash, secret):
		t.Fatal("only the hash may be stored")
	case token.Hostname != "web-01.example" || token.CreatedBy != 7:
		t.Fatalf("token = %+v", token)
	case !token.ExpiresAt.Equal(now.UTC().Add(DefaultEnrollmentTokenTTL)):
		t.Fatalf("expiry %v, want the 1h default", token.ExpiresAt)
	}
	other, _, _ := NewEnrollmentToken("", time.Hour, 7, now)
	if other == secret {
		t.Fatal("two tokens are equal")
	}
	for name, call := range map[string]func() error{
		"too short":    func() error { _, _, err := NewEnrollmentToken("", 10*time.Second, 7, now); return err },
		"too long":     func() error { _, _, err := NewEnrollmentToken("", 48*time.Hour, 7, now); return err },
		"bad hostname": func() error { _, _, err := NewEnrollmentToken("web_01", time.Hour, 7, now); return err },
		"label too long": func() error {
			_, _, err := NewEnrollmentToken(strings.Repeat("a", 64)+".example", time.Hour, 7, now)
			return err
		},
		"no issuer": func() error { _, _, err := NewEnrollmentToken("", time.Hour, 0, now); return err },
	} {
		if call() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
