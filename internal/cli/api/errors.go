package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const (
	maxErrorBodyBytes = 64 << 10
	maxMessageRunes   = 1000
	maxErrorFields    = 16
	maxRetryAfter     = 24 * time.Hour
)

// Error is a non-2xx response from the Machinarchy API. It carries the HTTP
// status so the CLI can pick an exit code and a remediation hint without
// parsing message text.
type Error struct {
	// Status is the HTTP status code.
	Status int
	// Message is the server's explanation, sanitised for terminal output.
	Message string
	// RequestID is the server's request correlation ID, when it sent one.
	RequestID string
	// RetryAfter is the server's requested pause for 429/503 responses.
	RetryAfter time.Duration
	// Location is the redirect target for 3xx responses.
	Location string
	// Fields holds the top-level string fields of the JSON error body, for
	// callers that need structured details such as a host-key fingerprint.
	Fields map[string]string
	// Body is the error body as it came, at most 64 KiB of it, for a caller that
	// reads a list in it. Clean what is shown of it.
	Body []byte
	// Method and Path identify the failed request. Query strings are omitted.
	Method string
	Path   string
}

// Error returns a one-line description. It never includes the credential.
func (e *Error) Error() string {
	message := fmt.Sprintf("API returned HTTP %d: %s", e.Status, e.Message)
	if e.RequestID != "" {
		message += " (request ID " + e.RequestID + ")"
	}

	return message
}

// Forbidden reports that the caller is known and may not do this.
func (e *Error) Forbidden() bool { return e.Status == http.StatusForbidden }

// AboutCode reports that the server wants a fresh code or refused the one sent:
// the person may make the change, but not like this.
func (e *Error) AboutCode() bool {
	switch e.Fields["code"] {
	case "fresh_code_required", "fresh_code_needs_second_factor", "second_factor_invalid":
		return true
	}
	return false
}

// Unauthorized reports that the server did not accept the sign-in.
func (e *Error) Unauthorized() bool { return e.Status == http.StatusUnauthorized }

// RateLimited reports that the server refused the request for coming too soon.
func (e *Error) RateLimited() bool { return e.Status == http.StatusTooManyRequests }

// ExitCode maps the HTTP status to a CLI exit code.
func (e *Error) ExitCode() int {
	switch {
	case e.Status == http.StatusUnauthorized, e.Status == http.StatusForbidden:
		return clierr.ExitAuth
	case e.Status == http.StatusNotFound:
		return clierr.ExitNotFound
	case e.Status == http.StatusConflict, e.Status == http.StatusPreconditionFailed:
		return clierr.ExitConflict
	case e.Status == http.StatusRequestTimeout, e.Status == http.StatusTooManyRequests:
		return clierr.ExitUnavailable
	case e.Status >= 300 && e.Status < 500:
		return clierr.ExitUsage
	case e.Status >= 500:
		return clierr.ExitUnavailable
	default:
		return clierr.ExitFailure
	}
}

// ErrorWhy explains the cause of the failure in a sentence.
func (e *Error) ErrorWhy() string {
	why, _ := e.advice()

	return why
}

// ErrorHint suggests how the user can resolve the failure.
func (e *Error) ErrorHint() string {
	_, next := e.advice()

	return next
}

