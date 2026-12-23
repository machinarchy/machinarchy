package sshclient

import (
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

var (
	passwordQuestion = []sshtest.Question{{Text: "Password:"}}
	codeQuestion     = []sshtest.Question{{Text: "Verification code:"}}
)

// A server with PasswordAuthentication no and KbdInteractiveAuthentication yes
// asks for the password as a question. PAM ends with a request that has none.
func TestPasswordLoginByKeyboardInteractive(t *testing.T) {
	for name, requests := range map[string][][]sshtest.Question{
		"one question":                  {passwordQuestion},
		"then a request with none":      {passwordQuestion, {}},
		"first a request with none too": {{}, passwordQuestion},
	} {
		t.Run(name, func(t *testing.T) {
			server := sshtest.Start(t, sshtest.Options{Password: serverPassword, NoPasswordMethod: true, Interactive: requests})
			if err := TestConnection(timeout(t, 10*time.Second), passwordParams(server)); err != nil {
				t.Fatal(err)
			}
			if server.AuthAttempts() != 1 {
				t.Fatalf("the password was sent %d times", server.AuthAttempts())
			}
		})
	}
}

// A wrong password is sent once, as before, whichever methods the server has.
func TestAWrongPasswordIsSentOnce(t *testing.T) {
	for name, options := range map[string]sshtest.Options{
		"password only":            {},
		"keyboard-interactive too": {Interactive: [][]sshtest.Question{passwordQuestion}},
		"keyboard-interactive":     {NoPasswordMethod: true, Interactive: [][]sshtest.Question{passwordQuestion}},
	} {
		t.Run(name, func(t *testing.T) {
			options.Password = serverPassword
			server := sshtest.Start(t, options)
			params := passwordParams(server)
			params.SecretData = "not-the-password"
			err := TestConnection(timeout(t, 10*time.Second), params)
			if !errors.Is(err, domain.ErrAuthenticationFailed) || errors.Is(err, domain.ErrSSHExtraQuestion) {
				t.Fatalf("error = %v", err)
			}
			if server.AuthAttempts() != 1 {
				t.Fatalf("the password was sent %d times", server.AuthAttempts())
			}
		})
	}
}

// Only a single hidden question is taken for the password one.
func TestOtherQuestionsAreNotAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		requests [][]sshtest.Question
		sent     int
	}{
		"a visible question":        {[][]sshtest.Question{{{Text: "Login:", Echo: true}}}, 0},
		"two questions at once":     {[][]sshtest.Question{{passwordQuestion[0], codeQuestion[0]}}, 0},
		"a code after the password": {[][]sshtest.Question{passwordQuestion, codeQuestion}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			server := sshtest.Start(t, sshtest.Options{Password: serverPassword, NoPasswordMethod: true, Interactive: tc.requests})
			err := TestConnection(timeout(t, 10*time.Second), passwordParams(server))
			if !errors.Is(err, domain.ErrSSHExtraQuestion) || !errors.Is(err, domain.ErrAuthenticationFailed) {
				t.Fatalf("error = %v", err)
			}
			if server.AuthAttempts() != tc.sent {
				t.Fatalf("the password was sent %d times, want %d", server.AuthAttempts(), tc.sent)
			}
		})
	}
}

// A slow login gets the time the caller sets (111.7).
func TestASlowLoginGetsTheSetTime(t *testing.T) {
	previous := handshakeTimeout
	handshakeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { handshakeTimeout = previous })
	server := sshtest.Start(t, sshtest.Options{Password: serverPassword, LoginDelay: 600 * time.Millisecond})
	params := passwordParams(server)
	if err := TestConnection(timeout(t, 10*time.Second), params); !errors.Is(err, domain.ErrConnectionTimeout) {
		t.Fatalf("with the default limit: %v", err)
	}
	params.HandshakeTimeout = 5 * time.Second
	if err := TestConnection(timeout(t, 10*time.Second), params); err != nil {
		t.Fatal(err)
	}
}
