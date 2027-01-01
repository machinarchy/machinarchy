package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

// Endpoint is a server the CLI talks to before it has a credential: to check
// that it is a Machinarchy server and to sign in.
type Endpoint struct {
	// URL is the API base URL.
	URL string
	// Timeout bounds each request; zero selects the default.
	Timeout time.Duration
	// CAFile is a PEM file of extra certificate authorities to trust for this
	// server only.
	CAFile string
	// CAOnly: only CAFile counts, not what the computer knows (ADR-136 §5).
	CAOnly bool
	// Authority, when set, is the only authority that counts for this server:
	// neither CAFile nor what the computer knows (ADR-136).
	Authority *Authority
	// SavedAs is the name the server is saved under, empty for a new one. A
	// saved server with a signer that is not known raises an alarm (ADR-136 §5).
	SavedAs string
}

// httpClient builds the client for the endpoint: bounded, never following a
// redirect (a password must not be replayed to another location). It trusts
// Authority alone when there is one, else the CA file, with the system roots
// unless CAOnly is set.
// There is no way to switch certificate verification off.
func (e Endpoint) httpClient() (*http.Client, error) {
	client := &http.Client{
		Timeout:       e.timeout(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	var transport http.RoundTripper
	var err error
	if e.Authority != nil {
		pool := x509.NewCertPool()
		pool.AddCert(e.Authority.certificate)
		transport, err = trusting(pool)
	} else {
		transport, err = transportFor(e.CAFile, e.CAOnly)
	}
	if err != nil {
		return nil, err
	}
	client.Transport = transport

	return client, nil
}

// transportOf is the transport of a target that names authorities.
func transportOf(target profile.Target) (http.RoundTripper, error) {
	if len(target.Authority) == 0 {
		return transportFor(target.CAFile, target.CAOnly)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(target.Authority) {
		return nil, errors.New("the authority of the server holds no certificate")
	}

	return trusting(pool)
}

// transportFor returns a transport that trusts the system roots plus the CA
// file, or nil (the default transport) when there is no file. With only, it
// trusts the file alone, and a file that is missing is an error.
func transportFor(caFile string, only bool) (http.RoundTripper, error) {
	if caFile == "" && !only {
		return nil, nil
	}
	pool, err := trustedPool(caFile, only)
	if err != nil {
		return nil, err
	}

	return trusting(pool)
}

// trustedPool is the authorities that count for a server: the CA file, if any,
// and without only also the system roots.
func trustedPool(caFile string, only bool) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !only {
		if system, err := x509.SystemCertPool(); err == nil && system != nil {
			pool = system
		}
	}
	if caFile == "" && !only {
		return pool, nil
	}

	pem, err := os.ReadFile(caFile) // #nosec G304 -- the CA file the person chose with --ca-file
	if err != nil {
		next := "Check the path, or sign in again with --ca-file."
		if only {
			next = pinnedFileNext
		}

		return nil, clierr.Detailed(clierr.ExitUsage, fmt.Errorf("read the CA file %q: %w", caFile, err), "", next)
	}
	if !pool.AppendCertsFromPEM(pem) {
		next := "Give a PEM file with the certificate of your server's CA."
		if only {
			next = pinnedFileNext
		}

		return nil, clierr.Detailed(clierr.ExitUsage, fmt.Errorf("the CA file %q holds no PEM certificate", caFile), "", next)
	}

	return pool, nil
}

// pinnedFileNext does not name --ca-file, which would end the pin.
const pinnedFileNext = "Sign in again with the fingerprint of the server's authority:\n  machinarchy login SERVER --ca-fingerprint FINGERPRINT"

// clonedTransport is the default transport, with its proxy settings, to change.
func clonedTransport() (*http.Transport, error) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("the default HTTP transport is not an *http.Transport")
	}

	return transport.Clone(), nil
}

// trusting is a transport that accepts certificates that lead to pool.
func trusting(pool *x509.CertPool) (http.RoundTripper, error) {
	cloned, err := clonedTransport()
	if err != nil {
		return nil, err
	}
	cloned.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}

	return cloned, nil
}

