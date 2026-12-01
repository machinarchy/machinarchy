package config

import (
	"errors"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// MailConfig is the optional SMTP setup used to email member invitations. Mail
// is on only when Host is set. The password comes from a 0600 file (or the
// environment, like the bootstrap password) and is never read back by the API.
type MailConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	// TLS is "starttls" (default), "tls" (implicit TLS) or "none" (loopback only).
	TLS string
	// PublicURL is the address of this server that invitees are told to use.
	PublicURL string
}

// Enabled reports whether mail delivery is configured.
func (m MailConfig) Enabled() bool { return m.Host != "" }

// readSecretFile reads key material from an operator-provided file, which must
// be a regular file (not a symlink) readable by its owner only (AUDIT X-14).
// loadMail reads MACHINARCHY_SMTP_* and MACHINARCHY_PUBLIC_URL. Nothing is
// required unless MACHINARCHY_SMTP_HOST is set.
func loadMail(get func(string, ...string) string) (MailConfig, error) {
	mail := MailConfig{Host: strings.TrimSpace(get("MACHINARCHY_SMTP_HOST"))}
	if mail.Host == "" {
		return mail, nil
	}
	if strings.ContainsAny(mail.Host, " \t\r\n/@") {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_HOST must be a host name or address")
	}
	mail.TLS = strings.ToLower(get("MACHINARCHY_SMTP_TLS", "starttls"))
	defaultPort := "587"
	switch mail.TLS {
	case "starttls":
	case "tls":
		defaultPort = "465"
	case "none":
		if ip, err := netip.ParseAddr(mail.Host); mail.Host != "localhost" && (err != nil || !ip.IsLoopback()) {
			return MailConfig{}, errors.New("MACHINARCHY_SMTP_TLS=none is allowed only for localhost or a loopback address")
		}
		defaultPort = "25"
	default:
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_TLS must be starttls, tls or none")
	}
	port, err := strconv.Atoi(get("MACHINARCHY_SMTP_PORT", defaultPort))
	if err != nil || port < 1 || port > 65535 {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_PORT must be a port number")
	}
	mail.Port = port
	mail.Username = strings.TrimSpace(get("MACHINARCHY_SMTP_USERNAME"))
	if file := strings.TrimSpace(get("MACHINARCHY_SMTP_PASSWORD_FILE")); file != "" {
		data, err := readSecretFile(file, "MACHINARCHY_SMTP_PASSWORD_FILE")
		if err != nil {
			return MailConfig{}, err
		}
		mail.Password = strings.TrimRight(string(data), "\r\n")
	} else {
		mail.Password = GetEnv("MACHINARCHY_SMTP_PASSWORD")
	}
	if mail.Username != "" && mail.Password == "" {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_PASSWORD_FILE is required with MACHINARCHY_SMTP_USERNAME")
	}
	mail.From = strings.TrimSpace(get("MACHINARCHY_SMTP_FROM"))
	if parsed, err := mail.ParseFrom(); err != nil || parsed == "" {
		return MailConfig{}, errors.New("MACHINARCHY_SMTP_FROM must be a plain email address")
	}
	mail.PublicURL = strings.TrimRight(strings.TrimSpace(get("MACHINARCHY_PUBLIC_URL")), "/")
	parsed, err := url.Parse(mail.PublicURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return MailConfig{}, errors.New("MACHINARCHY_PUBLIC_URL must be an http(s) URL without credentials, query or fragment when mail is configured")
	}
	return mail, nil
}

// ParseFrom returns the bare sender address, or an error when From is not a
// single plain address.
func (m MailConfig) ParseFrom() (string, error) {
	if strings.ContainsAny(m.From, "\r\n<>\"") {
		return "", errors.New("invalid sender address")
	}
	addr, err := netmail.ParseAddress(m.From)
	if err != nil {
		return "", err
	}
	return addr.Address, nil
}
