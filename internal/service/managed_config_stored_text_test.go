package service

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// spellings are the ways a text may stand inside another: as it is, in hex, and
// in base64 at each of the three places it can begin. The base64 of a short text
// is left out: encrypted data holds a few characters by chance.
func spellings(text string) []string {
	out := []string{text, hex.EncodeToString([]byte(text))}
	for shift := range 3 {
		encoded := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", shift) + text))
		if within := encoded[4 : len(encoded)-4]; len(within) >= 12 {
			out = append(out, within)
		}
	}
	return out
}

// columnsWith names every column of the database that holds text.
func columnsWith(t *testing.T, stores *store.Stores, text string) []string {
	t.Helper()
	list := `SELECT name FROM sqlite_master WHERE type='table'`
	if stores.Engine() == store.EnginePostgres {
		list = `SELECT table_name FROM information_schema.tables WHERE table_schema=current_schema() AND table_type='BASE TABLE'`
	}
	var tables []string
	eachRow(t, stores, list, func(_, values []string) { tables = append(tables, values[0]) })
	if len(tables) < 20 {
		t.Fatalf("%d tables", len(tables))
	}
	var found []string
	for _, table := range tables {
		eachRow(t, stores, `SELECT * FROM "`+table+`"`, func(columns, values []string) {
			for i, value := range values {
				for _, spelled := range spellings(text) {
					if strings.Contains(value, spelled) {
						found = append(found, table+"."+columns[i])
					}
				}
			}
		})
	}
	return found
}

// eachRow reads the rows of a query as text.
func eachRow(t *testing.T, stores *store.Stores, query string, see func(columns, values []string)) {
	t.Helper()
	rows, err := stores.DB.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	values, targets := make([]any, len(columns)), make([]any, len(columns))
	for i := range values {
		targets[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		texts := make([]string, len(values))
		for i, value := range values {
			if texts[i] = fmt.Sprint(value); value != nil {
				if raw, ok := value.([]byte); ok {
					texts[i] = string(raw)
				}
			}
		}
		see(columns, texts)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// After a plan, an apply and a catalog for local convergence, no column and no
// file of the database holds the text of a Configuration (ADR-132 §3).
func TestConfigurationTextIsNowhereInTheDatabase(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		catalogFixture(t, f, 1)
		created, err := f.service.CreateConfiguration(ctx, f.operator, "local", fileDocument("motd"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		spec := detect(created.ID, 1, 10)
		spec.Mode, spec.LocalConvergence = resource.ModeEnforce, true
		assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, "local", spec, "")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now) // the catalog, and the command that waits for the agent
		if result, _ := enforceRound(t, f, assignment, now, drifted("motd")); result == nil || result.Outcome != resource.EnforceApplying {
			t.Fatalf("no apply: %+v", result)
		}
		if found := columnsWith(t, f.stores, "local"); len(found) == 0 {
			t.Fatal("the search finds nothing at all")
		}
		if found := columnsWith(t, f.stores, planContent); len(found) != 0 {
			t.Errorf("the text stands in %v", found)
		}
		commands := queued(t, f, now)
		if len(commands) != 1 || !slices.ContainsFunc(spellings(planContent), func(spelled string) bool {
			return strings.Contains(string(commands[0].Input), spelled)
		}) {
			t.Fatalf("the agent gets %d commands, or one without the text", len(commands))
		}
		revision, err := f.service.GetConfigurationRevision(ctx, f.operator, string(created.ID), 1)
		if err != nil || !strings.Contains(string(revision.Document), planContent) {
			t.Fatalf("an operator reads %+v, %v", revision, err)
		}
		if f.stores.Engine() != store.EngineSQLite {
			return
		}
		var path, name string
		var seq int
		if err := f.stores.DB.QueryRowContext(ctx, `PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{path, path + "-wal"} {
			data, err := os.ReadFile(file) // #nosec G304 -- the test's own database
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			for _, spelled := range spellings(planContent) {
				if strings.Contains(string(data), spelled) {
					t.Errorf("%s holds the text", file)
				}
			}
		}
	})
}
