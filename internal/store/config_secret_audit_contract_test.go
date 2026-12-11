package store_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
	configstore "github.com/machinarchy/machinarchy/internal/store/runtimeconfig"
	secretstore "github.com/machinarchy/machinarchy/internal/store/secrets"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const (
	auditSecretID   = "managed-secret-1"
	auditSecretName = "do-not-record-this-name"
	auditNote       = "do-not-record-this-note"
	auditWrapped    = "do-not-record-this-wrapped-key"
	auditCiphertext = "do-not-record-this-ciphertext"
)

func auditSecretVersion(version uint64, actor int) secrets.StoredVersion {
	return secrets.StoredVersion{
		Version: secrets.Version{Ref: secrets.Ref{ID: auditSecretID, Version: version, WorkspaceID: 1}, CreatedAt: time.Now().UTC(), CreatedBy: actor},
		Ciphertext: secrets.Ciphertext{KeyID: "key-a", AADVersion: 1, DataAADKeyID: "key-a",
			WrappedDEK: []byte(auditWrapped), Value: []byte(auditCiphertext)},
	}
}

func auditSecretMetadata() secrets.Metadata {
	now := time.Now().UTC()
	return secrets.Metadata{ID: auditSecretID, Name: auditSecretName, Purpose: secrets.PurposeSSHCredential,
		CurrentVersion: 1, CreatedAt: now, UpdatedAt: now}
}

func auditRewrap(wrapped []byte) secrets.Rewrap {
	return secrets.Rewrap{Ref: secrets.Ref{ID: auditSecretID, Version: 2, WorkspaceID: 1}, OldKeyID: "key-a",
		Ciphertext: secrets.Ciphertext{KeyID: "key-b", AADVersion: 3, WrappedDEK: wrapped, Value: []byte(auditCiphertext)}}
}

