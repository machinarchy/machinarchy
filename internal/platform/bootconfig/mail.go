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
func (c *Config) loadMail(get getter) error {
	mail := MailConfig{Host: strings.TrimSpace(get("MACHINARCHY_SMTP_HOST"))}
	if mail.Host == "" {
		return nil
	}
	var wrong Mistakes
	mail.TLS = strings.ToLower(get("MACHINARCHY_SMTP_TLS"))
	if raw := get("MACHINARCHY_SMTP_PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			wrong.add(errMailPort)
			port = 0 // the default
		}
		mail.Port = port
	}
	mail.Username = strings.TrimSpace(get("MACHINARCHY_SMTP_USERNAME"))
	if file := strings.TrimSpace(get("MACHINARCHY_SMTP_PASSWORD_FILE")); file != "" {
		data, err := readSecretFile(file, "MACHINARCHY_SMTP_PASSWORD_FILE")
		if err != nil {
			wrong.add(err)
			mail.Username = "" // it would ask for the password again
		}
		mail.Password = strings.TrimRight(string(data), "\r\n")
	} else {
		mail.Password = GetEnv("MACHINARCHY_SMTP_PASSWORD")
	}
	mail.From = strings.TrimSpace(get("MACHINARCHY_SMTP_FROM"))
	mail.PublicURL = strings.TrimRight(strings.TrimSpace(get("MACHINARCHY_PUBLIC_URL")), "/")
	c.Mail = mail.WithDefaults()
	wrong.add(c.Mail.Validate())
	return wrong.err()
}

var errMailPort = errors.New("MACHINARCHY_SMTP_PORT must be a port number from 1 to 65535")

// Validate checks a configured mailer; an unconfigured one is valid.
func (m MailConfig) Validate() error {
	if m.Host == "" {
		return nil
	}
	var wrong Mistakes
	if strings.ContainsAny(m.Host, " \t\r\n/@") {
		wrong.add(errors.New("MACHINARCHY_SMTP_HOST must be a host name or address"))
	}
	switch m.TLS {
	case "starttls", "tls":
	case "none":
		if ip, err := netip.ParseAddr(m.Host); m.Host != "localhost" && (err != nil || !ip.IsLoopback()) {
			wrong.add(errors.New("MACHINARCHY_SMTP_TLS=none is allowed only for localhost or a loopback address"))
		}
	default:
		wrong.add(errors.New("MACHINARCHY_SMTP_TLS must be starttls, tls or none"))
	}
	if m.Port < 1 || m.Port > 65535 {
		wrong.add(errMailPort)
	}
	if m.Username != "" && m.Password == "" {
		wrong.add(errors.New("MACHINARCHY_SMTP_PASSWORD_FILE is required with MACHINARCHY_SMTP_USERNAME"))
	}
	if parsed, err := m.ParseFrom(); err != nil || parsed == "" {
		wrong.add(errors.New("MACHINARCHY_SMTP_FROM must be a plain email address"))
	}
	parsed, err := url.Parse(m.PublicURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		wrong.add(errors.New("MACHINARCHY_PUBLIC_URL must be an http(s) URL without credentials, query or fragment when mail is configured"))
	}
	return wrong.err()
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
