package mailer

import (
	"context"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
)

var _ domain.SecurityMailer = (*SMTP)(nil)

// SendSecurityNotice tells a person what happened to their account, as plain
// text and without a link: such a mail is what a phishing mail imitates.
func (m *SMTP) SendSecurityNotice(ctx context.Context, to string, notice domain.SecurityNotice) error {
	recipient, err := plainAddress(to)
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
	}
	subject, text, ok := m.securityText(notice)
	if !ok {
		return fmt.Errorf("%w: no mail for the event %q", domain.ErrInvalidInput, notice.Event)
	}
	body, err := m.compose(recipient, subject, mailPart{"text/plain", []byte(text)})
	if err != nil {
		return err
	}
	return m.deliver(ctx, recipient, body)
}

func (m *SMTP) securityText(notice domain.SecurityNotice) (subject, text string, ok bool) {
	const ifNotYou = "If this was not you, change your password now, sign out everywhere, and tell another owner."
	var what, next string
	switch notice.Event {
	case domain.SecurityFactorSet:
		subject, what, next = "Two-factor sign-in is on", "A second factor was set up for your account.", ifNotYou
	case domain.SecurityFactorReplaced:
		subject, what, next = "Your second factor was replaced", "The second factor of your account was replaced. Codes from the old device and the old recovery codes no longer work.", ifNotYou
	case domain.SecurityFactorRemoved:
		subject, what, next = "Two-factor sign-in is off", "The second factor of your account was removed. Your password alone signs in now.", ifNotYou
	case domain.SecurityFactorRemovedOwner:
		by := cleanText(notice.By)
		if by == "" {
			by = "another owner"
		}
		subject, what = "Two-factor sign-in is off", "The owner "+by+" removed the second factor of your account and ended your sessions. Your password alone signs in now."
		next = "If you did not ask for this, talk to them. Set up a new second factor after you sign in."
	case domain.SecurityFactorReset:
		subject, what = "Two-factor sign-in is off", "Somebody with access to the server itself removed the second factor of your account and ended your sessions. Your password alone signs in now."
		next = "If you did not ask for this, find out who used the server. Set up a new second factor after you sign in."
	case domain.SecurityRecoveryCodeUsed:
		subject, what = "A recovery code was used", fmt.Sprintf("A recovery code of your account was used. You have %d left.", notice.RecoveryCodesLeft)
		next = "If you lost your device, set up a new second factor: that also gives you new recovery codes. " + ifNotYou
	case domain.SecurityCodesStopped:
		subject, what = "Somebody knows your password or uses your session", fmt.Sprintf("%d wrong codes were entered for your account within a day. Whoever did it knows your password or uses a session of yours.", domain.MaxWrongCodes)
		next = "Codes from your authenticator app are refused until a day has passed since the first of them. A recovery code still signs you in. " +
			"If this was not you, change your password now and sign out everywhere."
	case domain.SecurityPrepareConfirmed:
		hosts := make([]string, len(notice.Hosts))
		for i, host := range notice.Hosts {
			hosts[i] = cleanText(host)
		}
		subject, what = "You confirmed root access on hosts", fmt.Sprintf("As the only owner you confirmed run %s, which prepares these hosts for tasks that need root: %s.",
			cleanText(notice.Run), strings.Join(hosts, ", "))
		next = "To take it back:  machinarchy hosts prepare NAME --access ENTRY --remove. " + ifNotYou
	default:
		return "", "", false
	}
	server := ""
	if m.cfg.PublicURL != "" {
		server = "Server: " + m.cfg.PublicURL + "\n"
	}
	return "Machinarchy: " + subject, fmt.Sprintf("%s\n\nAccount: %s\n%sTime: %s\n\n%s\n\nNobody at Machinarchy will ask you for a code or a recovery code.\n",
		what, strings.TrimSpace(cleanText(notice.Username)), server, notice.At.UTC().Format("2006-01-02 15:04 MST"), next), true
}
