package account

import (
	"context"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// codeAttempts is how often a sign-in asks for a code before it gives up.
const codeAttempts = 3

// signIn sends the password and, when the server asks for it, a code of the
// authenticator app or a recovery code (ADR-123). Only a person at a terminal
// can give one: there is no flag for it.
func signIn(ctx context.Context, p *ui.Prompter, endpoint api.Endpoint, identifier, password string) (*api.LoginResult, error) {
	result, err := api.Login(ctx, endpoint, identifier, password)
	if errorCode(err) != "second_factor_required" {
		return result, err
	}
	for range codeAttempts {
		code, askErr := p.Line("Code from your authenticator app, or a recovery code", "")
		if errors.Is(askErr, ui.ErrNoInput) {
			return nil, clierr.Detailed(clierr.ExitAuth, errors.New("this account needs a code to sign in, and nobody can be asked for it here"),
				"an owner with a second factor signs in on a terminal; a script uses an API token",
				"machinarchy login SERVER --with-token")
		}
		if askErr != nil {
			return nil, askErr
		}
		result, err = api.LoginWithCode(ctx, endpoint, identifier, password, code)
		switch errorCode(err) {
		case "second_factor_required":
		case "second_factor_invalid":
			if _, err := fmt.Fprintln(p.Out, "That code is wrong or was already used. Wait for the next one."); err != nil {
				return nil, err
			}
		default:
			return result, err
		}
	}

	return nil, err
}

// errorCode is the code of the server's answer, or "".
func errorCode(err error) string {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Fields["code"]
	}

	return ""
}
