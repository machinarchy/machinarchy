// Package collector builds the remote command that asks an SSH Host for its
// facts and reads the reply. The command is a constant: the script embedded
// here, sent with the session, so nothing has to be installed on a host and no
// caller can change what runs. The reply is the Host's claim and is untrusted.
package collector

import (
	_ "embed"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

//go:embed collector.sh
var script string

const (
	prefix = "@@MF1 "
	// maxReply bounds the reply that is read.
	maxReply = 8 << 10
	// The value bounds are the agent's.
	maxName    = 128
	maxVersion = 64
)

// ErrReply reports a reply that is not the collector's. It never carries the
// reply's content.
var ErrReply = errors.New("collector: unusable facts reply")

// Command is the whole remote command. It takes no input.
func Command() string { return domain.QuoteArgv([]string{"sh", "-c", script}) }

// architectures maps `uname -m` to the names agents report (Go's), so that one
// facts.arch selector matches Hosts of both kinds.
var architectures = map[string]string{
	"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64",
	"armv6l": "arm", "armv7l": "arm", "i386": "386", "i686": "386",
}

// Parse reads a reply, stamped with the caller's clock. Lines that are not the
// collector's (a login banner) are ignored; a reply without its end line was
// cut off and is refused.
func Parse(reply string, now time.Time) (agentv1.SystemFacts, error) {
	var none agentv1.SystemFacts
	if len(reply) > maxReply || !utf8.ValidString(reply) {
		return none, ErrReply
	}
	values := map[string]string{}
	for _, line := range strings.Split(reply, "\n") {
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		key, value, _ := strings.Cut(rest, " ")
		if _, repeated := values[key]; repeated || strings.ContainsFunc(value, unicode.IsControl) {
			return none, ErrReply
		}
		values[key] = strings.TrimSpace(value)
	}
	cpus, err := strconv.Atoi(values["cpus"])
	if values["end"] != "ok" || values["os"] == "" || values["arch"] == "" || err != nil || cpus < 1 {
		return none, ErrReply
	}
	arch := values["arch"]
	if mapped, ok := architectures[arch]; ok {
		arch = mapped
	}
	return agentv1.SystemFacts{
		CollectedAt: now.UTC(),
		OS: agentv1.OperatingSystem{Platform: strings.ToLower(values["os"]), Name: bounded(unquote(values["name"]), maxName),
			Version: bounded(unquote(values["version"]), maxVersion), Kernel: bounded(values["kernel"], maxName)},
		Architecture: arch,
		LogicalCPUs:  cpus,
	}, nil
}

// unquote removes the quotes of an os-release value, as the agent does.
func unquote(value string) string { return strings.Trim(value, `"'`) }

func bounded(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	// Cut on a rune boundary.
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}
