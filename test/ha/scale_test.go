package ha

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// The scale profile of vision D6: about 500 Hosts whose configuration is
// checked every 15 minutes (the default interval). The SSH hosts are this
// machine behind a stand-in executor that reports every item compliant, so the
// numbers are the control plane's: SSH sessions are real, the work on a Host is
// not.
//
//	MACHINARCHY_HA=1 MACHINARCHY_HA_SCALE=500 go test -v -count=1 -timeout 30m -run '^TestScaleDrift$' ./test/ha/
const (
	scaleServers      = 10
	scaleInterval     = 15 * time.Minute
	assignmentTargets = 200 // the most one assignment may match
)

// hostCount reads an opt-in fleet size; 0 when unset.
func hostCount(t *testing.T, variable string) int {
	t.Helper()
	raw := os.Getenv(variable)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < scaleServers || n%scaleServers != 0 {
		t.Fatalf("%s=%q: want a multiple of %d", variable, raw, scaleServers)
	}
	return n
}

// TestScaleDrift times the first drift check of every Host of the fleet.
func TestScaleDrift(t *testing.T) {
	enabled(t)
	fleet := hostCount(t, "MACHINARCHY_HA_SCALE")
	if fleet == 0 {
		t.Skip("the scale check runs only with MACHINARCHY_HA_SCALE=<hosts>, for example 500")
	}
	registering := time.Now()
	topo := newTopology(t, scaleServers, fleet/scaleServers, 1)
	t.Logf("scale: topology with %d SSH hosts in %s", fleet, time.Since(registering).Round(time.Second))

	began := time.Now()
	assignments := topo.assignDetect()
	pending := slices.Clone(assignments)
	waitEvery(t, time.Second, scaleInterval, "a complete drift check of every Host", func() bool {
		pending = slices.DeleteFunc(pending, func(id string) bool {
			checks := topo.driftChecks(id)
			return len(checks) > 0 && topo.planDone(checks[0].planID)
		})
		return len(pending) == 0
	})
	t.Logf("scale: %d Hosts in %d assignments checked in %s (limit %s)", fleet, len(assignments),
		time.Since(began).Round(time.Second), scaleInterval)
}

// assignDetect assigns one configuration in detect mode to every SSH host, in
// as few assignments as the target limit allows.
func (topo *topology) assignDetect() []string {
	t := topo.t
	t.Helper()
	var configuration struct{ ID string }
	topo.owner.must(t, http.MethodPost, "/api/v1/managed/configurations", map[string]any{"name": "scale",
		"document": "apiVersion: " + configv1.APIVersion + "\nitems:\n  - id: app\n    type: file\n    spec:\n      path: /etc/myapp/scale.conf\n      content: scale\n"},
		&configuration, http.StatusCreated)
	var ids []string
	for hosts := range slices.Chunk(topo.sshHosts, assignmentTargets) {
		var assignment struct{ ID string }
		topo.owner.must(t, http.MethodPost, "/api/v1/managed/config-assignments", map[string]any{
			"name": fmt.Sprintf("scale-%d", len(ids)), "configurationId": configuration.ID, "revision": 1, "mode": "detect",
			"targets": map[string]any{"include": hosts}, "maxTargets": len(hosts)}, &assignment, http.StatusCreated)
		ids = append(ids, assignment.ID)
	}
	return ids
}

type driftCheck struct {
	startedAt time.Time
	planID    string
}

// driftChecks returns the checks of an assignment, oldest first.
func (topo *topology) driftChecks(assignment string) []driftCheck {
	t := topo.t
	t.Helper()
	rows, err := topo.db.Query(`SELECT started_at, body::json->>'planId' FROM config_reconciliations WHERE assignment_id=$1 ORDER BY started_at`, assignment)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var checks []driftCheck
	for rows.Next() {
		var c driftCheck
		var started string
		var planID sql.NullString
		if err := rows.Scan(&started, &planID); err != nil {
			t.Fatal(err)
		}
		if c.startedAt, err = time.Parse(time.RFC3339Nano, started); err != nil {
			t.Fatal(err)
		}
		if c.planID = planID.String; c.planID == "" {
			t.Fatalf("drift check of %s made no plan", assignment)
		}
		checks = append(checks, c)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return checks
}

// planDone reports whether the check's plan has finished, and marks the test
// failed, naming the Hosts, when not every Host answered compliant.
func (topo *topology) planDone(id string) bool {
	t := topo.t
	t.Helper()
	var plan struct {
		State string
		Hosts []struct {
			Name, State, ErrorClass string
			Items                   []struct {
				Status configv1.Status
				Error  *configv1.ItemError
			}
		}
	}
	topo.owner.must(t, http.MethodGet, "/api/v1/managed/config-plans/"+id, nil, &plan, http.StatusOK)
	if plan.State == "pending" {
		return false
	}
	compliant := 0
	for _, host := range plan.Hosts {
		if len(host.Items) == 1 && host.Items[0].Status == configv1.StatusCompliant {
			compliant++
			continue
		}
		detail, _ := json.Marshal(host.Items)
		t.Logf("plan %s: Host %s: state %s, error class %q, items %s", id, host.Name, host.State, host.ErrorClass, detail)
	}
	if plan.State != "complete" || compliant != len(plan.Hosts) || compliant == 0 {
		t.Errorf("plan %s: state %s, %d of %d Hosts compliant", id, plan.State, compliant, len(plan.Hosts))
	}
	return true
}

// checkDriftHistory fails when a check of an assignment came later than the
// interval allows, or did not reach every Host. The checker looks once a
// minute, so two minutes of slack are allowed.
func (topo *topology) checkDriftHistory(assignments []string, until time.Time) {
	t := topo.t
	t.Helper()
	for _, id := range assignments {
		checks := topo.driftChecks(id)
		var longest time.Duration
		for i, check := range checks {
			next := until
			if i+1 < len(checks) {
				next = checks[i+1].startedAt
				waitFor(t, time.Minute, "a finished drift check", func() bool { return topo.planDone(check.planID) })
			}
			longest = max(longest, next.Sub(check.startedAt))
		}
		if len(checks) == 0 || longest > scaleInterval+2*time.Minute {
			t.Errorf("assignment %s: %d drift checks, longest gap %s", id, len(checks), longest.Round(time.Second))
			continue
		}
		t.Logf("  assignment %s: %d drift checks, longest gap %s", id, len(checks), longest.Round(time.Second))
	}
}