// Ping checks that something answers HTTP at the endpoint. Any HTTP answer
// counts: it proves the address is reachable and speaks HTTP, and the sign-in
// that follows proves it is Machinarchy. A certificate problem is reported as
// such.
func Ping(ctx context.Context, e Endpoint) error {
	client, err := e.httpClient()
	if err != nil {
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(e.URL, "/")+"/healthz/ready", nil)
	if err != nil {
		return clierr.Usage(fmt.Errorf("build request: %w", err))
	}
	request.Header.Set("User-Agent", defaultUserAgent())

	response, err := client.Do(request)
	if err != nil {
		return e.connectError(err)
	}
	_ = response.Body.Close()

	return nil
}

// connectError classifies a failure to reach a server, naming certificate
// problems as such so the person is pointed at --ca-file.
func connectError(server string, err error) error {
	var urlErr interface{ Unwrap() error }
	cause := err
	if errors.As(err, &urlErr) && urlErr.Unwrap() != nil {
		cause = urlErr.Unwrap()
	}

	var unknownAuthority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var refused *tls.CertificateVerificationError
	if errors.As(err, &refused) || errors.As(err, &unknownAuthority) || errors.As(err, &invalid) || errors.As(err, &hostname) {
		return clierr.Detailed(clierr.ExitUnavailable,
			&certificateError{message: fmt.Sprintf("the certificate of %s is not trusted (%s)", server, certificateReason(server, err)), cause: err},
			"the server's certificate was not signed by an authority this computer trusts, or does not match its name",
			certificateNext(server, err))
	}

	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return clierr.Detailed(clierr.ExitUnavailable, fmt.Errorf("%s did not answer in time", server), "",
			"Check the address and that the server is running, or raise --request-timeout.")
	}

	return clierr.Detailed(clierr.ExitUnavailable, fmt.Errorf("cannot reach %s: %w", server, cause), "",
		"Check the address and that the server is running.")
}

// certificateNext says how to go on. A fingerprint helps only where the
// authority is the one thing that is not known.
func certificateNext(server string, err error) string {
	file := "  machinarchy login " + server + " --ca-file ca.pem"
	if !UnknownAuthority(server, err) {
		return "If this is your own server, give the CA that signed it:\n" + file
	}

	return "If this is your own server, take the fingerprint of its authority that `machinarchy server init` showed, or look it up on its machine, in the folder of the server:\n" +
		"  " + FingerprintCommand + "\n" +
		"and give it:\n" +
		"  machinarchy login " + server + " --ca-fingerprint FINGERPRINT\n" +
		"or give the certificate of the authority:\n" + file
}

// certificateError keeps why a certificate was refused, for what has to tell the
// faults apart; its message says it in words.
type certificateError struct {
	message string
	cause   error
}

func (e *certificateError) Error() string { return e.message }
func (e *certificateError) Unwrap() error { return e.cause }

func certificateReason(server string, err error) string {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case UnknownAuthority(server, err) || errors.As(err, &unknownAuthority):
		return "certificate signed by unknown authority"
	case errors.As(err, &hostname):
		return "the certificate does not match the address"
	default:
		return "the certificate is not valid"
	}
}

// User is the account a credential belongs to.
type User struct {
	ID       int    `json:"id" yaml:"id"`
	Username string `json:"username" yaml:"username"`
	Email    string `json:"email" yaml:"email"`
	// Role, AuthMethod ("session" or "api_token"), TokenName and ExpiresAt are
	// empty when the server does not report them (an older server).
	Role string `json:"role,omitempty" yaml:"role,omitempty"`
	// EnvironmentRoles are the roles in single environments (ADR-131 §3).
	EnvironmentRoles []EnvironmentRole `json:"environmentRoles,omitempty" yaml:"environmentRoles,omitempty"`
	AuthMethod       string            `json:"authMethod,omitempty" yaml:"authMethod,omitempty"`
	TokenName        string            `json:"tokenName,omitempty" yaml:"tokenName,omitempty"`
	ExpiresAt        *time.Time        `json:"expiresAt,omitempty" yaml:"expiresAt,omitempty"`
	// SecondFactorSetupRequired: the session can only set up a second factor.
	SecondFactorSetupRequired bool `json:"secondFactorSetupRequired,omitempty" yaml:"secondFactorSetupRequired,omitempty"`
}