// Runtime-configuration and secret changes join the hash chain (ADR-083).
func testManagementAudit(t *testing.T, f *fixture) {
	configRepo, secretRepo := f.stores.RuntimeConfig, f.stores.Secrets
	actor := domain.AuditActor{UserID: 5, Username: "owner", APITokenID: 0, RequestID: "req-83", Source: "api"}
	ctx := domain.WithAuditActor(context.Background(), actor)
	config := runtimeconfig.Defaults()
	checksum, err := config.Checksum()
	if err != nil {
		t.Fatal(err)
	}

	for range 2 { // only the insert of the first revision is recorded
		if _, err := configRepo.Seed(ctx, config); err != nil {
			t.Fatalf("Seed() error = %v", err)
		}
	}
	if _, err := configRepo.Publish(ctx, 1, config, 5, auditNote, 0); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	if _, err := configRepo.Publish(ctx, 2, config, 5, auditNote, 1); err != nil {
		t.Fatalf("Publish() of a rollback error = %v", err)
	}
	// A refused change leaves no event.
	if _, err := configRepo.Publish(ctx, 1, config, 5, auditNote, 0); !errors.Is(err, runtimeconfig.ErrConflict) {
		t.Fatalf("stale Publish() error = %v, want ErrConflict", err)
	}
	if err := secretRepo.CreateSecret(ctx, auditSecretMetadata(), auditSecretVersion(1, 5)); err != nil {
		t.Fatalf("CreateSecret() error = %v", err)
	}
	if err := secretRepo.AppendSecretVersion(ctx, auditSecretID, 1, auditSecretVersion(2, 5)); err != nil {
		t.Fatalf("AppendSecretVersion() error = %v", err)
	}
	if err := secretRepo.RewrapSecretVersion(ctx, auditRewrap([]byte(auditWrapped)), 5); err != nil {
		t.Fatalf("RewrapSecretVersion() error = %v", err)
	}
	if err := secretRepo.RetireSecretVersion(ctx, secrets.Ref{ID: auditSecretID, Version: 1, WorkspaceID: 1}, 5); err != nil {
		t.Fatalf("RetireSecretVersion() error = %v", err)
	}
	// Without an actor in the context the caller's user ID is kept.
	if err := secretRepo.RetireSecret(context.Background(), 1, auditSecretID, 7); err != nil {
		t.Fatalf("RetireSecret() error = %v", err)
	}

	revision := func(n, restored string) map[string]string {
		d := map[string]string{"revision": n, "schema_version": "1", "checksum": checksum}
		if restored != "" {
			d["restored_from"] = restored
		}
		return d
	}
	want := []struct {
		action, targetType, targetID string
		details                      map[string]string
	}{
		{"runtime_config.seeded", "runtime_config", "1", revision("1", "")},
		{"runtime_config.published", "runtime_config", "2", revision("2", "")},
		{"runtime_config.published", "runtime_config", "3", revision("3", "1")},
		{"secret.created", "secret", auditSecretID, map[string]string{"version": "1", "purpose": string(secrets.PurposeSSHCredential)}},
		{"secret.rotated", "secret", auditSecretID, map[string]string{"version": "2"}},
		{"secret.dek_rewrapped", "secret", auditSecretID, map[string]string{"version": "2", "old_key_id": "key-a", "new_key_id": "key-b"}},
		{"secret.version_retired", "secret", auditSecretID, map[string]string{"version": "1"}},
		{"secret.retired", "secret", auditSecretID, map[string]string{}},
	}
	events := auditEvents(t, f, domain.DefaultWorkspaceID)
	if len(events) != len(want) {
		t.Fatalf("%d audit events, want %d: %+v", len(events), len(want), events)
	}
	for i, w := range want {
		e := events[i]
		if e.Action != w.action || e.TargetType != w.targetType || e.TargetID != w.targetID || !maps.Equal(e.Details, w.details) {
			t.Errorf("event %d = %s %s/%s %v, want %s %s/%s %v", i, e.Action, e.TargetType, e.TargetID, e.Details,
				w.action, w.targetType, w.targetID, w.details)
		}
	}
	if e := events[0]; e.Source != "bootstrap" || e.ActorUserID != 0 || e.ActorUsername != "" {
		t.Errorf("seed actor = %+v, want the system under bootstrap", e)
	}
	if e := events[1]; e.ActorUserID != 5 || e.ActorUsername != "owner" || e.RequestID != "req-83" || e.Source != "api" {
		t.Errorf("publish actor = %+v, want the context actor", e)
	}
	if e := events[len(events)-1]; e.ActorUserID != 7 {
		t.Errorf("actorless retire user = %d, want 7", e.ActorUserID)
	}

	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{auditSecretName, auditNote, auditWrapped, auditCiphertext} {
		if strings.Contains(string(encoded), forbidden) || strings.Contains(string(encoded), base64.StdEncoding.EncodeToString([]byte(forbidden))) {
			t.Errorf("the audit trail holds %q", forbidden)
		}
	}

	if result := mustVerify(t, f); !result.Valid || result.Events != len(want) {
		t.Fatalf("verification = %+v", result)
	}
	disableAuditTriggers(t, f)
	tampered := events[5]
	update := f.pick(`UPDATE audit_events SET details = '{}' WHERE id = ?`, `UPDATE audit_events SET details = '{}' WHERE id = $1`)
	if _, err := f.stores.DB.ExecContext(context.Background(), update, tampered.ID); err != nil {
		t.Fatalf("tamper: %v", err)
	}
	if result := mustVerify(t, f); result.Valid || result.FirstInvalidID != tampered.ID {
		t.Fatalf("verification after editing a secret event = %+v, want event %d reported", result, tampered.ID)
	}
}