// advice returns the explanation and the next step for the status. The two
// are printed as the "Why:" and "Next:" lines of the unified error format.
func (e *Error) advice() (why, next string) {
	switch {
	case e.Status == http.StatusUnauthorized:
		return "The server did not accept the credential; it may have expired or been revoked.",
			"machinarchy login"
	case e.Status == http.StatusForbidden && e.Fields["code"] == "execution_not_allowed":
		if strings.Contains(e.Message, "execution is disabled") {
			return "Running programs is turned off on this server.",
				"An owner turns it on with 'machinarchy runtime-config publish' (operations.enabled)."
		}
		return "The server's execution policy does not allow this command.",
			"An owner can allow it, naming the program and one pattern per argument, for example:\n" +
				"machinarchy runtime-config allow \"systemctl is-active {unit}\""
	// The server has said what is missing (ADR-131 §3).
	case e.Status == http.StatusForbidden && strings.Contains(e.Message, ". This needs the "):
		return "Your role is not enough for this.",
			"An owner can change it (machinarchy members). See yours: machinarchy whoami"
	case e.Status == http.StatusForbidden && strings.HasPrefix(e.Message, "permission denied in environment: "):
		return "Your role does not cover every environment this touches.",
			"Ask an owner, or someone with that role in the environments named above."
	case e.Status == http.StatusForbidden && strings.HasPrefix(e.Message, "this token is limited to some environments"):
		return "A token limited to some environments can only read hosts, environments and runs, and start runs.",
			"Sign in as yourself, or use a token that is not limited to environments."
	case e.Status == http.StatusForbidden && strings.HasPrefix(e.Message, "you and the person who asked count as one person"):
		return "Accounts that one person set up in the last 7 days count as one person for an approval.",
			"Ask another owner to approve it, or approve it yourself from the time above. Rejecting does not wait."
	case e.Status == http.StatusForbidden && strings.HasPrefix(e.Message, "the person who started a run cannot decide its approval"):
		return "What you started yourself waits for somebody else, also when you are an owner.",
			"Another owner has to approve it. To withdraw it, cancel it: machinarchy run ID --cancel (or abort the workflow run or rollout)."
	case e.Status == http.StatusForbidden && strings.HasPrefix(e.Message, "another owner was removed or lost the role"):
		return "The only owner confirms changes alone, but not right after another owner is gone.",
			"Wait until the time above, or add a second owner, who can approve it: machinarchy members"
	case e.Status == http.StatusForbidden && e.Fields["code"] == "second_factor_setup_required":
		return "This server lets owners in only with a second factor, and your account has none.",
			"Open the server in a browser, sign in and follow the setup. Then: machinarchy login"
	case e.Fields["code"] == "fresh_code_required":
		return "Some changes need a fresh code, also from an owner who is signed in, so that a stolen session cannot make them.",
			"Run the command yourself at a terminal, where it asks for the code (give a document with --file), or use the web UI."
	case e.Fields["code"] == "fresh_code_needs_second_factor":
		return "Some changes need a fresh code, also from an owner who is signed in, so that a stolen session cannot make them.",
			"Open the server in a browser, choose Two-factor sign-in in your account menu and set it up. Then run the command again."
	case e.Status == http.StatusForbidden && e.Fields["code"] == "second_factor_invalid":
		return "Each code works once and for about half a minute; a recovery code only signs you in. Nothing has changed.",
			"Wait for the next code and run the command again. Check that the clocks of your device and of the server are right."
	case e.Fields["code"] == "second_factor_locked":
		return "Codes are stopped after too many wrong ones. If those were not yours, somebody else uses your account.",
			"Change your password, and try again later."
	case e.Status == http.StatusForbidden:
		return "The credential is valid but is not permitted to do this.",
			"Commands that manage runtime configuration or secrets need a human owner session; API tokens (mch_pat_...) are refused for them."
	case e.Status == http.StatusNotFound && strings.Contains(e.Message, "deleted after its retention"):
		return "The identifier is wrong, or the work reached the age after which this server deletes it. That is no error.",
			"Check the identifier. The audit trail still says who did what and when: 'machinarchy audit'."
	case e.Status == http.StatusNotFound:
		return "The server has no resource with that identifier.",
			"Check the identifier. If the whole feature is missing, the server may not have it enabled, or --server may point at the wrong address."
	case e.Status == http.StatusConflict && e.Fields["code"] == "protected_environment_confirmation_required":
		return "The server holds this environment as protected and the call did not confirm it.",
			"Type the environment's name when asked, or pass --confirm-env NAME (repeat it for each protected environment)."
	case e.Status == http.StatusConflict && e.Fields["code"] == "already_exists" && strings.HasPrefix(e.Message, "a stored key or password "):
		return "Secret names are unique, and a stored secret stays until it is retired.",
			"Choose another name. Listing and retiring secrets: 'machinarchy secret --help'."
	case e.Status == http.StatusConflict && e.Fields["code"] == "already_exists":
		return "A resource with that name already exists.",
			"Choose another name, or look at the existing ones with 'machinarchy hosts'."
	case e.Status == http.StatusConflict, e.Status == http.StatusPreconditionFailed:
		return "The resource changed or a precondition failed.",
			"Read the current state and retry with an up-to-date revision."
	case e.Status == http.StatusServiceUnavailable && e.Fields["code"] == "database_unavailable":
		next = "Retry in a moment."
		if e.RetryAfter > 0 {
			next = fmt.Sprintf("Retry in %s.", e.RetryAfter)
		}

		return "The server runs, but it cannot reach its database.",
			next + " If you changed something, look first whether it was done. If it goes on, tell whoever runs the server."
	case e.Status == http.StatusGatewayTimeout:
		return "The answer took longer than a time limit allows.",
			"If you changed something, look first whether it was done; then retry."
	case e.Status == http.StatusTooManyRequests, e.Status == http.StatusServiceUnavailable:
		if e.RetryAfter > 0 {
			return "The server is rate limiting or temporarily unavailable.", fmt.Sprintf("Retry in %s.", e.RetryAfter)
		}

		return "The server is rate limiting or temporarily unavailable.", "Wait a moment and retry."
	case e.Status >= 500:
		next = "Retry later."
		if e.RequestID != "" {
			next += " Include the request ID when reporting the problem."
		}

		return "The server reported an internal error.", next
	case e.Status >= 300 && e.Status < 400:
		why = "The server redirected the request and the CLI does not follow redirects."
		if e.Location != "" {
			return why, fmt.Sprintf("Check that the server URL is correct (for example, use https://). It redirected to %q.", e.Location)
		}

		return why, "Check that the server URL is correct (for example, use https://)."
	default:
		return "", ""
	}
}

