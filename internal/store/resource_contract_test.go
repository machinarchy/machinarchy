package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

func TestManagedResourceContract(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) {
			t.Run("host revision and status", func(t *testing.T) { testResourceHost(t, newFixture(t, engine)) })
			t.Run("host name stays", func(t *testing.T) { testHostNameStays(t, newFixture(t, engine)) })
			t.Run("host-key observations and trust", func(t *testing.T) { testHostKeyTrust(t, newFixture(t, engine)) })
			t.Run("Access Profile revision isolation and outbox", func(t *testing.T) { testAccessProfile(t, newFixture(t, engine)) })
			t.Run("Access Profile audit trail", func(t *testing.T) { testAccessProfileAudit(t, newFixture(t, engine)) })
			t.Run("Access Profile delete races a Host binding it", func(t *testing.T) { testAccessProfileBindRace(t, newFixture(t, engine)) })
			t.Run("operation idempotency keys", func(t *testing.T) { testOperationIdempotencyKeys(t, newFixture(t, engine)) })
			t.Run("operation persistence and CAS", func(t *testing.T) { testResourceOperation(t, newFixture(t, engine)) })
			t.Run("operation target writes", func(t *testing.T) { testOperationTargetWrites(t, newFixture(t, engine)) })
			t.Run("operation output expiry", func(t *testing.T) { testOperationOutputExpiry(t, newFixture(t, engine)) })
			t.Run("operation approval", func(t *testing.T) { testOperationApproval(t, newFixture(t, engine)) })
			t.Run("detached targets", func(t *testing.T) { testDetachedTargets(t, newFixture(t, engine)) })
			t.Run("operation reads are consistent", func(t *testing.T) { testOperationReadConsistency(t, newFixture(t, engine)) })
			t.Run("listing and keyset pagination", func(t *testing.T) { testResourceListing(t, newFixture(t, engine)) })
			t.Run("run list within environments", func(t *testing.T) { testOperationListEnvironments(t, newFixture(t, engine)) })
			t.Run("transaction rollback", func(t *testing.T) { testResourceRollback(t, newFixture(t, engine)) })
			t.Run("outbox atomicity", func(t *testing.T) { testOutboxAtomicity(t, newFixture(t, engine)) })
			t.Run("outbox retry and crash recovery", func(t *testing.T) { testOutboxRecovery(t, newFixture(t, engine)) })
			t.Run("outbox refuses an event with an out-of-range schema version", func(t *testing.T) { testOutboxSchemaVersionRange(t, newFixture(t, engine)) })
			t.Run("resource lease fencing", func(t *testing.T) { testResourceLease(t, newFixture(t, engine)) })
			t.Run("stale lease holder after a release", func(t *testing.T) { testLeaseFenceAfterRelease(t, newFixture(t, engine)) })
		})
	}
}

