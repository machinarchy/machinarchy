package config

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// Audit anchor sinks (ADR-063).
const (
	AuditAnchorOff  = "off"
	AuditAnchorFile = "file"
	AuditAnchorHTTP = "http"

	// DefaultAuditAnchorInterval is the most often a workspace is anchored.
	DefaultAuditAnchorInterval = 5 * time.Minute
	minAuditAnchorInterval     = 10 * time.Second
)

// AuditAnchorConfig sends audit chain head hashes to storage outside the
// application database (MACHINARCHY_AUDIT_ANCHOR_*, ADR-063).
type AuditAnchorConfig struct {
	// Sink is "off" (default), "file" or "http".
	Sink string
	// File is the append-only JSON-lines path for the file sink.
	File string
	// URL receives one POST per anchor for the http sink.
	URL string
	// Token is the optional bearer secret for the http sink.
	Token string
	// Interval is the shortest time between anchors of one workspace.
	Interval time.Duration
	// Required makes an owner's audit prune wait while the newest anchor is
	// older than twice Interval.
	Required bool
}

// Enabled reports whether anchors are written.
func (a AuditAnchorConfig) Enabled() bool {
	return a.Sink == AuditAnchorFile || a.Sink == AuditAnchorHTTP
}

func loadAuditAnchor(get func(string, ...string) string, environment Environment) (AuditAnchorConfig, error) {
	cfg := AuditAnchorConfig{Sink: strings.ToLower(strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_SINK", AuditAnchorOff)))}
	switch cfg.Sink {
	case AuditAnchorOff, "":
		cfg.Sink = AuditAnchorOff
		if strings.EqualFold(strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_REQUIRED")), "true") {
			return AuditAnchorConfig{}, errors.New("MACHINARCHY_AUDIT_ANCHOR_REQUIRED needs MACHINARCHY_AUDIT_ANCHOR_SINK=file or http")
		}
		return cfg, nil
	case AuditAnchorFile:
		cfg.File = strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_FILE"))
		if cfg.File == "" || !filepath.IsAbs(cfg.File) {
			return AuditAnchorConfig{}, errors.New("MACHINARCHY_AUDIT_ANCHOR_FILE must be an absolute path when the sink is file")
		}
	case AuditAnchorHTTP:
		cfg.URL = strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_URL"))
		parsed, err := url.Parse(cfg.URL)
		if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" ||
			(parsed.Scheme != "https" && (parsed.Scheme != "http" || environment != Development)) {
			return AuditAnchorConfig{}, errors.New("MACHINARCHY_AUDIT_ANCHOR_URL must be an https URL without credentials (http only in development)")
		}
		if file := strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_TOKEN_FILE")); file != "" {
			data, err := readSecretFile(file, "MACHINARCHY_AUDIT_ANCHOR_TOKEN_FILE")
			if err != nil {
				return AuditAnchorConfig{}, err
			}
			cfg.Token = strings.TrimRight(string(data), "\r\n")
		} else {
			cfg.Token = GetEnv("MACHINARCHY_AUDIT_ANCHOR_TOKEN")
		}
	default:
		return AuditAnchorConfig{}, fmt.Errorf("MACHINARCHY_AUDIT_ANCHOR_SINK must be off, file or http")
	}
	cfg.Interval = DefaultAuditAnchorInterval
	if raw := strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_INTERVAL")); raw != "" {
		interval, err := parseDurationBounds(raw, "MACHINARCHY_AUDIT_ANCHOR_INTERVAL", false)
		if err != nil {
			return AuditAnchorConfig{}, err
		}
		if interval < minAuditAnchorInterval {
			return AuditAnchorConfig{}, errors.New("MACHINARCHY_AUDIT_ANCHOR_INTERVAL must be at least 10s")
		}
		cfg.Interval = interval
	}
	cfg.Required = strings.EqualFold(strings.TrimSpace(get("MACHINARCHY_AUDIT_ANCHOR_REQUIRED")), "true")
	return cfg, nil
}
