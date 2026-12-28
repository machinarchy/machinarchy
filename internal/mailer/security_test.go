package mailer

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestSecurityNoticesSayWhatHappened(t *testing.T) {
	at := time.Date(2026, 12, 26, 9, 5, 0, 0, time.UTC)
	for event, want := range map[domain.SecurityEvent]string{
		domain.SecurityFactorSet:          "A second factor was set up",
		domain.SecurityFactorReplaced:     "was replaced",
		domain.SecurityFactorRemoved:      "was removed",
		domain.SecurityFactorRemovedOwner: "The owner graceBcc: evil@example.test removed",
		domain.SecurityFactorReset:        "access to the server itself",
		domain.SecurityRecoveryCodeUsed:   "You have 4 left",
		domain.SecurityCodesStopped:       "knows your password or uses a session of yours",
	} {
		t.Run(string(event), func(t *testing.T) {
			srv := newFakeSMTP(t, false)
			m := testMailer(t, "none", srv.port())
			if err := m.SendSecurityNotice(context.Background(), "ada@example.test", domain.SecurityNotice{Event: event,
				Username: "ada", By: "grace\r\nBcc: evil@example.test", RecoveryCodesLeft: 4, At: at}); err != nil {
				t.Fatal(err)
			}
			<-srv.done
			text, page := decodedParts(t, srv.data)
			for _, part := range []string{want, "Account: ada", "2026-12-26 09:05 UTC", "https://m.example.test"} {
				if !strings.Contains(text, part) {
					t.Errorf("the mail lacks %q:\n%s", part, text)
				}
			}
			if page != "" || strings.Contains(srv.data, "\r\nBcc:") || strings.Contains(text, "\nBcc:") {
				t.Errorf("an HTML part or a line from the name:\n%s", srv.data)
			}
		})
	}
}

func TestSecurityNoticeRefusals(t *testing.T) {
	m := testMailer(t, "none", 1)
	for to, event := range map[string]domain.SecurityEvent{
		"ada@example.test":                           "something_else",
		"ada@example.test\r\nBcc: evil@example.test": domain.SecurityFactorSet,
	} {
		if err := m.SendSecurityNotice(context.Background(), to, domain.SecurityNotice{Event: event}); err == nil {
			t.Errorf("%q, %q: sent", to, event)
		}
	}
}
