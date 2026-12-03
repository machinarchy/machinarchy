package hostaccess

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
	"github.com/machinarchy/machinarchy/pkg/sshclient"
)

func masked(secret, text string) string {
	m := newOutputMasker([]byte(secret))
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
	long := newOutputMasker([]byte(strings.Repeat("x", resource.MaxMaskedFormBytes)))
	if !long.Withholds() || maskStream(long, "anything", false) != withheldNotice || maskStream(long, "", false) != "" {
		t.Fatal("a value too long to mask must withhold output")
	}
}

func TestMaskStreamTrimsACutStream(t *testing.T) {
	m := newOutputMasker([]byte("ssh-test-password"))
	text := "ssh-test-password and then ssh-test-passw"
	got := maskStream(m, text+sshclient.TruncationMarker, true)
	want := stars("ssh-test-password") + text[17:len(text)-m.Edge()] + sshclient.TruncationMarker
	if got != want || strings.Contains(got, "ssh-") {
		t.Fatalf("cut stream = %q", got)
	}
	if got := maskStream(m, "ssh"+sshclient.TruncationMarker, true); got != sshclient.TruncationMarker {
		t.Fatalf("stream shorter than the edge = %q", got)
	}
}

func TestSSHConnectorMasksTheCredential(t *testing.T) {
	const secret = "ssh-test-password"
	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	flood := false
	server := sshtest.Start(t, sshtest.Options{Password: secret, ExecStreams: func(_ context.Context, _ string, stdout, stderr io.Writer) int {
		if flood {
			// The capture cap falls inside a copy of the value.
			_, _ = io.WriteString(stdout, strings.Repeat(secret, 40000))
			return 0
		}
		_, _ = io.WriteString(stdout, "out "+secret)
		_, _ = io.WriteString(stderr, "err "+encoded)
		return 3
	}})
	resolver := &testResolver{}
	policy := netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}}
	connector, err := NewSSHConnector(resolver, policy, 1, 10*time.Second, secrets.WorkloadOperationWorker)
	if err != nil {
		t.Fatal(err)
	}
	host, revision := testHostAndRevision(t, server.Addr(), server.Fingerprint)
	ctx := context.Background()

	result, err := connector.Execute(ctx, host, revision, "op", []string{"true"})
	if err != nil || result.ExitCode != 3 || result.Stdout != "out "+stars(secret) || result.Stderr != "err "+stars(encoded) {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	reply, err := connector.CollectFacts(ctx, host, revision, "op")
	if err != nil || reply != "out "+stars(secret) {
		t.Fatalf("CollectFacts() = %q, %v", reply, err)
	}
	flood = true
	result, err = connector.Execute(ctx, host, revision, "op", []string{"true"})
	if err != nil || !result.Truncated || !strings.HasSuffix(result.Stdout, sshclient.TruncationMarker) ||
		strings.Trim(strings.TrimSuffix(result.Stdout, sshclient.TruncationMarker), "*") != "" {
		t.Fatalf("truncated Execute(): %v, truncated %v", err, result.Truncated)
	}

	resolver.err = errors.New("secret unavailable")
	if m, err := connector.OutputMasker(ctx, host, revision, "op"); m != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unresolved OutputMasker() = %v, %v", m, err)
	}
	if result, err := connector.Execute(ctx, host, revision, "op", []string{"true"}); result.Stdout != "" || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unresolved Execute() = %+v, %v", result, err)
	}
}
