package sshclient

import (
	"errors"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// errPasswordUsed ends a login in which the server, having refused the
// password, asks for it again by another method.
var errPasswordUsed = errors.New("the password was already sent")

// passwordMethods sign in with a password, by the "password" method or, on a
// server that only has keyboard-interactive, as the answer to its one hidden
// question. The password is sent once. No other question is answered.
//
// The state lasts one dial: a connection is tried again only when it ended
// before the host key was accepted, so before anything was sent.
func passwordMethods(password string) []ssh.AuthMethod {
	var sent, answered bool
	return []ssh.AuthMethod{
		ssh.PasswordCallback(func() (string, error) {
			sent = true
			return password, nil
		}),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
			switch {
			case len(questions) == 0:
				return nil, nil
			case sent && !answered:
				return nil, errPasswordUsed
			case sent || len(questions) != 1 || echos[0]:
				return nil, domain.ErrSSHExtraQuestion
			}
			sent, answered = true, true
			return []string{password}, nil
		}),
	}
}
