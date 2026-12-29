package hostaccess

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// publishedReasons is the public contract of ADR-064: Host condition reason
// names are added, never renamed or repurposed, and removed only after a
// release that documents them as deprecated. Adding a name here is allowed;
// editing or deleting one needs that deprecation and an ADR note.
var publishedReasons = []string{
	"AccessProfileDisabled", "AccessProfileRequired", "AccessProfileUnavailable", "AccessUnavailable",
	"AgentBindingUnavailable", "AgentClockWrong", "AgentConnected", "AgentDisconnected", "AgentGatewayDisabled", "AgentNotEnrolled", "AgentOnTwoMachines",
	"AuthenticationFailed", "ConfigurationPresent", "ConnectionFailed", "ConnectionRefused", "ConnectionTimedOut",
	"ConnectorAtCapacity", "HostKeyChanged", "HostKeyNotTrusted", "HostKeyPendingApproval", "HostKeyRejected",
	"HandshakeFailed", "HostKeyTrusting", "HostNameNotResolved", "NotDialed", "Reachable", "SSHVerified", "TargetNotAllowed", "AccessNotVerified",
	// Reported by the Host controller while no probe result stands (ADR-074).
	"ProbePending", "ProbeOverdue",
	// The Executor condition of SSH Hosts (ADR-075).
	"ExecutorInstalled", "ExecutorPlatformUnsupported", "ExecutorCannotRun", "ExecutorStateDirectoryNoExec",
	"ExecutorStateDirectoryUnusable", "ExecutorToolMissing", "ExecutorProtocolUnsupported",
	// The RootExecutor condition (ADR-075 §4).
	"RootExecutorPresent", "RootExecutorMissing", "RootExecutorDenied",
}

// TestHostReasonNamesAreStable fails when a published reason disappears from
// the reconciler (a rename), when the reconciler emits a reason that is not
// pinned yet, or when the runbook stops documenting one.
func TestHostReasonNamesAreStable(t *testing.T) {
	source, err := os.ReadFile("access_checker.go")
	if err != nil {
		t.Fatal(err)
	}
	probes, err := os.ReadFile("../domain/resource/probe.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(probes), "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "ReasonProbe"); ok && strings.Contains(name, "= \"") {
			source = append(source, []byte("\nReason: \""+strings.Split(name, "\"")[1]+"\"")...)
		}
	}
	emitted := map[string]bool{}
	quoted := regexp.MustCompile(`"([A-Z][A-Za-z]+)"`)
	for _, line := range strings.Split(string(source), "\n") {
		if !strings.Contains(line, "Reason") && !strings.HasPrefix(strings.TrimSpace(line), "return \"") {
			continue
		}
		for _, m := range quoted.FindAllStringSubmatch(line, -1) {
			switch m[1] {
			case "Ready", "Configured", "Executor", "RootExecutor":
				continue // condition types, not reasons
			}
			emitted[m[1]] = true
		}
	}
	pinned := map[string]bool{}
	for _, name := range publishedReasons {
		pinned[name] = true
	}
	var missing, unpinned []string
	for name := range pinned {
		if !emitted[name] {
			missing = append(missing, name)
		}
	}
	for name := range emitted {
		if !pinned[name] {
			unpinned = append(unpinned, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(unpinned)
	if len(missing) > 0 {
		t.Errorf("published Host reasons no longer emitted (renamed or removed without deprecation): %v", missing)
	}
	if len(unpinned) > 0 {
		t.Errorf("Host reasons emitted but not in publishedReasons (add them here and to docs/operator/runbook.md): %v", unpinned)
	}
	// What a condition that is True says needs no words.
	good := map[string]bool{"AgentConnected": true, "ConfigurationPresent": true, "ExecutorInstalled": true,
		"Reachable": true, "RootExecutorPresent": true, "SSHVerified": true}
	for name := range pinned {
		if !good[name] && resource.ExplainHostReason(name, "web-01") == nil {
			t.Errorf("Host reason %q has no entry in internal/domain/resource/explanation_catalogue.go", name)
		}
	}
	runbook, err := os.ReadFile("../../docs/operator/runbook.md")
	if err != nil {
		t.Fatal(err)
	}
	for name := range pinned {
		if !strings.Contains(string(runbook), "`"+name+"`") {
			t.Errorf("docs/operator/runbook.md does not document Host reason %q", name)
		}
	}
}
