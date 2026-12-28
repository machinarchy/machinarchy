package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

const sealMarker = "FINDME-CONFIG-TEXT"

func oldDocument(i, size int) (string, string) {
	text := fmt.Sprintf(`{"apiVersion":"machinarchy.io/config/v1","items":[{"id":"conf","spec":{"content":"%s-%d %s\n","path":"/etc/app.conf"},"type":"file"}]}`,
		sealMarker, i, strings.Repeat("x", size))
	sum := sha256.Sum256([]byte(text))
	return text, hex.EncodeToString(sum[:])
}

func writeOldTexts(t *testing.T, f *fixture, revisions, size int) (resource.ID, string) {
	t.Helper()
	ctx := context.Background()
	old := f.raw(t)
	old.SetMaxOpenConns(4)
	if err := store.MigrateUpTo(ctx, old, f.engine, 56); err != nil {
		t.Fatal(err)
	}
	id, _ := resource.NewResourceID()
	const at = "2026-12-01T00:00:00Z"
	tx, err := old.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if f.engine == store.EnginePostgres {
			for n := 1; strings.Contains(q, "?"); n++ {
				q = strings.Replace(q, "?", fmt.Sprintf("$%d", n), 1)
			}
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	exec(`INSERT INTO configurations(id,workspace_id,name,latest_revision,created_at,created_by) VALUES(?,1,'old',?,?,1)`, string(id), revisions, at)
	for i := 1; i <= revisions; i++ {
		text, sum := oldDocument(i, size)
		exec(`INSERT INTO configuration_revisions(workspace_id,configuration_id,number,document,sha256,created_at,created_by) VALUES(1,?,?,?,?,?,1)`, string(id), i, text, sum, at)
	}
	exec(`INSERT INTO config_assignments(id,workspace_id,name,configuration_id,revision,mode,targets,max_targets,confirm_environment,accepted_hosts,resource_version,created_at,updated_at,created_by,updated_by,updated_by_token)
		VALUES('0194a000-0000-7000-8000-0000000000aa',1,'a',?,1,'enforce','{}',1,'[]','[]',1,?,?,1,1,0)`, string(id), at, at)
	envelope := `{"payload":"` + base64.StdEncoding.EncodeToString([]byte(sealMarker+" in a catalog")) + `"}`
	exec(`INSERT INTO config_catalogs(assignment_id,host_id,workspace_id,catalog_id,agent_id,assignment_version,revision,issued_at,expires_at,interval_seconds,excluded_items,envelope)
		VALUES('0194a000-0000-7000-8000-0000000000aa','0194a000-0000-7000-8000-0000000000bb',1,'cat','agent-1',1,1,?,?,600,'[]',?)`, at, "2027-12-01T00:00:00Z", envelope)
	exec(`INSERT INTO agent_result_acks(ack_id,agent_id,agent_operation_id,state,next_attempt_at_ns,created_at_ns,expires_at_ns,type,input) VALUES('cmd-1','agent-1','op-1','pending',0,1,?,'catalog.install',?)`,
		time.Now().Add(time.Hour).UnixNano(), envelope)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	return id, envelope
}

func filesHold(t *testing.T, f *fixture) string {
	t.Helper()
	if f.engine != store.EngineSQLite {
		return ""
	}
	held := ""
	for _, name := range []string{f.cfg.SQLitePath, f.cfg.SQLitePath + "-wal"} {
		data, err := os.ReadFile(name)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if n := bytes.Count(data, []byte(sealMarker)); n > 0 {
			held += fmt.Sprintf("%s: %d times; ", name[strings.LastIndex(name, "/")+1:], n)
		}
	}
	return held
}

// Texts that earlier releases stored as they are get sealed by the upgrade, on
// both databases: they read back the same, no column and no file holds them any
// more, and a text that was moved or is plain does not open.
func TestUpgradeSealsConfigurationTexts(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) {
			ctx := context.Background()
			f := newFixtureOf(t, engine, false)
			id, envelope := writeOldTexts(t, f, 450, 800)
			f.open(t)
			defer func() { _ = f.stores.Close() }()
			repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
			for _, n := range []int{1, 200, 201, 450} {
				got, err := repository.GetConfigurationRevision(ctx, 1, id, uint64(n))
				want, sum := oldDocument(n, 800)
				if err != nil || string(got.Document) != want || got.SHA256 != sum || got.VerifyDigest() != nil {
					t.Fatalf("revision %d = %+v, %v", n, got, err)
				}
			}
			catalog, err := f.stores.ResourceHosts.(resource.ConfigCatalogRepository).GetConfigCatalog(ctx, 1, "0194a000-0000-7000-8000-0000000000aa", "0194a000-0000-7000-8000-0000000000bb")
			if err != nil || string(catalog.Envelope) != envelope {
				t.Fatalf("catalog = %+v, %v", catalog, err)
			}
			queued, err := f.stores.ResourceHosts.(resource.AgentDeliveryRepository).GetQueuedAgentCommand(ctx, "agent-1", "cmd-1")
			if err != nil || string(queued.Input) != envelope {
				t.Fatalf("queued = %+v, %v", queued, err)
			}
			for _, column := range []string{"configuration_revisions.document_sealed", "config_catalogs.envelope_sealed", "agent_result_acks.input"} {
				table, name, _ := strings.Cut(column, ".")
				if n := countRows(t, f, `SELECT COUNT(*) FROM `+table+` WHERE `+name+` LIKE '%FINDME%' OR (`+name+` <> '' AND `+name+` NOT LIKE '{"v":2,"k":%')`); n != 0 {
					t.Fatalf("%s holds %d plain texts", column, n)
				}
			}
			if held := filesHold(t, f); held != "" {
				t.Fatalf("the old text is still in %s", held)
			}

			// A text moved to another row, and a plain one, do not open.
			if _, err := f.stores.DB.ExecContext(ctx, `UPDATE configuration_revisions SET document_sealed=(SELECT r.document_sealed FROM configuration_revisions r WHERE r.number=2) WHERE number=3`); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.GetConfigurationRevision(ctx, 1, id, 3); err == nil {
				t.Fatal("a moved text opened")
			}
			if _, err := f.stores.DB.ExecContext(ctx, `UPDATE configuration_revisions SET document_sealed='{"apiVersion":"x"}' WHERE number=4`); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.GetConfigurationRevision(ctx, 1, id, 4); err == nil || !strings.Contains(err.Error(), "not sealed") {
				t.Fatalf("a plain text = %v", err)
			}
			if _, err := f.stores.DB.ExecContext(ctx, `UPDATE configuration_revisions SET sha256='x' WHERE number=5`); err == nil {
				t.Fatal("another column was changed")
			}
			if page, err := repository.ListConfigurationRevisions(ctx, 1, id, 2, 5); err != nil || len(page) != 5 || page[0].Document != nil {
				t.Fatalf("a list opens nothing: %+v, %v", page, err)
			}
			if _, err := f.stores.DB.ExecContext(ctx, `DELETE FROM configuration_revisions WHERE number IN (3,4)`); err != nil {
				t.Fatal(err)
			}

			// One waiting command that does not open holds up no other.
			if _, err := f.stores.DB.ExecContext(ctx, `INSERT INTO agent_result_acks(ack_id,agent_id,agent_operation_id,state,next_attempt_at_ns,created_at_ns,expires_at_ns,type,input)
				SELECT 'cmd-0',agent_id,'op-0',state,next_attempt_at_ns,0,expires_at_ns,type,input FROM agent_result_acks`); err != nil {
				t.Fatal(err)
			}
			delivery := f.stores.ResourceHosts.(resource.AgentDeliveryRepository)
			if due, err := delivery.ListDueAgentCommands(ctx, time.Now(), 10); err != nil || len(due) != 2 {
				t.Fatalf("due = %+v, %v", due, err)
			}
			if bad, err := delivery.GetQueuedAgentCommand(ctx, "agent-1", "cmd-0"); err == nil || bad.Input != nil || bad.ExpiresAt.IsZero() {
				t.Fatalf("a command from another row = %+v, %v", bad, err)
			}
			if list, err := f.stores.ResourceHosts.(resource.CapabilityRepository).ListUnsettledAgentCommands(ctx, time.Now().Add(2*time.Hour), 10); err != nil || len(list) != 2 {
				t.Fatalf("unsettled = %+v, %v", list, err)
			}
			if _, err := f.stores.DB.ExecContext(ctx, `DELETE FROM agent_result_acks WHERE ack_id='cmd-0'`); err != nil {
				t.Fatal(err)
			}

			// A change of the key covers them.
			keys, err := secrets.NewLocalProvider("v2", "another-integration-secret-with-more-than-thirty-two", map[string]string{secrets.DefaultLocalKeyID: testEncryptionSecret})
			if err != nil {
				t.Fatal(err)
			}
			_ = f.stores.Close()
			f.cfg.Keys = keys
			f.open(t)
			rewrap := f.stores.ResourceHosts.(interface {
				RewrapOperationData(ctx context.Context, oldKeyID string, batchSize int) (int, int64, error)
			})
			total := 0
			for {
				n, remaining, err := rewrap.RewrapOperationData(ctx, "local:"+secrets.DefaultLocalKeyID, 100)
				if err != nil {
					t.Fatal(err)
				}
				total += n
				if remaining == 0 {
					break
				}
			}
			only, err := secrets.NewLocalProvider("v2", "another-integration-secret-with-more-than-thirty-two", nil)
			if err != nil {
				t.Fatal(err)
			}
			_ = f.stores.Close()
			f.cfg.Keys = only
			f.open(t)
			got, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigurationRevision(ctx, 1, id, 450)
			if want, _ := oldDocument(450, 800); err != nil || string(got.Document) != want {
				t.Fatalf("after the change of the key: %v", err)
			}
			if queued, err = f.stores.ResourceHosts.(resource.AgentDeliveryRepository).GetQueuedAgentCommand(ctx, "agent-1", "cmd-1"); err != nil || string(queued.Input) != envelope {
				t.Fatalf("a waiting command after the change of the key = %+v, %v", queued, err)
			}
			if total != 450 { // 448 revisions, the catalog and the command
				t.Fatalf("rewrapped %d values", total)
			}
		})
	}
}

