package secrets_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	domainsecrets "github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/accounts"
	"github.com/machinarchy/machinarchy/internal/store/secrets"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/sqlite"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
	"github.com/machinarchy/machinarchy/pkg/crypto"
)

type fixture struct {
	db   *sql.DB
	repo *secrets.Store
}

func openFixture(t *testing.T, path string) fixture {
	t.Helper()
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, path)
	db, err := sqlite.OpenDB(sqlite.Config{DatabasePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if err = sqlite.Configure(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err = store.NewMigrator(db, store.EngineSQLite, nil).Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	audit, err := accounts.New(db, sqldialect.SQLite, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := secrets.New(db, sqldialect.SQLite, slog.Default(), audit.AppendAudit)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{db: db, repo: repo}
}

func TestSecretEncryptionAuthorizationRotationAndDatabaseRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "secrets.db")
	f := openFixture(t, path)
	root := []byte("0123456789abcdef0123456789abcdef")
	provider := &domainsecrets.LocalProvider{KeyID: "external-v1", Key: root}
	svc, err := domainsecrets.New(f.repo, provider, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleOwner}
	if _, err = svc.Create(ctx, domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleOperator}, domainsecrets.Input{Name: "ssh", Purpose: domainsecrets.PurposeSSHCredential, Value: "plain-secret-value"}); !errors.Is(err, domainsecrets.ErrUnauthorized) {
		t.Fatalf("unauthorized create err=%v", err)
	}
	meta, err := svc.Create(ctx, owner, domainsecrets.Input{Name: "ssh-prod", Description: "deploy key", Purpose: domainsecrets.PurposeSSHCredential, Value: "plain-secret-value"})
	if err != nil {
		t.Fatal(err)
	}
	ref := domainsecrets.Ref{ID: meta.ID, Version: 1}
	plain, err := svc.Resolve(ctx, resolutionRequest(ref, domainsecrets.PurposeSSHCredential))
	if err != nil || string(plain) != "plain-secret-value" {
		t.Fatalf("resolve=%q err=%v", plain, err)
	}
	if _, err = svc.Resolve(ctx, resolutionRequest(ref, domainsecrets.PurposeOperation)); !errors.Is(err, domainsecrets.ErrUnauthorized) {
		t.Fatalf("wrong-purpose resolution err=%v", err)
	}
	encoded, _ := json.Marshal(meta)
	if strings.Contains(string(encoded), "plain-secret-value") {
		t.Fatal("secret metadata included plaintext")
	}
	var ciphertext string
	if err = f.db.QueryRow(`SELECT CAST(ciphertext AS TEXT) FROM secret_versions WHERE secret_id=?`, meta.ID).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if ciphertext == "plain-secret-value" {
		t.Fatal("plaintext stored in database")
	}
	if _, err = svc.Rotate(ctx, owner, meta.ID, 1, domainsecrets.Input{Name: "rotation", Value: "new-secret-value"}); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Rotate(ctx, owner, meta.ID, 1, domainsecrets.Input{Name: "rotation", Value: "stale-value"}); !errors.Is(err, domainsecrets.ErrConflict) {
		t.Fatalf("stale secret rotation err=%v", err)
	}
	versions, err := svc.Versions(ctx, owner, meta.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("secret versions=%d err=%v", len(versions), err)
	}
	wrong, err := domainsecrets.New(f.repo, &domainsecrets.LocalProvider{KeyID: "external-v1", Key: []byte("abcdef0123456789abcdef0123456789")}, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wrong.Resolve(ctx, resolutionRequest(domainsecrets.Ref{ID: meta.ID, Version: 2}, domainsecrets.PurposeSSHCredential)); err == nil {
		t.Fatal("incorrect key decrypted secret")
	}
	if err = f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f = openFixture(t, path)
	defer f.db.Close()
	svc, err = domainsecrets.New(f.repo, provider, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := svc.Resolve(ctx, resolutionRequest(domainsecrets.Ref{ID: meta.ID, Version: 2}, domainsecrets.PurposeSSHCredential))
	if err != nil || string(loaded) != "new-secret-value" {
		t.Fatalf("restart recovery=%q err=%v", loaded, err)
	}
	if err = svc.Delete(ctx, owner, meta.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Resolve(ctx, resolutionRequest(domainsecrets.Ref{ID: meta.ID, Version: 1}, domainsecrets.PurposeSSHCredential)); !errors.Is(err, domainsecrets.ErrNotFound) {
		t.Fatalf("retired secret remained resolvable: %v", err)
	}
}

func TestSecretServiceDoesNotWipeProviderOwnedKeyMaterial(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "key-copy.db"))
	defer f.db.Close()
	provider := &domainsecrets.LocalProvider{KeyID: "shared-v1", Key: []byte("0123456789abcdef0123456789abcdef")}
	svc, err := domainsecrets.New(f.repo, provider, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleOwner}
	meta, err := svc.Create(ctx, owner, domainsecrets.Input{Name: "ssh", Purpose: domainsecrets.PurposeSSHCredential, Value: "secret-value"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Resolve(ctx, resolutionRequest(domainsecrets.Ref{ID: meta.ID, Version: 1}, domainsecrets.PurposeSSHCredential)); err != nil {
		t.Fatal(err)
	}
	if string(provider.Key) != "0123456789abcdef0123456789abcdef" {
		t.Fatal("secret service modified key-provider-owned memory")
	}
}

func TestSecretKEKRewrapResumesInBoundedBatches(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "key-rewrap.db"))
	defer f.db.Close()
	oldKey := []byte("0123456789abcdef0123456789abcdef")
	newKey := []byte("abcdef0123456789abcdef0123456789")
	oldService, err := domainsecrets.New(f.repo, &domainsecrets.LocalProvider{KeyID: "kek-v1", Key: oldKey}, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleOwner}
	refs := make([]domainsecrets.Ref, 0, 3)
	for i := 0; i < 3; i++ {
		meta, createErr := oldService.Create(ctx, owner, domainsecrets.Input{Name: []string{"ssh-a", "ssh-b", "ssh-c"}[i], Purpose: domainsecrets.PurposeSSHCredential, Value: "secret-value"})
		if createErr != nil {
			t.Fatal(createErr)
		}
		refs = append(refs, domainsecrets.Ref{ID: meta.ID, Version: 1})
	}
	legacyID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	legacyRef := domainsecrets.Ref{ID: string(legacyID), Version: 1, WorkspaceID: 1}
	legacyAAD := "machinarchy/secret/v1/" + legacyRef.ID + "/1/kek-v1/ssh-credential"
	dek := []byte("fedcba9876543210fedcba9876543210")
	wrappedDEK, err := crypto.EncryptBytes(dek, oldKey, []byte("dek:"+legacyAAD))
	if err != nil {
		t.Fatal(err)
	}
	legacyCiphertext, err := crypto.EncryptBytes([]byte("legacy-secret-value"), dek, []byte("value:"+legacyAAD))
	if err != nil {
		t.Fatal(err)
	}
	legacyCreated := time.Now().UTC()
	if err = f.repo.CreateSecret(ctx, domainsecrets.Metadata{ID: legacyRef.ID, Name: "legacy-ssh", Purpose: domainsecrets.PurposeSSHCredential, CurrentVersion: 1, CreatedAt: legacyCreated, UpdatedAt: legacyCreated}, domainsecrets.StoredVersion{
		Version:    domainsecrets.Version{Ref: legacyRef, CreatedAt: legacyCreated, CreatedBy: owner.UserID},
		Ciphertext: domainsecrets.Ciphertext{KeyID: "kek-v1", AADVersion: 1, DataAADKeyID: "kek-v1", WrappedDEK: wrappedDEK, Value: legacyCiphertext},
	}); err != nil {
		t.Fatal(err)
	}
	refs = append(refs, legacyRef)
	provider := &domainsecrets.LocalProvider{KeyID: "kek-v2", Key: newKey, Previous: map[string][]byte{"kek-v1": oldKey}}
	service, err := domainsecrets.New(f.repo, provider, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.RewrapKey(ctx, domain.Principal{UserID: 4, WorkspaceID: 1, Role: domain.RoleOperator}, "kek-v1", 2); !errors.Is(err, domainsecrets.ErrUnauthorized) {
		t.Fatalf("unauthorized rewrap err=%v", err)
	}
	result, err := service.RewrapKey(ctx, owner, "kek-v1", 2)
	if err != nil || result.Rewrapped != 2 || result.Remaining != 2 {
		t.Fatalf("first rewrap=%+v err=%v", result, err)
	}
	result, err = service.RewrapKey(ctx, owner, "kek-v1", 2)
	if err != nil || result.Rewrapped != 2 || result.Remaining != 0 {
		t.Fatalf("second rewrap=%+v err=%v", result, err)
	}
	for _, ref := range refs {
		plain, resolveErr := service.Resolve(ctx, resolutionRequest(ref, domainsecrets.PurposeSSHCredential))
		want := "secret-value"
		if ref == legacyRef {
			want = "legacy-secret-value"
		}
		if resolveErr != nil || string(plain) != want {
			t.Fatalf("resolve %s after rewrap=%q err=%v", ref.ID, plain, resolveErr)
		}
	}
	var keyID string
	if err = f.db.QueryRow(`SELECT key_id FROM secret_versions WHERE secret_id=?`, refs[0].ID).Scan(&keyID); err != nil || keyID != "local:kek-v2" { // Phase 16: key IDs name their provider
		t.Fatalf("rewrapped key ID=%q err=%v", keyID, err)
	}
}

type allowSecretResolution struct{}

func (allowSecretResolution) AuthorizeSecretResolution(_ context.Context, request domainsecrets.ResolutionRequest) error {
	if request.WorkloadID == "" || request.WorkspaceID <= 0 || request.AccessProfileID == "" ||
		request.AccessProfileRevision == 0 || request.HostID == "" {
		return domainsecrets.ErrUnauthorized
	}
	return nil
}

func resolutionRequest(ref domainsecrets.Ref, purpose domainsecrets.Purpose) domainsecrets.ResolutionRequest {
	return domainsecrets.ResolutionRequest{WorkloadID: domainsecrets.WorkloadDispatcher, Ref: ref, Purpose: purpose,
		WorkspaceID: 1, AccessProfileID: "00000000-0000-4000-8000-000000000002", AccessProfileRevision: 1,
		HostID: "00000000-0000-4000-8000-000000000003", OperationID: "00000000-0000-4000-8000-000000000004"}
}

func TestSecretResolutionRequiresScopedWorkloadAuthorization(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "resolution-auth.db"))
	defer f.db.Close()
	owner := domain.Principal{UserID: 9, WorkspaceID: 1, Role: domain.RoleOwner}
	creator, err := domainsecrets.New(f.repo, &domainsecrets.LocalProvider{KeyID: "k1", Key: []byte("0123456789abcdef0123456789abcdef")}, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := creator.Create(ctx, owner, domainsecrets.Input{Name: "scoped", Purpose: domainsecrets.PurposeSSHCredential, Value: "secret-value"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := domainsecrets.New(f.repo, &domainsecrets.LocalProvider{KeyID: "k1", Key: []byte("0123456789abcdef0123456789abcdef")}, domainsecrets.DenyAllResolutionAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Resolve(ctx, resolutionRequest(domainsecrets.Ref{ID: meta.ID, Version: 1}, domainsecrets.PurposeSSHCredential)); !errors.Is(err, domainsecrets.ErrUnauthorized) {
		t.Fatalf("unauthorized workload resolution err=%v", err)
	}
	if _, err = service.Resolve(ctx, domainsecrets.ResolutionRequest{Ref: domainsecrets.Ref{ID: meta.ID, Version: 1}, Purpose: domainsecrets.PurposeSSHCredential}); !errors.Is(err, domainsecrets.ErrInvalid) {
		t.Fatalf("unscoped resolution err=%v", err)
	}
}

// A stored time that cannot be read is an error, not the year 1.
func TestSecretWithDamagedStoredTimeIsAnError(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "damaged.db"))
	defer f.db.Close()
	svc, err := domainsecrets.New(f.repo, &domainsecrets.LocalProvider{KeyID: "k1", Key: []byte("0123456789abcdef0123456789abcdef")}, allowSecretResolution{})
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleOwner}
	meta, err := svc.Create(ctx, owner, domainsecrets.Input{Name: "ssh-prod", Purpose: domainsecrets.PurposeSSHCredential, Value: "v"})
	if err != nil {
		t.Fatal(err)
	}
	ref := domainsecrets.Ref{ID: meta.ID, Version: 1, WorkspaceID: 1}
	if _, err = f.repo.GetSecret(ctx, 1, meta.ID); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE secret_metadata SET updated_at='not a time'`,
		`UPDATE secret_versions SET created_at='not a time'`,
	} {
		if _, err = f.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = f.repo.GetSecret(ctx, 1, meta.ID); err == nil {
		t.Error("GetSecret read a damaged time")
	}
	if _, _, err = f.repo.ListSecrets(ctx, 1, "", 10); err == nil {
		t.Error("ListSecrets read a damaged time")
	}
	if _, err = f.repo.GetSecretVersion(ctx, ref); err == nil {
		t.Error("GetSecretVersion read a damaged time")
	}
	if _, err = f.repo.ListSecretVersions(ctx, 1, meta.ID); err == nil {
		t.Error("ListSecretVersions read a damaged time")
	}
}
