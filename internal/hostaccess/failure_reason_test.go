package hostaccess

import (
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestDeniedTargetIsNamedAsPolicyNotNetwork(t *testing.T) {
	denied := fmt.Errorf("dial: %w", domain.ErrTargetNotAllowed)
	if got := failureReason(denied); got != "TargetNotAllowed" {
		t.Fatalf("reason = %q, want TargetNotAllowed", got)
	}
	message := failureMessage(denied)
	for _, name := range []string{"MACHINARCHY_SSH_ALLOW_LOOPBACK", "MACHINARCHY_SSH_ALLOWED_PORTS"} {
		if !strings.Contains(message, name) {
			t.Fatalf("message %q does not name %s", message, name)
		}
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

// A login that needs more than the password says so on the Host, without the
// server's own words.
func TestExtraSSHQuestionHasItsOwnMessage(t *testing.T) {
	err := classify(fmt.Errorf("dial: %w", domain.ErrSSHExtraQuestion))
	if failureReason(err) != "AuthenticationFailed" || failureMessage(err) != extraQuestionMessage {
		t.Fatalf("reason %q, message %q", failureReason(err), failureMessage(err))
	}
}
