// Package collector builds the remote command that asks an SSH Host for its
// facts and reads the reply. The command is a constant: the script embedded
// here, sent with the session, so nothing has to be installed on a host and no
// caller can change what runs. The reply is the Host's claim and is untrusted.
package collector

import (
	_ "embed"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

//go:embed collector.sh
var script string

const (
	prefix = "@@MF1 "
	// maxReply bounds the reply that is read.
	maxReply = 16 << 10
	// maxOutput is the system.facts bound the agent and controller share.
	maxOutput = 16 << 10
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
	if len(reply) > maxReply {
		return none, ErrReply
	}
	values := map[string]string{}
	var custom map[string]string
	truncated := false
	for _, line := range strings.Split(reply, "\n") {
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		key, value, _ := strings.Cut(rest, " ")
		// Custom lines repeat, and a bad one costs only itself.
		switch key {
		case "custom":
			if !addCustom(&custom, value) {
				truncated = true
			}
			continue
		case "custom_cut":
			truncated = true
			continue
		}
		if _, repeated := values[key]; repeated || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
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
	return fit(agentv1.SystemFacts{
		Custom: custom, CustomTruncated: truncated,
		CollectedAt: now.UTC(),
		OS: agentv1.OperatingSystem{Platform: strings.ToLower(values["os"]), Name: bounded(unquote(values["name"]), maxName),
			Version: bounded(unquote(values["version"]), maxVersion), Kernel: bounded(values["kernel"], maxName)},
		Architecture: arch,
		LogicalCPUs:  cpus,
	})
}

// addCustom reads one line of a custom fact file into facts as the agent does
// (a later key wins) and reports false when the line has to be left out.
func addCustom(facts *map[string]string, line string) bool {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return true
	}
	key, value, ok := strings.Cut(line, "=")
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	if !ok || !resource.ValidCustomFactKey(key) || !resource.ValidCustomFactValue(value) {
		return false
	}
	if _, set := (*facts)[key]; !set && len(*facts) >= agentv1.MaxCustomFacts {
		return false
	}
	if *facts == nil {
		*facts = map[string]string{}
	}
	(*facts)[key] = value
	return true
}

// fit drops custom facts, last keys first, until the encoded facts are within
// maxOutput: JSON escaping can make a value several times longer.
func fit(facts agentv1.SystemFacts) (agentv1.SystemFacts, error) {
	for {
		encoded, err := json.Marshal(facts)
		if err != nil {
			return agentv1.SystemFacts{}, ErrReply
		}
		if len(encoded) <= maxOutput || len(facts.Custom) == 0 {
			return facts, nil
		}
		delete(facts.Custom, slices.Max(slices.Collect(maps.Keys(facts.Custom))))
		facts.CustomTruncated = true
	}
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