// Field returns a top-level string field of the JSON error body.
func (e *Error) Field(name string) string {
	return e.Fields[name]
}

// newError builds an Error from a non-2xx response and its (possibly
// truncated) body.
func newError(response *http.Response, method, path string, body []byte) *Error {
	apiErr := &Error{
		Status:    response.StatusCode,
		RequestID: sanitize(response.Header.Get("X-Request-Id")),
		Location:  sanitize(response.Header.Get("Location")),
		Method:    method,
		Path:      path,
		Body:      body,
	}

	if seconds, err := strconv.Atoi(strings.TrimSpace(response.Header.Get("Retry-After"))); err == nil && seconds > 0 {
		// Cap before multiplying: a huge value would overflow the Duration
		// and wrap to a negative pause.
		if seconds > int(maxRetryAfter/time.Second) {
			apiErr.RetryAfter = maxRetryAfter
		} else {
			apiErr.RetryAfter = time.Duration(seconds) * time.Second
		}
	}

	message := ""
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err == nil {
		fields := make(map[string]string)
		for key, value := range payload {
			text, ok := value.(string)
			if !ok || len(fields) >= maxErrorFields {
				continue
			}
			fields[key] = sanitize(text)
		}
		apiErr.Fields = fields

		// "error" is the API's own envelope; the others are accepted so the
		// CLI keeps working when the API adopts RFC 9457 problem details
		// (ADR-034) and for framework-generated errors such as unknown routes.
		for _, key := range []string{"error", "detail", "message", "title"} {
			if fields[key] != "" {
				message = fields[key]
				break
			}
		}
	}

	if message == "" {
		message = http.StatusText(response.StatusCode)
	}
	if message == "" {
		message = "unexpected response"
	}
	apiErr.Message = message

	return apiErr
}

// sanitize removes control characters, which a hostile or misconfigured server
// could use to manipulate the terminal, and bounds the length.
func sanitize(text string) string {
	var builder strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(text) {
		if count >= maxMessageRunes {
			builder.WriteString("...")
			break
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		builder.WriteRune(r)
		count++
	}

	return strings.TrimSpace(builder.String())
}