func testAccessProfile(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspace := f.newWorkspace(t, "profiles")
	profile, first, err := resource.NewAccessProfile(workspace, "deploy", "SSH access", resource.AccessProfileSpec{
		Connector: resource.ConnectorSSH, Username: "deploy", Authentication: resource.AuthenticationPassword,
		Credential: resource.SecretReference{ID: "secret-credential", Version: 4}, Enabled: true,
	}, 1, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, first); err != nil {
		t.Fatal(err)
	}
	got, err := f.stores.ResourceProfiles.GetAccessProfile(ctx, workspace, profile.ID)
	if err != nil || got.CurrentRevision != 1 {
		t.Fatalf("profile=%+v err=%v", got, err)
	}
	if _, err = f.stores.ResourceProfiles.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{
		WorkspaceID:      workspace,
		ID:               profile.ID,
		ExpectedRevision: 1,
		Spec:             first.Spec,
		ActorID:          1,
		Now:              time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.stores.ResourceProfiles.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{
		WorkspaceID:      workspace,
		ID:               profile.ID,
		ExpectedRevision: 1,
		Spec:             first.Spec,
		ActorID:          1,
		Now:              time.Now(),
	}); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale profile update=%v", err)
	}
	rev1, err := f.stores.ResourceProfiles.GetAccessProfileRevision(ctx, workspace, profile.ID, 1)
	if err != nil || rev1.Spec.Credential.Version != 4 {
		t.Fatalf("immutable revision=%+v err=%v", rev1, err)
	}
	host, err := resource.NewHost(workspace, 0, "profile-host", nil, resource.HostSpec{AccessProfileID: profile.ID,
		AccessTarget: resource.HostAccessTarget{Endpoint: "host.example:22", Trust: []string{"SHA256:host-key"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	storedHost, err := f.stores.ResourceHosts.GetHost(ctx, workspace, host.Metadata.ID)
	if err != nil || storedHost.Spec.AccessTarget.Endpoint != host.Spec.AccessTarget.Endpoint || len(storedHost.Spec.AccessTarget.Trust) != 1 {
		t.Fatalf("persisted Host access target=%+v err=%v", storedHost, err)
	}
	keys, err := f.stores.ResourceProfiles.ListHostsByAccessProfile(ctx, workspace, profile.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("profile references=%v err=%v", keys, err)
	}
	if err = f.stores.ResourceProfiles.DeleteAccessProfile(ctx, workspace, profile.ID, 1, time.Now()); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("referenced profile deletion=%v", err)
	}
	if workspaceOther := f.newWorkspace(t, "other-profile-workspace"); workspaceOther == workspace {
		t.Fatal("workspace fixture reused identity")
	} else {
		foreignHost, createErr := resource.NewHost(workspaceOther, 0, "foreign-profile-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, time.Now())
		if createErr != nil {
			t.Fatal(createErr)
		}
		if createErr = f.stores.ResourceHosts.CreateHost(ctx, foreignHost); !errors.Is(createErr, resource.ErrAccessProfileNotFound) {
			t.Fatalf("cross-workspace profile assignment=%v", createErr)
		}
	}
	var events int
	db := f.raw(t)
	if err = db.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM outbox_events WHERE event_type=?`, `SELECT COUNT(*) FROM outbox_events WHERE event_type=$1`), eventing.AccessProfileChanged).Scan(&events); err != nil || events != 2 {
		t.Fatalf("profile outbox events=%d err=%v", events, err)
	}
}

func newManagedHost(t *testing.T, f *fixture, name string) *resource.Host {
	t.Helper()
	id, err := resource.NewHost(f.newWorkspace(t, "managed-"+name), 0, name, map[string]string{"tier": "test"}, resource.HostSpec{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// testHostNameStays: a Host keeps its name, so an update can never meet a name
// that is taken.
func testHostNameStays(t *testing.T, f *fixture) {
	ctx := context.Background()
	host := newManagedHost(t, f, "name-stays")
	taken, err := resource.NewHost(host.Metadata.WorkspaceID, 0, "name-taken", nil, resource.HostSpec{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []*resource.Host{host, taken} {
		if err := f.stores.ResourceHosts.CreateHost(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"name-taken", "name-free", ""} {
		if err := f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{WorkspaceID: host.Metadata.WorkspaceID,
			ID: host.Metadata.ID, ExpectedRevision: 1, Name: name, Now: time.Now()}); !errors.Is(err, resource.ErrInvalidResource) {
			t.Errorf("update to the name %q = %v, want ErrInvalidResource", name, err)
		}
	}
	got, err := f.stores.ResourceHosts.GetHost(ctx, host.Metadata.WorkspaceID, host.Metadata.ID)
	if err != nil || got.Metadata.Name != "name-stays" || got.Metadata.Revision != 1 {
		t.Fatalf("Host after refused updates = %+v, %v", got, err)
	}
}

func testResourceHost(t *testing.T, f *fixture) {
	ctx := context.Background()
	host := newManagedHost(t, f, "managed-edge")
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	got, err := f.stores.ResourceHosts.GetHost(ctx, host.Metadata.WorkspaceID, host.Metadata.ID)
	if err != nil || got.Metadata.Revision != 1 || got.Spec.Presence != resource.PresenceManaged {
		t.Fatalf("GetHost = %+v, %v", got, err)
	}
	if err := f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
		WorkspaceID:      host.Metadata.WorkspaceID,
		ID:               host.Metadata.ID,
		ExpectedRevision: 1,
		Name:             got.Metadata.Name,
		EnvironmentID:    0,
		Labels:           map[string]string{"tier": "changed"},
		Now:              time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
		WorkspaceID:        host.Metadata.WorkspaceID,
		ID:                 host.Metadata.ID,
		ExpectedRevision:   2,
		ExpectedGeneration: 1,
		Spec:               resource.HostSpec{Presence: resource.PresenceAbsent},
		Now:                time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	got, err = f.stores.ResourceHosts.GetHost(ctx, host.Metadata.WorkspaceID, host.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata.Generation != 2 || got.Metadata.Revision != 3 {
		t.Fatalf("updated versions = generation %d revision %d", got.Metadata.Generation, got.Metadata.Revision)
	}
	observeCtx := ctx
	if f.engine == "postgres" {
		lease, ok, err := f.stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{Kind: "host", WorkspaceID: host.Metadata.WorkspaceID,
			ID: string(host.Metadata.ID), Owner: "contract-test"}, time.Now(), time.Minute)
		if err != nil || !ok {
			t.Fatalf("acquire observation lease = %v, %v", ok, err)
		}
		observeCtx = resource.WithLeaseFence(ctx, lease.Fence())
	}
	if err := f.stores.ResourceHosts.ObserveHost(observeCtx, resource.ObserveHostCommand{
		WorkspaceID:        host.Metadata.WorkspaceID,
		ID:                 host.Metadata.ID,
		ExpectedGeneration: 2,
		Phase:              resource.HostDeleting,
		Now:                time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	got, err = f.stores.ResourceHosts.GetHost(ctx, host.Metadata.WorkspaceID, host.Metadata.ID)
	if err != nil || got.Status.ObservedGeneration != 2 || got.Status.Phase != resource.HostDeleting || got.Metadata.Revision != 4 {
		t.Fatalf("observed Host = %+v, %v", got, err)
	}
	if err := f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
		WorkspaceID:      host.Metadata.WorkspaceID,
		ID:               host.Metadata.ID,
		ExpectedRevision: 3,
		Name:             got.Metadata.Name,
		EnvironmentID:    0,
		Now:              time.Now(),
	}); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale update error = %v", err)
	}
	listed, err := f.stores.ResourceHosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: host.Metadata.WorkspaceID, Limit: 10})
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListHosts = %d, %v", len(listed), err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, tier := range []string{"concurrent-a", "concurrent-b"} {
		wg.Add(1)
		go func(tier string) {
			defer wg.Done()
			results <- f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
				WorkspaceID:      host.Metadata.WorkspaceID,
				ID:               host.Metadata.ID,
				ExpectedRevision: 4,
				Name:             got.Metadata.Name,
				EnvironmentID:    0,
				Labels:           map[string]string{"tier": tier},
				Now:              time.Now(),
			})
		}(tier)
	}
	wg.Wait()
	close(results)
	wins := 0
	for result := range results {
		if result == nil {
			wins++
		} else if !errors.Is(result, resource.ErrConflict) {
			t.Fatalf("concurrent update error = %v", result)
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent updates succeeded %d times, want exactly one", wins)
	}
	if err := f.stores.ResourceHosts.DeleteHost(ctx, host.Metadata.WorkspaceID, host.Metadata.ID, 3); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale delete error = %v", err)
	}
	if err := f.stores.ResourceHosts.DeleteHost(ctx, host.Metadata.WorkspaceID, host.Metadata.ID, 5); err != nil {
		t.Fatal(err)
	}
}

func testResourceOperation(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "operation-workspace")
	now := time.Now().UTC()
	profile, profileRevision, err := resource.NewAccessProfile(workspaceID, "operation-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "operation-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, profileRevision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(workspaceID, 0, "operation-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	hostID := host.Metadata.ID
	op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: hostID, HostGeneration: host.Metadata.Generation, DisplayName: "target", AccessProfileID: profile.ID, AccessProfileRevision: profileRevision.Revision}},
		Task:    resource.ExecTask([]string{"/usr/bin/printf", "hello"}, false, 30), Concurrency: 1,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	var encrypted string
	if err := f.stores.DB.QueryRowContext(ctx, f.pick("SELECT spec_encrypted FROM operations WHERE id = ?", "SELECT spec_encrypted FROM operations WHERE id = $1"), string(op.ID)).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "printf") {
		t.Fatal("Operation spec was persisted without encryption")
	}
	loaded, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil || loaded.Spec.Task.Argv()[0] != "/usr/bin/printf" {
		t.Fatalf("GetOperation = %+v, %v", loaded, err)
	}
	if err := loaded.Start(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := loaded.SetTargetState(hostID, resource.TargetRunning, nil); err != nil {
		t.Fatal(err)
	}
	if err := loaded.SetTargetState(hostID, resource.TargetSucceeded, &resource.TargetResult{ExitCode: intPtr(0), Output: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Finish(resource.OperationSucceeded, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, loaded, 1); err != nil {
		t.Fatal(err)
	}
	loaded, err = f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil || loaded.Status.State != resource.OperationSucceeded || loaded.Status.Targets[0].Result.Output != "hello" {
		t.Fatalf("persisted Operation = %+v, %v", loaded, err)
	}
	var encryptedOutput string
	if err := f.stores.DB.QueryRowContext(ctx, f.pick("SELECT output FROM operation_targets WHERE operation_id = ?", "SELECT output FROM operation_targets WHERE operation_id = $1"), string(op.ID)).Scan(&encryptedOutput); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encryptedOutput, "hello") {
		t.Fatal("Operation output was persisted without encryption")
	}
	stale, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	current, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := current.RequestCancel(now.Add(3 * time.Second)); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("finished cancel error = %v", err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, stale, 1); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale Operation update error = %v", err)
	}
}

func testResourceRollback(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "rollback-workspace")
	installFailingAuditTrigger(t, f)
	host, err := resource.NewHost(workspaceID, 0, "rollback-host", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	err = f.stores.ResourceHosts.CreateHost(ctx, host)
	if err == nil {
		t.Fatal("CreateHost unexpectedly passed failing audit trigger")
	}
	if _, err := f.stores.ResourceHosts.GetHost(ctx, workspaceID, host.Metadata.ID); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("Host after rolled-back transaction: %v", err)
	}
	var outboxCount int
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_events`).Scan(&outboxCount); err != nil || outboxCount != 0 {
		t.Fatalf("outbox rows after rollback = %d, %v", outboxCount, err)
	}
}

func testOutboxAtomicity(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "outbox-atomicity")
	if f.engine == "sqlite" {
		_, err := f.stores.DB.Exec(`CREATE TRIGGER fail_host_outbox BEFORE INSERT ON outbox_events WHEN NEW.event_type = 'machinarchy.host.created' BEGIN SELECT RAISE(ABORT, 'forced outbox failure'); END`)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		_, err := f.stores.DB.Exec(`CREATE FUNCTION fail_host_outbox_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_type = 'machinarchy.host.created' THEN RAISE EXCEPTION 'forced outbox failure'; END IF; RETURN NEW; END $$`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.stores.DB.Exec(`CREATE TRIGGER fail_host_outbox BEFORE INSERT ON outbox_events FOR EACH ROW EXECUTE FUNCTION fail_host_outbox_fn()`)
		if err != nil {
			t.Fatal(err)
		}
	}
	host, err := resource.NewHost(workspaceID, 0, "atomic-host", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err == nil {
		t.Fatal("Host creation unexpectedly committed despite outbox failure")
	}
	if _, err := f.stores.ResourceHosts.GetHost(ctx, workspaceID, host.Metadata.ID); !errors.Is(err, resource.ErrHostNotFound) {
		t.Fatalf("Host remained after outbox transaction failure: %v", err)
	}
	var events, audits int
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE target_type = 'resource_host'`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if events != 0 || audits != 0 {
		t.Fatalf("transaction left events=%d audit rows=%d after failure", events, audits)
	}
}

func testOutboxRecovery(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "outbox-workspace")
	now := time.Now().UTC()
	host, err := resource.NewHost(workspaceID, 0, "outbox-host", nil, resource.HostSpec{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
		WorkspaceID:        workspaceID,
		ID:                 host.Metadata.ID,
		ExpectedRevision:   1,
		ExpectedGeneration: 1,
		Spec:               resource.HostSpec{Presence: resource.PresenceAbsent},
		Now:                now.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	// The next change intentionally restores desired presence. The queue consumer
	// must treat the older deletion notice as only a key wake-up.
	if err := f.stores.ResourceHosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
		WorkspaceID:        workspaceID,
		ID:                 host.Metadata.ID,
		ExpectedRevision:   2,
		ExpectedGeneration: 2,
		Spec:               resource.HostSpec{Presence: resource.PresenceManaged},
		Now:                now.Add(2 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	keyPage, err := resource.HostKeyLister(f.stores.ResourceHosts).ListHostKeys(ctx, resource.HostKeyCursor{Limit: 20})
	if err != nil || len(keyPage) != 1 || keyPage[0].WorkspaceID != workspaceID || keyPage[0].ID != host.Metadata.ID {
		t.Fatalf("startup resync page = %+v, %v", keyPage, err)
	}
	first, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-a", now.Add(3*time.Second), 10*time.Second, 3)
	if err != nil || len(first) != 3 {
		t.Fatalf("first outbox claim = %d, %v", len(first), err)
	}
	if first[0].Attempt != 1 {
		t.Fatalf("first delivery attempt = %d, want 1", first[0].Attempt)
	}
	if first[0].Envelope.Type != eventing.HostCreated || first[0].Envelope.Subject.Generation != 1 {
		t.Fatalf("first envelope = %+v", first[0].Envelope)
	}
	if first[1].Envelope.Type != eventing.HostDeletionRequested || first[2].Envelope.Type != eventing.HostSpecChanged ||
		first[2].Envelope.Subject.Generation != 3 {
		t.Fatalf("ordered Host event facts = %+v", first)
	}
	// Simulate a relay crash after queue admission but before ACK. The lease
	// prevents immediate duplicate claim, then expiry makes delivery retryable.
	if claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-b", now.Add(4*time.Second), 10*time.Second, 1); err != nil || len(claimed) != 0 {
		t.Fatalf("claim before lease expiry = %d, %v", len(claimed), err)
	}
	retried, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-b", now.Add(14*time.Second), 10*time.Second, 3)
	if err != nil || len(retried) != 3 || retried[0].Envelope.ID != first[0].Envelope.ID {
		t.Fatalf("recovered outbox claim = %+v, %v", retried, err)
	}
	if retried[0].Attempt != 2 {
		t.Fatalf("recovered delivery attempt = %d, want 2", retried[0].Attempt)
	}
	if err := f.stores.Outbox.Retry(ctx, eventing.ConsumerControlManager, "manager-b", retried[0].Envelope.ID, now.Add(30*time.Second), "temporary"); err != nil {
		t.Fatal(err)
	}
	for _, event := range retried[1:] {
		if err := f.stores.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, "manager-b", event.Envelope.ID, now.Add(15*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-c", now.Add(20*time.Second), 10*time.Second, 1); err != nil || len(claimed) != 0 {
		t.Fatalf("claim before retry time = %d, %v", len(claimed), err)
	}
	ready, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-c", now.Add(31*time.Second), 10*time.Second, 10)
	if err != nil || len(ready) != 1 {
		t.Fatalf("claim due events = %d, %v", len(ready), err)
	}
	for _, event := range ready {
		if err := f.stores.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, "manager-c", event.Envelope.ID, now.Add(32*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-d", now.Add(time.Minute), 10*time.Second, 10); err != nil || len(claimed) != 0 {
		t.Fatalf("claim after ACK = %d, %v", len(claimed), err)
	}
	pruned, err := f.stores.Outbox.Prune(ctx, now.Add(8*24*time.Hour), 100)
	if err != nil || pruned != 3 {
		t.Fatalf("pruned delivered events = %d, %v", pruned, err)
	}
}

// The schema version of a stored event is checked after it is read: a value
// that does not fit uint16 must not be cut down to another version.
func testOutboxSchemaVersionRange(t *testing.T, f *fixture) {
	if f.engine == "postgres" {
		t.Skip("the column is SMALLINT: PostgreSQL cannot store a value over 32767")
	}
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "outbox-range-workspace")
	now := time.Now().UTC()
	host, err := resource.NewHost(workspaceID, 0, "range-host", nil, resource.HostSpec{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, `UPDATE outbox_events SET schema_version = 65537`); err != nil {
		t.Fatal(err)
	}
	if claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "manager-a", now.Add(time.Second), 10*time.Second, 10); err == nil {
		t.Fatalf("claimed %d events with schema version 65537 and no error", len(claimed))
	}
}

func testResourceLease(t *testing.T, f *fixture) {
	if f.engine != "postgres" {
		if _, ok, err := f.stores.ResourceLeases.AcquireResourceLease(context.Background(), resource.Lease{}, time.Now(), time.Second); !errors.Is(err, resource.ErrLeaseUnsupported) || ok {
			t.Fatalf("SQLite lease acquisition = %v, %v", ok, err)
		}
		return
	}
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "lease-workspace")
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	first, ok, err := f.stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{Kind: "host", WorkspaceID: workspaceID, ID: string(id), Owner: "manager-a"}, now, time.Second)
	if err != nil || !ok || first.Token != 1 {
		t.Fatalf("first lease = %+v, %v, %v", first, ok, err)
	}
	if _, ok, err := f.stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{Kind: "host", WorkspaceID: workspaceID, ID: string(id), Owner: "manager-b"}, now.Add(time.Millisecond), time.Second); err != nil || ok {
		t.Fatalf("contended lease acquired = %v, %v", ok, err)
	}
	renewed, ok, err := f.stores.ResourceLeases.RenewResourceLease(ctx, first, now.Add(100*time.Millisecond), time.Second)
	if err != nil || !ok || renewed.Token != first.Token {
		t.Fatalf("renew lease = %+v, %v, %v", renewed, ok, err)
	}
	second, ok, err := f.stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{Kind: "host", WorkspaceID: workspaceID, ID: string(id), Owner: "manager-b"}, now.Add(2*time.Second), time.Second)
	if err != nil || !ok || second.Token != first.Token+1 {
		t.Fatalf("expired lease takeover = %+v, %v, %v", second, ok, err)
	}
	if _, ok, err := f.stores.ResourceLeases.RenewResourceLease(ctx, first, now.Add(2*time.Second), time.Second); err != nil || ok {
		t.Fatalf("stale lease renewal = %v, %v", ok, err)
	}
	if err := f.stores.ResourceLeases.ReleaseResourceLease(ctx, second); err != nil {
		t.Fatal(err)
	}
}

// testLeaseFenceAfterRelease: a release deletes the row, so the next lease
// starts at the first token again. A holder that expired before has that token
// too and must still be refused, also when nobody holds the lease.
func testLeaseFenceAfterRelease(t *testing.T, f *fixture) {
	if f.engine != "postgres" {
		return // SQLite has no leases
	}
	ctx := context.Background()
	host := newManagedHost(t, f, "stale-holder")
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	ws, id := host.Metadata.WorkspaceID, host.Metadata.ID
	acquire := func(owner string, now time.Time) resource.Lease {
		t.Helper()
		lease, ok, err := f.stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{Kind: "host", WorkspaceID: ws, ID: string(id), Owner: owner}, now, time.Minute)
		if err != nil || !ok {
			t.Fatalf("%s acquires = %v, %v", owner, ok, err)
		}
		return lease
	}
	observe := func(lease resource.Lease) error {
		return f.stores.ResourceHosts.ObserveHost(resource.WithLeaseFence(ctx, lease.Fence()), resource.ObserveHostCommand{
			WorkspaceID: ws, ID: id, ExpectedGeneration: 1, Phase: resource.HostPending, Now: time.Now()})
	}
	release := func(lease resource.Lease) {
		t.Helper()
		if err := f.stores.ResourceLeases.ReleaseResourceLease(ctx, lease); err != nil {
			t.Fatal(err)
		}
	}
	a := acquire("manager-a", time.Now().Add(-2*time.Minute)) // expired a minute ago
	b := acquire("manager-b", time.Now())
	if err := observe(a); !errors.Is(err, resource.ErrLeaseRequired) {
		t.Fatalf("A writes while B holds the lease = %v", err)
	}
	release(b)
	if err := observe(a); !errors.Is(err, resource.ErrLeaseRequired) {
		t.Fatalf("A writes after B released = %v", err)
	}
	c := acquire("manager-c", time.Now())
	if c.Token != a.Token {
		t.Fatalf("tokens of A and C = %d and %d; the case needs them equal", a.Token, c.Token)
	}
	if err := observe(a); !errors.Is(err, resource.ErrLeaseRequired) {
		t.Fatalf("A writes while C holds the lease = %v", err)
	}
	release(a) // must not take the lease from C
	nobody := c.Fence()
	nobody.Owner = ""
	if err := f.stores.ResourceHosts.ObserveHost(resource.WithLeaseFence(ctx, nobody), resource.ObserveHostCommand{
		WorkspaceID: ws, ID: id, ExpectedGeneration: 1, Phase: resource.HostPending, Now: time.Now()}); !errors.Is(err, resource.ErrLeaseRequired) {
		t.Fatalf("a fence without an owner writes = %v", err)
	}
	if err := observe(c); err != nil {
		t.Fatalf("C writes = %v", err)
	}
}

func installFailingAuditTrigger(t *testing.T, f *fixture) {
	t.Helper()
	if f.engine == "sqlite" {
		_, err := f.stores.DB.Exec(`CREATE TRIGGER fail_resource_audit BEFORE INSERT ON audit_events WHEN NEW.target_type = 'resource_host' BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END`)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	_, err := f.stores.DB.Exec(`CREATE FUNCTION fail_resource_audit_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.target_type = 'resource_host' THEN RAISE EXCEPTION 'forced audit failure'; END IF; RETURN NEW; END $$`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.stores.DB.Exec(`CREATE TRIGGER fail_resource_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_resource_audit_fn()`)
	if err != nil {
		t.Fatal(err)
	}
}

func intPtr(value int) *int { return &value }

// testOperationTargetWrites covers AUDIT Q-02 and Q-03: target outcomes are
// recorded per row without bumping the Operation revision, terminal targets
// are final, and an Operation-level update holding an older view (such as a
// cancellation racing a completion) can neither move a target backwards nor
// overwrite a stored result.
func testOperationTargetWrites(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "target-workspace")
	now := time.Now().UTC()
	profile, profileRevision, err := resource.NewAccessProfile(workspaceID, "target-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "target-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, profileRevision); err != nil {
		t.Fatal(err)
	}
	var targets []resource.OperationTargetSpec
	var hostIDs []resource.ID
	for i := range 3 {
		host, err := resource.NewHost(workspaceID, 0, fmt.Sprintf("target-host-%d", i), nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		hostIDs = append(hostIDs, host.Metadata.ID)
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: profileRevision.Revision})
	}
	op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
		Targets: targets, Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	// A target cannot be written before the Operation runs.
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      hostIDs[0],
		State:       resource.TargetRunning,
	}); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("target write on a queued Operation: %v, want ErrOperationFinished", err)
	}
	started, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = started.Start(now); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, started, 1); err != nil {
		t.Fatal(err)
	}
	if state, err := f.stores.Operations.GetOperationState(ctx, workspaceID, op.ID); err != nil || state != resource.OperationRunning {
		t.Fatalf("GetOperationState = %q, %v", state, err)
	}

	// A cancellation request is computed from this (soon stale) view.
	stale, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	revision := stale.Revision

	exit := 0
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      hostIDs[0],
		State:       resource.TargetRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      hostIDs[0],
		State:       resource.TargetSucceeded,
		Result:      &resource.TargetResult{ExitCode: &exit, Stdout: "up 3 days"},
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      hostIDs[1],
		State:       resource.TargetFailed,
		Result:      &resource.TargetResult{ErrorClass: "remote_execution_failed"},
	}); err != nil {
		t.Fatal(err)
	}
	// Terminal targets are final.
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      hostIDs[0],
		State:       resource.TargetFailed,
	}); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("overwrite of a terminal target: %v, want ErrOperationFinished", err)
	}
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID + 1000,
		OperationID: op.ID,
		HostID:      hostIDs[2],
		State:       resource.TargetFailed,
	}); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("cross-workspace target write: %v, want ErrOperationNotFound", err)
	}

	loaded, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Revision != revision {
		t.Fatalf("target writes bumped the Operation revision %d -> %d", revision, loaded.Revision)
	}
	if loaded.Status.Targets[0].State != resource.TargetSucceeded || loaded.Status.Targets[0].Result.Stdout != "up 3 days" ||
		loaded.Status.Targets[1].State != resource.TargetFailed || loaded.Status.Targets[2].State != resource.TargetPending {
		t.Fatalf("targets after per-target writes: %+v", loaded.Status.Targets)
	}

	// The stale view still has targets 0 and 1 as Pending. Writing it back
	// (as a racing cancellation would) must not resurrect them.
	if err = stale.RequestCancel(now); err != nil {
		t.Fatal(err)
	}
	if err = stale.SetTargetState(hostIDs[0], resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, stale, revision); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale update over a completed target: %v, want ErrConflict", err)
	}
	// A fresh cancellation that leaves targets untouched succeeds and writes no target rows.
	fresh, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = fresh.RequestCancel(now); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, fresh, revision); err != nil {
		t.Fatalf("fresh cancellation: %v", err)
	}
	final, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.Status.State != resource.OperationCancelRequested || final.Status.Targets[0].Result.Stdout != "up 3 days" {
		t.Fatalf("after cancellation: state=%s targets=%+v", final.Status.State, final.Status.Targets)
	}
	// Targets can still be completed while cancellation is pending.
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      hostIDs[2],
		State:       resource.TargetCancelled,
		Result:      &resource.TargetResult{ErrorClass: "cancelled"},
	}); err != nil {
		t.Fatalf("completing a target during cancellation: %v", err)
	}
}

// testResourceListing covers the B8a list queries: keyset pages, filters and
// target counts, on both dialects.
func testResourceListing(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "listing")
	other := f.newWorkspace(t, "listing-other")
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(workspaceID, "list-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "list-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	var hosts []*resource.Host
	for i := range 5 {
		host, err := resource.NewHost(workspaceID, 0, fmt.Sprintf("list-host-%d", i), map[string]string{"tier": "web"}, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, host)
	}
	foreign, err := resource.NewHost(other, 0, "foreign", nil, resource.HostSpec{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, foreign); err != nil {
		t.Fatal(err)
	}

	// Hosts: two-item keyset pages cover all five exactly once, in ID order.
	seen := map[resource.ID]bool{}
	var after resource.ID
	for page := 0; ; page++ {
		got, err := f.stores.ResourceHosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: workspaceID, After: after, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for i, host := range got {
			if seen[host.Metadata.ID] || host.Metadata.WorkspaceID != workspaceID || (i > 0 && got[i-1].Metadata.ID >= host.Metadata.ID) {
				t.Fatalf("page %d returned %s out of order, twice, or from another workspace", page, host.Metadata.ID)
			}
			seen[host.Metadata.ID] = true
		}
		if len(got) < 2 {
			break
		}
		after = got[len(got)-1].Metadata.ID
	}
	if len(seen) != 5 {
		t.Fatalf("paged through %d hosts, want 5", len(seen))
	}
	if got, err := f.stores.ResourceHosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: workspaceID, Phase: resource.HostDeleting}); err != nil || len(got) != 0 {
		t.Fatalf("phase filter = %d hosts, %v", len(got), err)
	}

	// Access Profiles: deleted ones are hidden.
	if got, err := f.stores.ResourceProfiles.ListAccessProfiles(ctx, workspaceID, "", 10); err != nil || len(got) != 1 || got[0].ID != profile.ID {
		t.Fatalf("ListAccessProfiles = %+v, %v", got, err)
	}

	// Operations: newest first, cursor pages, host filter and target counts.
	var ops []*resource.Operation
	for i := range 3 {
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{{HostID: hosts[i].Metadata.ID, HostGeneration: hosts[i].Metadata.Generation,
				DisplayName: hosts[i].Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}},
			Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		ops = append(ops, op)
	}
	first, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, Limit: 2})
	if err != nil || len(first) != 2 || first[0].ID != ops[2].ID || first[1].ID != ops[1].ID {
		t.Fatalf("first Operation page = %+v, %v", first, err)
	}
	if first[0].Targets[resource.TargetPending] != 1 || first[0].State != resource.OperationQueued {
		t.Fatalf("summary = %+v, want one pending target", first[0])
	}
	rest, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, After: first[1].Cursor, Limit: 2})
	if err != nil || len(rest) != 1 || rest[0].ID != ops[0].ID {
		t.Fatalf("second Operation page = %+v, %v", rest, err)
	}
	byHost, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, HostID: hosts[1].Metadata.ID})
	if err != nil || len(byHost) != 1 || byHost[0].ID != ops[1].ID {
		t.Fatalf("host filter = %+v, %v", byHost, err)
	}
	// The retries of a run are found by its ID, in its workspace only.
	retrySpec := ops[0].Spec
	retrySpec.RetryOf = ops[0].ID
	retry, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, retrySpec, now.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.CreateOperation(ctx, retry); err != nil {
		t.Fatal(err)
	}
	retries, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, RetryOf: ops[0].ID})
	if err != nil || len(retries) != 1 || retries[0].ID != retry.ID {
		t.Fatalf("retryOf filter = %+v, %v", retries, err)
	}
	if got, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: other, RetryOf: ops[0].ID}); err != nil || len(got) != 0 {
		t.Fatalf("other workspace sees %d retries, %v", len(got), err)
	}
	if got, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: other}); err != nil || len(got) != 0 {
		t.Fatalf("other workspace sees %d Operations, %v", len(got), err)
	}
	if _, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, After: "!!"}); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("bad cursor error = %v", err)
	}
	// Several states keep the runs in any of them.
	held, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, ops[0].Spec, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = held.RequireApproval(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.CreateOperation(ctx, held); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		states []resource.OperationState
		want   int
	}{
		{[]resource.OperationState{resource.OperationFailed}, 0},
		{[]resource.OperationState{resource.OperationPendingApproval}, 1},
		{[]resource.OperationState{resource.OperationFailed, resource.OperationPendingApproval}, 1},
		{[]resource.OperationState{resource.OperationQueued, resource.OperationPendingApproval}, 5},
	} {
		got, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, States: c.states})
		if err != nil || len(got) != c.want {
			t.Fatalf("states %v = %d Operations, %v; want %d", c.states, len(got), err, c.want)
		}
	}
}

// testOperationListEnvironments covers the environment filter of the run list:
// a run is listed only when all its Hosts exist and are in a listed one.
func testOperationListEnvironments(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "listing-environments")
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(workspaceID, "list-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "list-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	environments := map[string]int{"none": 0}
	hosts := map[string]*resource.Host{}
	for _, name := range []string{"staging", "test", "production"} {
		environment := &domain.Environment{WorkspaceID: workspaceID, Name: name}
		if err := f.stores.Environments.CreateEnvironment(ctx, environment); err != nil {
			t.Fatal(err)
		}
		environments[name] = environment.ID
	}
	for _, name := range []string{"staging", "test", "production", "none"} {
		host, err := resource.NewHost(workspaceID, environments[name], "env-"+name, nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		hosts[name] = host
	}
	runs := map[string]resource.ID{}
	for i, names := range [][]string{{"staging"}, {"production"}, {"staging", "production"}, {"staging", "test"}, {"none"}, {"staging", "none"}, {"test"}} {
		var targets []resource.OperationTargetSpec
		for _, name := range names {
			targets = append(targets, resource.OperationTargetSpec{HostID: hosts[name].Metadata.ID,
				HostGeneration: hosts[name].Metadata.Generation, DisplayName: name,
				AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision})
		}
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
			Targets: targets, Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		runs[strings.Join(names, "+")] = op.ID
	}
	// check pages by one, so a hidden run between two visible ones would show.
	check := func(what string, listed []int, want ...string) {
		t.Helper()
		filter := resource.OperationListFilter{WorkspaceID: workspaceID, Environments: listed, Limit: 1}
		for _, name := range want {
			got, err := f.stores.Operations.ListOperations(ctx, filter)
			if err != nil || len(got) != 1 || got[0].ID != runs[name] {
				t.Fatalf("%s: page = %+v, %v; want the run on %s", what, got, err, name)
			}
			filter.After = got[0].Cursor
		}
		if got, err := f.stores.Operations.ListOperations(ctx, filter); err != nil || len(got) != 0 {
			t.Fatalf("%s: page after the last = %+v, %v; want none", what, got, err)
		}
	}
	staging, test := environments["staging"], environments["test"]
	check("no filter", nil, "test", "staging+none", "none", "staging+test", "staging+production", "production", "staging")
	check("empty list", []int{})
	check("one environment", []int{staging}, "staging")
	check("two environments", []int{staging, test}, "test", "staging+test", "staging")
	check("environment 0", []int{0})

	// The other filters still hold beside it.
	got, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID,
		Environments: []int{staging, test}, HostID: hosts["staging"].Metadata.ID, States: []resource.OperationState{resource.OperationQueued}})
	if err != nil || len(got) != 2 || got[0].ID != runs["staging+test"] || got[0].Targets[resource.TargetPending] != 2 {
		t.Fatalf("with host and state = %+v, %v", got, err)
	}
	other := f.newWorkspace(t, "listing-environments-other")
	if got, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: other, Environments: []int{staging}}); err != nil || len(got) != 0 {
		t.Fatalf("other workspace = %+v, %v; want none", got, err)
	}
}

// testHostKeyTrust covers observed_host_keys (managed_hosts) and the
// audited, evented TrustHostKeys write on both engines.
func testHostKeyTrust(t *testing.T, f *fixture) {
	ctx := context.Background()
	host := newManagedHost(t, f, "host-keys")
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	ws, id := host.Metadata.WorkspaceID, host.Metadata.ID
	observeCtx := ctx
	if f.engine == "postgres" {
		lease, ok, err := f.stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{Kind: "host", WorkspaceID: ws,
			ID: string(id), Owner: "contract-test"}, time.Now(), time.Minute)
		if err != nil || !ok {
			t.Fatalf("acquire observation lease = %v, %v", ok, err)
		}
		observeCtx = resource.WithLeaseFence(ctx, lease.Fence())
	}
	const fpA, fpB = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	seen := time.Now().UTC().Truncate(time.Microsecond)
	keys := []resource.ObservedHostKey{
		{Algorithm: "ssh-ed25519", Fingerprint: fpA, FirstSeenAt: seen, LastSeenAt: seen},
		{Algorithm: "ecdsa-sha2-nistp256", Fingerprint: fpB, FirstSeenAt: seen, LastSeenAt: seen},
	}
	if err := f.stores.ResourceHosts.ObserveHost(observeCtx, resource.ObserveHostCommand{
		WorkspaceID:        ws,
		ID:                 id,
		ExpectedGeneration: 1,
		Phase:              resource.HostActive,
		Keys:               keys,
		Now:                time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := f.stores.ResourceHosts.GetHost(ctx, ws, id)
	if err != nil || len(got.Status.ObservedHostKeys) != 2 || got.Status.ObservedHostKeys[1].Fingerprint != fpB ||
		!got.Status.ObservedHostKeys[0].LastSeenAt.Equal(seen) {
		t.Fatalf("observed keys = %+v, %v", got.Status.ObservedHostKeys, err)
	}
	// nil keeps the stored observation.
	if err := f.stores.ResourceHosts.ObserveHost(observeCtx, resource.ObserveHostCommand{
		WorkspaceID:        ws,
		ID:                 id,
		ExpectedGeneration: 1,
		Phase:              resource.HostActive,
		Now:                time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.stores.ResourceHosts.GetHost(ctx, ws, id); len(got.Status.ObservedHostKeys) != 2 {
		t.Fatalf("an observation without keys dropped them: %+v", got.Status.ObservedHostKeys)
	}

	if err := f.stores.ResourceHosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{
		WorkspaceID:      ws,
		ID:               id,
		ExpectedRevision: got.Metadata.Revision - 1,
		Fingerprints:     []string{fpA},
		Replace:          false,
		Source:           "owner",
		Now:              time.Now(),
	}); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale revision = %v", err)
	}
	if err := f.stores.ResourceHosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{
		WorkspaceID:      ws,
		ID:               id,
		ExpectedRevision: got.Metadata.Revision,
		Fingerprints:     []string{fpA, fpB},
		Replace:          false,
		Source:           "owner",
		Now:              time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	trusted, err := f.stores.ResourceHosts.GetHost(ctx, ws, id)
	if err != nil || strings.Join(trusted.Spec.AccessTarget.Trust, ",") != fpA+","+fpB || trusted.Metadata.Generation != got.Metadata.Generation+1 {
		t.Fatalf("trusted host = %+v, %v", trusted, err)
	}
	if err := f.stores.ResourceHosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{
		WorkspaceID:      ws,
		ID:               id,
		ExpectedRevision: trusted.Metadata.Revision,
		Fingerprints:     []string{fpB},
		Replace:          false,
		Source:           "owner",
		Now:              time.Now(),
	}); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("changing trust without replace = %v", err)
	}
	if err := f.stores.ResourceHosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{
		WorkspaceID:      ws,
		ID:               id,
		ExpectedRevision: trusted.Metadata.Revision,
		Fingerprints:     []string{fpB},
		Replace:          true,
		Source:           "owner",
		Now:              time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	var audits, events int
	if err := f.stores.DB.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM audit_events WHERE action = ? AND target_id = ?`,
		`SELECT COUNT(*) FROM audit_events WHERE action = $1 AND target_id = $2`), "resource_host.host_key_trusted", string(id)).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("trust audit rows = %d, %v", audits, err)
	}
	if err := f.stores.DB.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM outbox_events WHERE event_type = ? AND subject_id = ? AND payload LIKE '%host-keys-trusted%'`,
		`SELECT COUNT(*) FROM outbox_events WHERE event_type = $1 AND subject_id = $2 AND payload::text LIKE '%host-keys-trusted%'`), eventing.HostSpecChanged, string(id)).Scan(&events); err != nil || events != 2 {
		t.Fatalf("trust outbox events = %d, %v", events, err)
	}
}

// testDetachedTargets covers the detached-execution
// store methods on both engines.
func testDetachedTargets(t *testing.T, f *fixture) {
	ctx := context.Background()
	detached, ok := f.stores.Operations.(resource.DetachedTargetRepository)
	if !ok {
		t.Fatal("the Operation store does not implement DetachedTargetRepository")
	}
	workspaceID := f.newWorkspace(t, "detached-workspace")
	now := time.Now().UTC()
	profile, profileRevision, err := resource.NewAccessProfile(workspaceID, "detached-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "detached-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, profileRevision); err != nil {
		t.Fatal(err)
	}
	var targets []resource.OperationTargetSpec
	for i := range 2 {
		host, err := resource.NewHost(workspaceID, 0, fmt.Sprintf("detached-host-%d", i), nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: profileRevision.Revision})
	}
	op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{Targets: targets,
		Task: resource.ExecTask([]string{"sleep", "3600"}, true, 7200), Concurrency: 2}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	handle := resource.LaunchHandle{Mode: "setsid", PID: 4242, Endpoint: "10.0.0.1:22", LaunchedAt: now, Deadline: now.Add(2 * time.Hour)}
	first, second := targets[0].HostID, targets[1].HostID
	if err := detached.RecordTargetLaunch(ctx, workspaceID, op.ID, first, handle); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("launch on a queued Operation = %v, want ErrOperationFinished", err)
	}
	expected := op.Revision
	if err := op.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
		t.Fatal(err)
	}
	if err := detached.RecordTargetLaunch(ctx, workspaceID, op.ID, first, handle); err != nil {
		t.Fatal(err)
	}
	// Recording again (a confirmed handle replacing an unconfirmed one) is allowed.
	if err := detached.RecordTargetLaunch(ctx, workspaceID, op.ID, first, handle); err != nil {
		t.Fatal(err)
	}
	var live resource.LiveOutput
	live.Stdout.Apply(0, 11, []byte("hello\nworld"))
	live.Polls = 3
	if err := detached.UpdateTargetLive(ctx, workspaceID, op.ID, first, live); err != nil {
		t.Fatal(err)
	}
	if err := detached.UpdateTargetLive(ctx, workspaceID, op.ID, second, live); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("progress for a target that is not running = %v", err)
	}
	listed, err := detached.ListDetachedTargets(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	var found *resource.DetachedTarget
	for i := range listed {
		if listed[i].OperationID == op.ID {
			if found != nil {
				t.Fatal("a pending target without a launch was listed")
			}
			found = &listed[i]
		}
	}
	if found == nil || found.HostID != first || found.Launch.PID != 4242 || found.Unreadable || found.Live.Polls != 0 || found.AccessProfileRevision != profileRevision.Revision {
		t.Fatalf("listed detached target = %+v", found)
	}
	progress, err := detached.GetTargetLive(ctx, workspaceID, op.ID, first)
	if err != nil || progress.Polls != 3 || string(progress.Stdout.Head) != "hello\nworld" {
		t.Fatalf("progress = %+v, %v", progress, err)
	}
	if _, err := detached.GetTargetLive(ctx, workspaceID+1, op.ID, first); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("progress read from another workspace = %v", err)
	}
	if _, err := detached.GetTargetLive(ctx, workspaceID, op.ID, second); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("progress of a target that is not running = %v", err)
	}
	testUnreadableDetached(t, f, detached, workspaceID, op.ID, first, handle, live)
	testRefreshOperation(t, f, workspaceID, op.ID, first, handle, live)
	var stored string
	if err := f.stores.DB.QueryRowContext(ctx, f.pick(`SELECT live FROM operation_targets WHERE host_id = ?`, `SELECT live FROM operation_targets WHERE host_id = $1`), string(first)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "hello") {
		t.Fatal("live output is stored in plain text")
	}
	got, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil || got.Status.Targets[0].Launch == nil && got.Status.Targets[1].Launch == nil {
		t.Fatalf("GetOperation lost the launch handle: %+v, %v", got, err)
	}
	// A terminal state stores the result and keeps the handle and the capture
	// (the output endpoint reads it by offset).
	code := 0
	if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: op.ID,
		HostID:      first,
		State:       resource.TargetLost,
		Result:      &resource.TargetResult{ExitCode: &code, Stdout: "partial\n", StdoutBytes: 9000, Truncated: true, ErrorClass: "supervisor_lost"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err = f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range got.Status.Targets {
		if target.Spec.HostID != first {
			continue
		}
		if target.State != resource.TargetLost || target.Live == nil || target.Launch == nil ||
			target.Result.Stdout != "partial\n" || target.Result.StdoutBytes != 9000 || !target.Result.Truncated {
			t.Fatalf("lost target = %+v, result %+v", target, target.Result)
		}
	}
	if err := detached.RecordTargetLaunch(ctx, workspaceID, op.ID, first, handle); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("launch over a terminal target = %v", err)
	}
	if err := detached.UpdateTargetLive(ctx, workspaceID, op.ID, first, live); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("progress for a terminal target = %v", err)
	}
}

// testUnreadableDetached spoils the stored progress and then the handle of a
// running target, and puts both back.
func testUnreadableDetached(t *testing.T, f *fixture, detached resource.DetachedTargetRepository, workspaceID domain.WorkspaceID, opID, hostID resource.ID,
	handle resource.LaunchHandle, live resource.LiveOutput) {
	t.Helper()
	ctx := context.Background()
	spoil := func(column, value string) {
		t.Helper()
		if _, err := f.stores.DB.ExecContext(ctx, f.pick(`UPDATE operation_targets SET `+column+` = ? WHERE operation_id = ? AND host_id = ?`,
			`UPDATE operation_targets SET `+column+` = $1 WHERE operation_id = $2 AND host_id = $3`), value, string(opID), string(hostID)); err != nil {
			t.Fatal(err)
		}
	}
	listed := func() resource.DetachedTarget {
		t.Helper()
		targets, err := detached.ListDetachedTargets(ctx, 100)
		if err != nil {
			t.Fatalf("one unreadable target stops the list: %v", err)
		}
		for _, target := range targets {
			if target.OperationID == opID && target.HostID == hostID {
				return target
			}
		}
		t.Fatal("the unreadable target is not listed")
		return resource.DetachedTarget{}
	}
	spoil("live", "spoiled-content")
	if target := listed(); target.Unreadable || !target.Launch.Deadline.Equal(handle.Deadline) {
		t.Fatalf("a listing opens no progress: %+v", target)
	}
	if _, err := detached.GetTargetLive(ctx, workspaceID, opID, hostID); !errors.Is(err, resource.ErrTargetUnreadable) || strings.Contains(err.Error(), "spoiled") {
		t.Fatalf("unreadable progress = %v", err)
	}
	spoil("launch", `{"pid": "spoiled-content"}`)
	if target := listed(); !target.Unreadable || target.Launch.LaunchedAt.IsZero() || target.Launch.Deadline.Sub(target.Launch.LaunchedAt) != resource.MaxDetachedTimeoutSeconds*time.Second {
		t.Fatalf("target with an unreadable handle = %+v", target)
	}
	if err := detached.RecordTargetLaunch(ctx, workspaceID, opID, hostID, handle); err != nil {
		t.Fatal(err)
	}
	if err := detached.UpdateTargetLive(ctx, workspaceID, opID, hostID, live); err != nil {
		t.Fatal(err)
	}
}

// testRefreshOperation: a refresh opens the output only of targets that
// changed, and always gives what GetOperation gives.
func testRefreshOperation(t *testing.T, f *fixture, workspaceID domain.WorkspaceID, opID, hostID resource.ID, handle resource.LaunchHandle, live resource.LiveOutput) {
	t.Helper()
	ctx := context.Background()
	refresh := func(previous *resource.OperationView) *resource.OperationView {
		t.Helper()
		view, err := f.stores.Operations.RefreshOperation(ctx, workspaceID, opID, previous)
		if err != nil {
			t.Fatal(err)
		}
		want, err := f.stores.Operations.GetOperation(ctx, workspaceID, opID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(view.Operation, want) || len(view.Versions) != len(want.Status.Targets) {
			t.Fatalf("refreshed Operation = %+v\nwant %+v", view.Operation, want)
		}
		return view
	}
	view := refresh(nil)
	if again := refresh(view); !reflect.DeepEqual(again.Versions, view.Versions) {
		t.Fatalf("versions moved without a change: %q, then %q", view.Versions, again.Versions)
	}
	// The same progress stored again counts as a change: only its owner knows.
	if err := f.stores.Operations.UpdateTargetLive(ctx, workspaceID, opID, hostID, live); err != nil {
		t.Fatal(err)
	}
	live.Stdout.Apply(live.Stdout.Next, live.Stdout.Next+5, []byte("\nmore"))
	if err := f.stores.Operations.UpdateTargetLive(ctx, workspaceID, opID, hostID, live); err != nil {
		t.Fatal(err)
	}
	next := refresh(view)
	if reflect.DeepEqual(next.Versions, view.Versions) {
		t.Fatal("new progress left the versions as they were")
	}
	// The stored value cannot be opened any more, but its end is unchanged: a
	// refresh that opened it would fail.
	spoil := f.pick(`UPDATE operation_targets SET live = 'x' || substr(live, 2) WHERE operation_id = ? AND host_id = ?`,
		`UPDATE operation_targets SET live = 'x' || substr(live, 2) WHERE operation_id = $1 AND host_id = $2`)
	if _, err := f.stores.DB.ExecContext(ctx, spoil, string(opID), string(hostID)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.Operations.RefreshOperation(ctx, workspaceID, opID, next); err != nil {
		t.Fatalf("a refresh opened output that did not change: %v", err)
	}
	if _, err := f.stores.Operations.RefreshOperation(ctx, workspaceID, opID, nil); err == nil {
		t.Fatal("the spoiled output was not opened by a first read")
	}
	if _, err := f.stores.Operations.RefreshOperation(ctx, workspaceID+1, opID, nil); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("refresh from another workspace = %v", err)
	}
	if _, err := f.stores.Operations.RefreshOperation(ctx, workspaceID+1, opID, next); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("refresh with a view of another workspace = %v", err)
	}
	if err := f.stores.Operations.UpdateTargetLive(ctx, workspaceID, opID, hostID, live); err != nil {
		t.Fatal(err)
	}
	handle.PID++
	if err := f.stores.Operations.RecordTargetLaunch(ctx, workspaceID, opID, hostID, handle); err != nil {
		t.Fatal(err)
	}
	refresh(next)
}

// testOperationReadConsistency: GetOperation must never see an Operation row
// and target rows from different moments. Found in Phase 13B, where it read
// "Queued" with a target a worker had already started and failed validation.
func testOperationReadConsistency(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "consistency")
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(workspaceID, "consistency", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "s", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	var targets []resource.OperationTargetSpec
	for i := range 3 {
		host, err := resource.NewHost(workspaceID, 0, fmt.Sprintf("consistency-%d", i), nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision})
	}
	for round := range 40 {
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{Targets: targets,
			Task: resource.ExecTask([]string{"true"}, false, 30), Concurrency: 3}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		const readers = 4
		readErrs := make(chan error, readers)
		for range readers {
			go func() {
				for {
					select {
					case <-done:
						readErrs <- nil
						return
					default:
					}
					if _, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID); err != nil {
						readErrs <- fmt.Errorf("round %d: %w", round, err)
						return
					}
				}
			}()
		}
		expected := op.Revision
		if err := op.Start(time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
			t.Fatal(err)
		}
		for _, target := range targets {
			if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
				WorkspaceID: workspaceID,
				OperationID: op.ID,
				HostID:      target.HostID,
				State:       resource.TargetRunning,
			}); err != nil {
				t.Fatal(err)
			}
		}
		close(done)
		for range readers {
			if err := <-readErrs; err != nil {
				t.Fatalf("a concurrent GetOperation failed: %v", err)
			}
		}
	}
}
