package bootstrap

import (
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/mailer"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
)

// newMailer returns nil when mail is not set up.
func newMailer(cfg bootconfig.Config) (*mailer.SMTP, error) {
	if !cfg.Mail.Enabled() {
		return nil, nil //nolint:nilnil // no mail is not an error
	}
	smtp, err := mailer.NewSMTP(cfg.Mail)
	if err != nil {
		return nil, fmt.Errorf("configure mail: %w", err)
	}
	return smtp, nil
}

// newInvitationService wires email invitations. Without MACHINARCHY_SMTP_HOST
// the service still exists (listing, revoking, accepting), and inviting
// answers "email delivery is not configured".
func newInvitationService(stores *store.Stores, cfg bootconfig.Config, throttle domain.LoginThrottlePolicy) (domain.InvitationService, error) {
	var sender domain.Mailer
	smtp, err := newMailer(cfg)
	if err != nil {
		return nil, err
	}
	if smtp != nil { // a nil pointer in the interface is not nil
		sender = smtp
	}
	svc, err := service.NewInvitationService(stores.Invitations, stores.Users, sender, cfg.Mail.PublicURL,
		service.WithInvitationThrottle(stores.LoginThrottle, throttle))
	if err != nil {
		return nil, fmt.Errorf("configure invitation service: %w", err)
	}
	return svc, nil
}
