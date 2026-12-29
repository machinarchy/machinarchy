package configs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// sealBatch is how many texts are held in memory at once.
const sealBatch = 200

// storedText is one text that an earlier release stored as it is.
type storedText struct {
	workspaceID   domain.WorkspaceID
	first, second string
	text          string
}

// SealConfigurations seals the texts that releases before this one stored as
// they are: revisions of Configurations and signed catalogs. It runs once,
// inside the migration that renames their columns, so all of them are sealed
// or none, and a plain text found later is refused.
func SealConfigurations(ctx context.Context, tx *sql.Tx, dialect sqldialect.Dialect, cipher *core.DataCipher) error {
	revisions := storedColumn{
		aad: func(t storedText) string { return dataAAD(columnConfiguration, t.workspaceID, t.first, t.second) },
		// The order names the table: PostgreSQL would take a bare number for the
		// text of the first line, put 10 before 2, and the next batch would skip.
		query: `SELECT workspace_id,configuration_id,CAST(number AS TEXT),document_sealed FROM configuration_revisions
			WHERE (workspace_id,configuration_id,number) > (?,?,CAST(? AS BIGINT)) ORDER BY workspace_id,configuration_id,configuration_revisions.number LIMIT ?`,
		update: `UPDATE configuration_revisions SET document_sealed=? WHERE workspace_id=? AND configuration_id=? AND number=CAST(? AS BIGINT)`,
		from:   storedText{second: "0"},
	}
	catalogs := storedColumn{
		aad: func(t storedText) string {
			return catalogAAD(&resource.ConfigCatalog{WorkspaceID: t.workspaceID, AssignmentID: resource.ID(t.first), HostID: resource.ID(t.second)})
		},
		query: `SELECT workspace_id,assignment_id,host_id,envelope_sealed FROM config_catalogs
			WHERE 0<=? AND (assignment_id,host_id) > (?,?) ORDER BY assignment_id,host_id LIMIT ?`,
		update: `UPDATE config_catalogs SET envelope_sealed=? WHERE workspace_id=? AND assignment_id=? AND host_id=?`,
	}
	inputs := storedColumn{
		aad: func(t storedText) string { return dataAAD(core.ColumnAgentInput, 0, t.first, t.second) },
		query: `SELECT 0,agent_id,ack_id,input FROM agent_result_acks
			WHERE 0=? AND input <> '' AND (agent_id,ack_id) > (?,?) ORDER BY agent_id,ack_id LIMIT ?`,
		update: `UPDATE agent_result_acks SET input=? WHERE 0=? AND agent_id=? AND ack_id=?`,
	}
	for name, column := range map[string]storedColumn{"configuration revisions": revisions, "config catalogs": catalogs, "agent commands": inputs} {
		if err := sealStored(ctx, tx, dialect, cipher, column); err != nil {
			return fmt.Errorf("seal %s: %w", name, err)
		}
	}
	return nil
}

// storedColumn is a column whose texts are to be sealed.
type storedColumn struct {
	aad func(storedText) string
	// query reads the texts after a key, in the order of the primary key, and
	// update finds one by it: with 1 GB of texts, a search through the table for
	// every batch takes longer than a migration may.
	query, update string
	from          storedText
}

func sealStored(ctx context.Context, tx *sql.Tx, dialect sqldialect.Dialect, cipher *core.DataCipher, column storedColumn) error {
	last := column.from
	for {
		batch, err := storedTexts(ctx, tx, dialect.Bind(column.query), last)
		if err != nil || len(batch) == 0 {
			return err
		}
		if cipher == nil {
			return errors.New("the texts need the encryption key")
		}
		for _, t := range batch {
			sealed, err := cipher.Seal(ctx, []byte(t.text), column.aad(t))
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, dialect.Bind(column.update), sealed, t.workspaceID, t.first, t.second); err != nil {
				return err
			}
			last = t
		}
	}
}

func storedTexts(ctx context.Context, tx *sql.Tx, query string, after storedText) ([]storedText, error) {
	rows, err := tx.QueryContext(ctx, query, after.workspaceID, after.first, after.second, sealBatch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var found []storedText
	for rows.Next() {
		var t storedText
		if err := rows.Scan(&t.workspaceID, &t.first, &t.second, &t.text); err != nil {
			return nil, err
		}
		found = append(found, t)
	}
	return found, rows.Err()
}
