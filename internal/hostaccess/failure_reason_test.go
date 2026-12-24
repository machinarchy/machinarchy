package hostaccess

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

func TestDeniedTargetIsNamedAsPolicyNotNetwork(t *testing.T) {
	// What the connector returns for a refusal at dial time.
	denied := notAllowed(fmt.Errorf("dial: %w", netpolicy.Policy{}.CheckPort(22)))
	if got := failureReason(denied); got != "TargetNotAllowed" {
		t.Fatalf("reason = %q, want TargetNotAllowed", got)
	}
	message := failureMessage(denied)
	if !strings.Contains(message, "ssh.allowedPorts") {
		t.Fatalf("message %q does not name the setting", message)
	}
	// A refusal that carries no rule still reads as the policy's.
	if got := failureMessage(domain.ErrTargetNotAllowed); !strings.Contains(got, "network rules") {
		t.Fatalf("message = %q", got)
	}
}

func TestOtherFailuresKeepTheirReasonAndGetNoPolicyMessage(t *testing.T) {
	if got := failureReason(ErrConnection); got != "ConnectionFailed" {
		t.Fatalf("reason = %q, want ConnectionFailed", got)
	}
	if got := failureMessage(ErrConnection); got != "" {
		t.Fatalf("message = %q, want empty", got)
	}
}

// An address a name resolved to stays in the log; only the rule travels on.
func TestNotAllowedDropsTheAddress(t *testing.T) {
	err := notAllowed(netpolicy.Policy{}.CheckHost("10.1.2.3"))
	if !errors.Is(err, domain.ErrTargetNotAllowed) || strings.Contains(err.Error(), "10.1.2.3") {
		t.Fatalf("notAllowed = %v", err)
	}
	if got := failureMessage(err); !strings.Contains(got, "ssh.allowPrivate") {
		t.Fatalf("message = %q", got)
	}
}

// A login that needs more than the password says so on the Host, without the
// server's own words.
func TestExtraSSHQuestionHasItsOwnMessage(t *testing.T) {
	err := classify(fmt.Errorf("dial: %w", domain.ErrSSHExtraQuestion))
	if failureReason(err) != "AuthenticationFailed" || failureMessage(err) != extraQuestionMessage {
		t.Fatalf("reason %q, message %q", failureReason(err), failureMessage(err))
	}
}