// A change whose event cannot be written does not happen (ADR-083 §1).
func testManagementAuditFailureRollsBack(t *testing.T, f *fixture) {
	ctx := context.Background()
	goodConfig, goodSecrets := f.stores.RuntimeConfig, f.stores.Secrets
	dialect := sqldialect.SQLite
	if f.engine == store.EnginePostgres {
		dialect = sqldialect.PostgreSQL
	}
	refused := errors.New("audit refused")
	refuse := func(context.Context, *sql.Tx, domain.AuditEvent) error { return refused }
	brokenConfig, err := configstore.New(f.stores.DB, dialect, slog.Default(), refuse)
	if err != nil {
		t.Fatal(err)
	}
	brokenSecrets, err := secretstore.New(f.stores.DB, dialect, slog.Default(), refuse)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := configstore.New(f.stores.DB, dialect, slog.Default(), nil); err == nil {
		t.Error("a runtime configuration store without an audit appender was accepted")
	}
	if _, err := secretstore.New(f.stores.DB, dialect, slog.Default(), nil); err == nil {
		t.Error("a Secret Store without an audit appender was accepted")
	}
	expectRefused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, refused) {
			t.Errorf("%s error = %v, want the audit failure", name, err)
		}
	}
	config := runtimeconfig.Defaults()

	_, err = brokenConfig.Seed(ctx, config)
	expectRefused("Seed", err)
	if _, err := goodConfig.Current(ctx); !errors.Is(err, runtimeconfig.ErrNotFound) {
		t.Errorf("revision after a refused seed: error = %v, want ErrNotFound", err)
	}
	if _, err := goodConfig.Seed(ctx, config); err != nil {
		t.Fatal(err)
	}
	_, err = brokenConfig.Publish(ctx, 1, config, 1, "", 0)
	expectRefused("Publish", err)
	if current, err := goodConfig.Current(ctx); err != nil || current.Revision != 1 {
		t.Errorf("revision after a refused publish = %d, %v, want 1", current.Revision, err)
	}

	expectRefused("CreateSecret", brokenSecrets.CreateSecret(ctx, auditSecretMetadata(), auditSecretVersion(1, 1)))
	if _, err := goodSecrets.GetSecret(ctx, 1, auditSecretID); !errors.Is(err, secrets.ErrNotFound) {
		t.Errorf("secret after a refused create: error = %v, want ErrNotFound", err)
	}
	if err := goodSecrets.CreateSecret(ctx, auditSecretMetadata(), auditSecretVersion(1, 1)); err != nil {
		t.Fatal(err)
	}
	expectRefused("AppendSecretVersion", brokenSecrets.AppendSecretVersion(ctx, auditSecretID, 1, auditSecretVersion(2, 1)))
	if m, err := goodSecrets.GetSecret(ctx, 1, auditSecretID); err != nil || m.CurrentVersion != 1 {
		t.Errorf("secret after a refused rotation = %+v, %v", m, err)
	}
	if err := goodSecrets.AppendSecretVersion(ctx, auditSecretID, 1, auditSecretVersion(2, 1)); err != nil {
		t.Fatal(err)
	}
	expectRefused("RewrapSecretVersion", brokenSecrets.RewrapSecretVersion(ctx, auditRewrap([]byte("other")), 1))
	if count, err := goodSecrets.CountVersionsByKey(ctx, "key-a"); err != nil || count != 2 {
		t.Errorf("versions on the old key after a refused rewrap = %d, %v, want 2", count, err)
	}
	expectRefused("RetireSecretVersion", brokenSecrets.RetireSecretVersion(ctx, secrets.Ref{ID: auditSecretID, Version: 1, WorkspaceID: 1}, 1))
	expectRefused("RetireSecret", brokenSecrets.RetireSecret(ctx, 1, auditSecretID, 1))
	if m, err := goodSecrets.GetSecret(ctx, 1, auditSecretID); err != nil || m.RetiredAt != nil {
		t.Errorf("secret after a refused retire = %+v, %v", m, err)
	}
	if _, err := goodSecrets.GetSecretVersion(ctx, secrets.Ref{ID: auditSecretID, Version: 1, WorkspaceID: 1}); err != nil {
		t.Errorf("version 1 after a refused retire: %v", err)
	}
	// Only the three successful changes above are recorded.
	if events := auditEvents(t, f, domain.DefaultWorkspaceID); len(events) != 3 {
		t.Errorf("%d audit events, want 3: %+v", len(events), events)
	}
}
