package bootconfig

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

// WithDefaults fills the unset TLS mode and the port that goes with it. It
// leaves an unconfigured (Host-less) setup untouched.
func (m MailConfig) WithDefaults() MailConfig {
	if m.Host == "" {
		return m
	}
	if m.TLS == "" {
		m.TLS = "starttls"
	}
	if m.Port == 0 {
		switch m.TLS {
		case "tls":
			m.Port = 465
		case "none":
			m.Port = 25
		default:
			m.Port = 587
		}
	}
	return m
}

// loadMail reads MACHINARCHY_SMTP_* and MACHINARCHY_PUBLIC_URL. Nothing is
// required unless MACHINARCHY_SMTP_HOST is set.
func loadMail(get func(string, ...string) string) (MailConfig, error) {
	mail := MailConfig{Host: strings.TrimSpace(get("MACHINARCHY_SMTP_HOST"))}
	if mail.Host == "" {
		return mail, nil
	}
	mail.TLS = strings.ToLower(get("MACHINARCHY_SMTP_TLS"))
	if raw := get("MACHINARCHY_SMTP_PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return MailConfig{}, errMailPort
		}
		mail.Port = port
	}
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
	mail.From = strings.TrimSpace(get("MACHINARCHY_SMTP_FROM"))
	mail.PublicURL = strings.TrimRight(strings.TrimSpace(get("MACHINARCHY_PUBLIC_URL")), "/")
	return mail.WithDefaults(), nil
}

var errMailPort = errors.New("MACHINARCHY_SMTP_PORT must be a port number")

// Validate checks a configured mailer; an unconfigured one is valid.
func (m MailConfig) Validate() error {
	if m.Host == "" {
		return nil
	}
	if strings.ContainsAny(m.Host, " \t\r\n/@") {
		return errors.New("MACHINARCHY_SMTP_HOST must be a host name or address")
	}
	switch m.TLS {
	case "starttls", "tls":
	case "none":
		if ip, err := netip.ParseAddr(m.Host); m.Host != "localhost" && (err != nil || !ip.IsLoopback()) {
			return errors.New("MACHINARCHY_SMTP_TLS=none is allowed only for localhost or a loopback address")
		}
	default:
		return errors.New("MACHINARCHY_SMTP_TLS must be starttls, tls or none")
	}
	if m.Port < 1 || m.Port > 65535 {
		return errMailPort
	}
	if m.Username != "" && m.Password == "" {
		return errors.New("MACHINARCHY_SMTP_PASSWORD_FILE is required with MACHINARCHY_SMTP_USERNAME")
	}
	if parsed, err := m.ParseFrom(); err != nil || parsed == "" {
		return errors.New("MACHINARCHY_SMTP_FROM must be a plain email address")
	}
	parsed, err := url.Parse(m.PublicURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("MACHINARCHY_PUBLIC_URL must be an http(s) URL without credentials, query or fragment when mail is configured")
	}
	return nil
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