// EnvironmentRole is a role in one environment.
type EnvironmentRole struct {
	EnvironmentID int    `json:"environmentId" yaml:"environmentId"`
	Environment   string `json:"environment" yaml:"environment"`
	Role          string `json:"role" yaml:"role"`
}

// RoleInWords says the workspace role and where environment roles add to it:
// "reader, and operator in staging". Only an operator role adds anything.
func RoleInWords(role string, environments []EnvironmentRole) string {
	var raised []string
	for _, e := range environments {
		if role == "reader" && e.Role == "operator" {
			raised = append(raised, e.Environment)
		}
	}
	if len(raised) == 0 {
		return role
	}
	where := raised[len(raised)-1]
	if first := raised[:len(raised)-1]; len(first) > 0 {
		where = strings.Join(first, ", ") + " and " + where
	}

	return role + ", and operator in " + where
}

// Label returns the name to show for the user.
func (u User) Label() string {
	if u.Username != "" {
		return u.Username
	}

	return u.Email
}

// LoginResult is what a successful sign-in returns.
type LoginResult struct {
	// Token is the session token. It is a secret.
	Token string
	User  User
	// PreviousSignIn is nil at the first sign-in and from an older server.
	PreviousSignIn *PreviousSignIn
}

// PreviousSignIn is the sign-in before the one just made.
type PreviousSignIn struct {
	At          time.Time `json:"at"`
	Client      string    `json:"client"`
	ClientIP    string    `json:"clientIp"`
	FailedTries int       `json:"failedTries"`
}

// Login exchanges an email address or username and a password for a login
// session (POST /api/auth/login). The password goes only in the request body.
func Login(ctx context.Context, e Endpoint, identifier, password string) (*LoginResult, error) {
	return LoginWithCode(ctx, e, identifier, password, "")
}

// LoginWithCode is Login with a code of the authenticator app or a recovery
// code, for an owner with a second factor.
func LoginWithCode(ctx context.Context, e Endpoint, identifier, password, code string) (*LoginResult, error) {
	client, err := e.httpClient()
	if err != nil {
		return nil, err
	}

	body := map[string]string{"password": password}
	if code != "" {
		body["code"] = code
	}
	if strings.Contains(identifier, "@") {
		body["email"] = identifier
	} else {
		body["username"] = identifier
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	path := "/api/auth/login"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.URL, "/")+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, clierr.Usage(fmt.Errorf("build login request: %w", err))
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", defaultUserAgent())

	response, err := client.Do(request)
	if err != nil {
		return nil, e.connectError(err)
	}
	defer func() { _ = response.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read login response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, newError(response, http.MethodPost, path, data)
	}

	var reply struct {
		Token          string          `json:"token"`
		User           User            `json:"user"`
		PreviousSignIn *PreviousSignIn `json:"previousSignIn"`
	}
	if err := json.Unmarshal(data, &reply); err != nil || reply.Token == "" {
		return nil, clierr.Detailed(clierr.ExitUnavailable,
			errors.New("that address did not answer like a Machinarchy server"), invalidResponseHint, "Check the address.")
	}

	return &LoginResult{Token: reply.Token, User: reply.User, PreviousSignIn: reply.PreviousSignIn}, nil
}

// Session is one login session of the signed-in user.
type Session struct {
	ID        string    `json:"id" yaml:"id"`
	Current   bool      `json:"current" yaml:"current"`
	CreatedAt time.Time `json:"createdAt" yaml:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt" yaml:"expiresAt"`
	ClientIP  string    `json:"clientIp" yaml:"clientIp"`
	UserAgent string    `json:"userAgent" yaml:"userAgent"`
	// Client is UserAgent in words, as "Firefox on macOS"; empty from an older
	// server.
	Client string `json:"client,omitempty" yaml:"client,omitempty"`
}

// AuthClient is the part of the API that identifies the caller and ends
// sessions. HTTPClient implements it; tests fake it.
type AuthClient interface {
	// Me returns the account of the credential (GET /api/v1/me). It accepts a
	// session and an API token alike.
	Me(ctx context.Context) (*User, error)
	// Sessions lists the caller's login sessions (GET /api/v1/sessions). It
	// needs a login session.
	Sessions(ctx context.Context) ([]Session, error)
	// Logout ends the session the request was made with (POST /api/auth/logout).
	Logout(ctx context.Context) error
	// RevokeSession ends one login session of the caller
	// (DELETE /api/v1/sessions/{id}).
	RevokeSession(ctx context.Context, id string) error
	// RevokeSessions ends every login session of the caller
	// (DELETE /api/v1/sessions). API tokens are not affected.
	RevokeSessions(ctx context.Context) error
}

