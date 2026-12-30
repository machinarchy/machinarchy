package commands_test

import (
	"strings"
	"testing"
	"time"
)

// After a sign-in the CLI says when and from where it was the time before, on
// stderr, and warns when tries have failed since.
func TestLoginTellsThePreviousSignIn(t *testing.T) {
	when := time.Date(2026, 12, 30, 18, 4, 0, 0, time.UTC)
	at := `{"at":"` + when.Format(time.RFC3339) + `",`
	shown := when.Local().Format("2006-01-02 15:04")

	cases := []struct {
		name, previous string
		args           []string
		want, wantNot  []string
	}{
		{name: "the first sign-in, and an older server", wantNot: []string{"last", "failed"}},
		{name: "none failed", previous: at + `"client":"Firefox on macOS","clientIp":"203.0.113.7","failedTries":0}`,
			want:    []string{"You last signed in on " + shown + " with Firefox on macOS from 203.0.113.7.", "machinarchy password"},
			wantNot: []string{"failed"}},
		{name: "one failed", previous: at + `"client":"CLI on Linux","clientIp":"203.0.113.7","failedTries":1}`,
			want: []string{"1 try to sign in to your account has failed since your last sign-in", "machinarchy password"}},
		{name: "more failed, also with -q", args: []string{"-q"}, previous: at + `"client":"CLI on Linux","clientIp":"203.0.113.7","failedTries":12}`,
			want: []string{"12 tries to sign in to your account have failed since your last sign-in", "with CLI on Linux from 203.0.113.7", "machinarchy password"}},
		{name: "-q says only what is wrong", args: []string{"-q"}, previous: at + `"client":"CLI on Linux","failedTries":0}`,
			wantNot: []string{"last"}},
		{name: "no address", previous: at + `"client":"CLI on Linux","failedTries":0}`,
			want: []string{"with CLI on Linux.\n"}, wantNot: []string{" from "}},
		{name: "no time", previous: `{"client":"CLI on Linux","failedTries":3}`, wantNot: []string{"last", "0001"}},
		{name: "a server that sends control characters", previous: at + `"client":"CLI\u001b[2J\nSigned in","clientIp":"1\r2","failedTries":0}`,
			want: []string{"You last signed in"}, wantNot: []string{"\x1b", "\r", "\nSigned in"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newAuthServer(t, false)
			server.previousSignIn = tc.previous
			got := runAuth(t, authRun{stdin: testPassword + "\n"}, append([]string{"login", server.URL, "--email", testEmail, "--password-stdin"}, tc.args...)...)
			if got.code != 0 || strings.Contains(got.stdout, "last signed in") {
				t.Fatalf("result = %+v; the line belongs on stderr", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr = %q, want %q", got.stderr, want)
				}
			}
			for _, not := range tc.wantNot {
				if strings.Contains(got.stderr, not) {
					t.Errorf("stderr = %q, want no %q", got.stderr, not)
				}
			}
		})
	}
}
