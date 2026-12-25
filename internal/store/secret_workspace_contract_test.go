package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/crypto"
)

// A secret is reachable only from its own workspace, on both engines; rows
// written before workspace scoping keep opening, and a key rewrap re-seals
// them with the workspace in their AAD.
func testSecretWorkspaceIsolation(t *testing.T, f *fixture) {
	ctx := context.Background()
	repo := f.stores.Secrets
	other := f.newWorkspace(t, "secret-other-workspace")
	owner := domain.Principal{UserID: 1, WorkspaceID: domain.DefaultWorkspaceID, Role: domain.RoleOwner}
	outsider := domain.Principal{UserID: 1, WorkspaceID: other, Role: domain.RoleOwner}
	keyA, keyB := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	service := func(keys *secrets.LocalProvider) *secrets.Service {
		s, err := secrets.New(repo, keys, allowResolution{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	resolve := func(s *secrets.Service, workspace domain.WorkspaceID, id string, version uint64) (string, error) {
		value, err := s.Resolve(ctx, secrets.ResolutionRequest{WorkloadID: secrets.WorkloadControlManager,
			Ref: secrets.Ref{ID: id, Version: version}, Purpose: secrets.PurposeSSHCredential, WorkspaceID: workspace,
			AccessProfileID: "profile", AccessProfileRevision: 1, HostID: "host"})
		return string(value), err
	}
	before := service(&secrets.LocalProvider{KeyID: "kek-a", Key: keyA})
	mine, err := before.Create(ctx, owner, secrets.Input{Name: "mine", Purpose: secrets.PurposeSSHCredential, Value: "pw-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.Rotate(ctx, owner, mine.ID, 1, secrets.Input{Value: "pw-2"}); err != nil {
		t.Fatal(err)
	}
	theirs, err := before.Create(ctx, outsider, secrets.Input{Name: "theirs", Purpose: secrets.PurposeSSHCredential, Value: "pw-other"})
	if err != nil {
		t.Fatal(err)
	}

	notFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, secrets.ErrNotFound) {
			t.Errorf("%s from another workspace: error = %v, want ErrNotFound", name, err)
		}
	}
	_, err = before.Describe(ctx, outsider, mine.ID)
	notFound("Describe", err)
	_, err = before.Rotate(ctx, outsider, mine.ID, 2, secrets.Input{Value: "stolen"})
	notFound("Rotate", err)
	notFound("Delete", before.Delete(ctx, outsider, mine.ID))
	_, err = resolve(before, other, mine.ID, 2)
	notFound("Resolve", err)
	_, err = repo.GetSecretVersion(ctx, secrets.Ref{ID: mine.ID, Version: 2, WorkspaceID: other})
	notFound("GetSecretVersion", err)
	notFound("RetireSecretVersion", repo.RetireSecretVersion(ctx, secrets.Ref{ID: mine.ID, Version: 1, WorkspaceID: other}, 1))
	notFound("RetireSecret", repo.RetireSecret(ctx, other, mine.ID, 1))
	if versions, err := before.Versions(ctx, outsider, mine.ID); err != nil || len(versions) != 0 {
		t.Errorf("Versions from another workspace = %+v, %v, want none", versions, err)
	}
	if list, _, err := before.List(ctx, outsider, "", 10); err != nil || len(list) != 1 || list[0].ID != theirs.ID {
		t.Errorf("List from another workspace = %+v, %v, want only its own secret", list, err)
	}

	// A v2 row as the migration leaves it: no workspace given, so the column
	// default applies.
	const legacy = "00000000-0000-4000-8000-0000000000a2"
	dek := bytes.Repeat([]byte{9}, 32)
	wrapped, err := crypto.EncryptBytes(dek, keyA, fmt.Appendf(nil, "dek:machinarchy/secret/v1/%s/1/kek-a/%s", legacy, secrets.PurposeSSHCredential))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := crypto.EncryptBytes([]byte("pw-legacy"), dek, fmt.Appendf(nil, "value:machinarchy/secret/value/v2/%s/1/%s", legacy, secrets.PurposeSSHCredential))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := f.stores.DB.ExecContext(ctx, f.pick(
		`INSERT INTO secret_metadata(id,name,purpose,current_version,created_at,updated_at,created_by) VALUES(?,'legacy',?,1,?,?,1)`,
		`INSERT INTO secret_metadata(id,name,purpose,current_version,created_at,updated_at,created_by) VALUES($1,'legacy',$2,1,$3,$4,1)`),
		legacy, string(secrets.PurposeSSHCredential), now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, f.pick(
		`INSERT INTO secret_versions(secret_id,version,key_id,data_aad_version,wrapped_dek,ciphertext,created_at,created_by) VALUES(?,1,'kek-a',2,?,?,?,1)`,
		`INSERT INTO secret_versions(secret_id,version,key_id,data_aad_version,wrapped_dek,ciphertext,created_at,created_by) VALUES($1,1,'kek-a',2,$2,$3,$4,1)`),
		legacy, wrapped, sealed, now); err != nil {
		t.Fatal(err)
	}

	decryptAll := func(stage string, s *secrets.Service) {
		t.Helper()
		for _, want := range []struct {
			workspace domain.WorkspaceID
			id        string
			version   uint64
			value     string
		}{
			{owner.WorkspaceID, mine.ID, 1, "pw-1"},
			{owner.WorkspaceID, mine.ID, 2, "pw-2"},
			{other, theirs.ID, 1, "pw-other"},
			{owner.WorkspaceID, legacy, 1, "pw-legacy"},
		} {
			if got, err := resolve(s, want.workspace, want.id, want.version); err != nil || got != want.value {
				t.Errorf("%s: resolve %s v%d = %q, %v", stage, want.id, want.version, got, err)
			}
		}
	}
	decryptAll("before rewrap", before)

	rotated := service(&secrets.LocalProvider{KeyID: "kek-b", Key: keyB, Previous: map[string][]byte{"kek-a": keyA}})
	result, err := rotated.RewrapKey(ctx, owner, "kek-a", 100)
	if err != nil || result.Rewrapped != 4 || result.Remaining != 0 {
		t.Fatalf("rewrap = %+v, %v, want all four versions of both workspaces", result, err)
	}
	after := service(&secrets.LocalProvider{KeyID: "kek-b", Key: keyB})
	decryptAll("after rewrap", after)
	var old int
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secret_versions WHERE data_aad_version <> 3`).Scan(&old); err != nil || old != 0 {
		t.Errorf("versions not on AAD v3 after rewrap = %d, %v", old, err)
	}

	// The workspace is authenticated, not just filtered: moving the rows to
	// another workspace in the database does not make them readable there.
	for _, query := range []string{
		f.pick(`UPDATE secret_metadata SET workspace_id=? WHERE id=?`, `UPDATE secret_metadata SET workspace_id=$1 WHERE id=$2`),
		f.pick(`UPDATE secret_versions SET workspace_id=? WHERE secret_id=?`, `UPDATE secret_versions SET workspace_id=$1 WHERE secret_id=$2`),
	} {
		if _, err := f.stores.DB.ExecContext(ctx, query, other, mine.ID); err != nil {
			t.Fatal(err)
		}
	}
	if value, err := resolve(after, other, mine.ID, 2); err == nil {
		t.Errorf("a moved row decrypted in another workspace: %q", value)
	}
}