var _ AuthClient = (*HTTPClient)(nil)

// Me returns the account the credential belongs to.
func (c *HTTPClient) Me(ctx context.Context) (*User, error) {
	var user User
	if err := c.get(ctx, "/api/v1/me", &user); err != nil {
		return nil, err
	}

	return &user, nil
}

// Sessions lists the caller's login sessions.
func (c *HTTPClient) Sessions(ctx context.Context) ([]Session, error) {
	var reply struct {
		Items []Session `json:"items"`
	}
	if err := c.get(ctx, "/api/v1/sessions", &reply); err != nil {
		return nil, err
	}

	return reply.Items, nil
}

// Logout ends the session the request was made with.
func (c *HTTPClient) Logout(ctx context.Context) error {
	return c.request(ctx, http.MethodPost, "/api/auth/logout", nil, nil)
}

// RevokeSession ends one login session of the caller.
func (c *HTTPClient) RevokeSession(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(id), nil, nil)
}

// RevokeSessions ends every login session of the caller.
func (c *HTTPClient) RevokeSessions(ctx context.Context) error {
	return c.request(ctx, http.MethodDelete, "/api/v1/sessions", nil, nil)
}

// PasswordChange is what a password change left. The counts are nil when the
// server does not report them (an older server, which also ignores
// revokeTokens).
type PasswordChange struct {
	RevokedTokens *int `json:"revokedTokens,omitempty" yaml:"revokedTokens,omitempty"`
	LiveTokens    *int `json:"liveTokens,omitempty" yaml:"liveTokens,omitempty"`
}

// PasswordClient changes the caller's password. HTTPClient implements it.
type PasswordClient interface {
	// ChangePassword replaces the password and ends every login session of the
	// caller (POST /api/v1/me/password). It needs a login session.
	ChangePassword(ctx context.Context, current, replacement string, revokeTokens bool) (*PasswordChange, error)
}

var _ PasswordClient = (*HTTPClient)(nil)

// ChangePassword sends both passwords only in the request body.
func (c *HTTPClient) ChangePassword(ctx context.Context, current, replacement string, revokeTokens bool) (*PasswordChange, error) {
	body := map[string]any{"currentPassword": current, "newPassword": replacement}
	if revokeTokens {
		body["revokeTokens"] = true
	}
	var change PasswordChange
	if err := c.request(ctx, http.MethodPost, "/api/v1/me/password", body, &change); err != nil {
		return nil, err
	}

	return &change, nil
}

// Accepted is the account an invitation created.
type Accepted struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email,omitempty"`
	Role     string `json:"role"`
}

// AcceptInvitation redeems an invitation token (POST /api/auth/invitations/accept)
// and creates the account. The token and the password go only in the request
// body; no credential exists yet, so it works on an Endpoint.
func AcceptInvitation(ctx context.Context, e Endpoint, token, username, password string) (*Accepted, error) {
	client, err := e.httpClient()
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(map[string]string{"token": token, "username": username, "password": password})
	if err != nil {
		return nil, err
	}

	path := "/api/auth/invitations/accept"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.URL, "/")+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, clierr.Usage(fmt.Errorf("build invitation request: %w", err))
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", defaultUserAgent())

	response, err := client.Do(request)
	if err != nil {
		return nil, e.connectError(err)
	}
	defer func() { _ = response.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read invitation response: %w", err)
	}
	if response.StatusCode != http.StatusCreated {
		return nil, newError(response, http.MethodPost, path, data)
	}

	var accepted Accepted
	if err := json.Unmarshal(data, &accepted); err != nil || accepted.Username == "" {
		return nil, clierr.Detailed(clierr.ExitUnavailable,
			errors.New("that address did not answer like a Machinarchy server"), invalidResponseHint, "Check the address.")
	}

	return &accepted, nil
}
