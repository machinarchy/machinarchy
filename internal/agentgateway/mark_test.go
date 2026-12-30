package agentgateway

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

// One naming of a passed-over lease proves nothing, but whoever reads the log
// should see it: a second machine may hold the key.
func TestAPassedOverLeaseIsLogged(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	id := f.register(agent, enrollmentToken, "req-1").AgentID
	var logs bytes.Buffer
	f.gateway.logger = slog.New(slog.NewTextHandler(&logs, nil))
	raw, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "mark-1", AgentVersion: "v0.13.5", AgentID: id, LeaseID: passedOverLease, SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.gateway.Renew(context.Background(), raw, ClientCert{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"level=WARN", "passed-over lease", id, "address=198.51.100.1", "other_address=203.0.113.9"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q: %s", want, logs.String())
		}
	}
}