// failingKeys gives out keys until it is asked too often.
type failingKeys struct {
	secrets.KeyProvider
	left int
}

func (k *failingKeys) Wrap(ctx context.Context, keyID string, dek, aad []byte) ([]byte, error) {
	if k.left--; k.left < 0 {
		return nil, errors.New("the key service does not answer")
	}
	return k.KeyProvider.Wrap(ctx, keyID, dek, aad)
}

// All texts are sealed or none: a key service that stops in the middle leaves
// the database of the earlier release, and the next start goes on from there.
func TestUpgradeSealsAllTextsOrNone(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) {
			ctx := context.Background()
			f := newFixtureOf(t, engine, false)
			id, _ := writeOldTexts(t, f, 300, 100)
			local, err := secrets.NewLocalProvider("", testEncryptionSecret, nil)
			if err != nil {
				t.Fatal(err)
			}
			cfg := f.cfg
			cfg.Keys = &failingKeys{KeyProvider: local, left: 250}
			if _, err := store.Open(ctx, cfg); err == nil {
				t.Fatal("the upgrade went on")
			} else {
				t.Log("the start says:", err)
			}
			db := f.raw(t)
			var latest, plain int
			if err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest != 57 {
				t.Fatalf("schema %d, %v", latest, err)
			}
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM configuration_revisions WHERE document LIKE '{"apiVersion"%'`).Scan(&plain); err != nil || plain != 300 {
				t.Fatalf("%d as before, %v", plain, err)
			}
			_ = db.Close()
			f.open(t) // the next start, with a key service that answers
			defer func() { _ = f.stores.Close() }()
			if _, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigurationRevision(ctx, 1, id, 300); err != nil {
				t.Fatal(err)
			}
		})
	}
}
