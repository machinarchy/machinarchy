package hostaccess

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

func masked(secret, text string) string {
	m := resource.NewValuesMasker([][]byte{[]byte(secret)})
	defer m.Wipe()
	data := []byte(text)
	m.Mask(data)
	return string(data)
}

func stars(s string) string { return strings.Repeat("*", len(s)) }

func TestOutputMaskerForms(t *testing.T) {
	// A fake key: only its shape matters.
	body := []string{"QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo", "YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXo", "c2hvcnQ="}
	key := "-----BEGIN TEST KEY-----\r\n" + strings.Join(body, "\r\n") + "\r\n-----END TEST KEY-----\r\n"
	for _, secret := range []string{"pass-word?>~", key} {
		for _, form := range []string{secret,
			base64.StdEncoding.EncodeToString([]byte(secret)), base64.RawStdEncoding.EncodeToString([]byte(secret)),
			base64.URLEncoding.EncodeToString([]byte(secret)), base64.RawURLEncoding.EncodeToString([]byte(secret))} {
			if got := masked(secret, "<"+form+">"); got != "<"+stars(form)+">" {
				t.Fatalf("form %q masked as %q", form, got)
			}
		}
	}
	for _, line := range body[:2] {
		if got := masked(key, line+"\n"); got != stars(line)+"\n" {
			t.Fatalf("key line masked as %q", got)
		}
	}
	for _, left := range []string{"-----BEGIN TEST KEY-----", "-----END TEST KEY-----", body[2]} {
		if got := masked(key, left); got != left {
			t.Fatalf("%q masked as %q", left, got)
		}
	}
	if got := masked("abcde", "abcde"); got != "abcde" {
		t.Fatalf("short value masked: %q", got)
	}
	long := resource.NewValuesMasker([][]byte{[]byte(strings.Repeat("x", resource.MaxMaskedFormBytes))})
	if !long.Withholds() {
		t.Fatal("a value too long to mask must withhold output")
	}
}

func TestSSHConnectorMaskerFollowsTheCredential(t *testing.T) {
	resolver := &testResolver{}
	connector, err := NewSSHConnector(resolver, netpolicy.Default(), 1, time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	host, revision := testHostAndRevision(t, "192.0.2.1:22", "SHA256:x")
	ctx := context.Background()
	m, err := connector.OutputMasker(ctx, host, revision, "op")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("out ssh-test-password")
	m.Mask(data)
	if string(data) != "out "+stars("ssh-test-password") {
		t.Fatalf("masked = %q", data)
	}
	resolver.err = errors.New("secret unavailable")
	if m, err := connector.OutputMasker(ctx, host, revision, "op"); m != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unresolved OutputMasker() = %v, %v", m, err)
	}
	if output, err := connector.RunExecutor(ctx, host, revision, "op", "fixed", nil); output != "" || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unresolved RunExecutor() = %q, %v", output, err)
	}
}
