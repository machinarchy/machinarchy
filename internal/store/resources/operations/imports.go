package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const importColumns = `i.id,i.workspace_id,i.name,i.latest_number,COALESCE(n.created_at,''),COALESCE(n.created_by,0),COALESCE(n.created_by_token,0),COALESCE(n.new_things,0),COALESCE(n.changed_things,0),COALESCE(n.source,'')
	FROM imports i LEFT JOIN import_numbers n ON n.import_id=i.id AND n.number=i.latest_number`

const importNumberColumns = `number,created_at,created_by,created_by_token,new_things,changed_things,source`

func importAAD(workspaceID domain.WorkspaceID, id resource.ID, number uint64) string {
	return dataAAD(core.ColumnImport, workspaceID, string(id), strconv.FormatUint(number, 10))
}

// LockImport implements resource.ImportRepository.
func (s *Store) LockImport(ctx context.Context, workspaceID domain.WorkspaceID, name string) (*resource.Import, error) {
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, err
	}
	if err := s.core.InTx(ctx, "import", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO imports(id,workspace_id,name,latest_number) VALUES(?,?,?,0) ON CONFLICT (workspace_id,name) DO NOTHING`),
			string(id), workspaceID, name); err != nil {
			return fmt.Errorf("insert import: %w", err)
		}
		// The write holds the row, whoever made it.
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE imports SET latest_number=latest_number WHERE workspace_id=? AND name=?`), workspaceID, name); err != nil {
			return fmt.Errorf("lock import: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return s.oneImport(ctx, `i.workspace_id=? AND i.name=?`, workspaceID, name)
}

// SaveImport implements resource.ImportRepository.
func (s *Store) SaveImport(ctx context.Context, imported *resource.Import, save resource.ImportSave) error {
	number := save.Number
	if imported == nil || imported.ID.Validate() != nil || number.Number != imported.Latest.Number+1 || len(save.Content) == 0 {
		return fmt.Errorf("%w: invalid import", resource.ErrInvalidResource)
	}
	if number.Source != nil {
		if err := number.Source.Validate(); err != nil {
			return err
		}
	}
	sealed, err := s.cipher.Seal(ctx, save.Content, importAAD(imported.WorkspaceID, imported.ID, number.Number))
	if err != nil {
		return fmt.Errorf("encrypt import: %w", err)
	}
	return s.core.InTx(ctx, "import", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.nextImportNumber(ctx, tx, imported, number, sealed); err != nil {
			return err
		}
		if err := s.replaceImportThings(ctx, tx, imported, save.Things); err != nil {
			return err
		}
		details := map[string]string{"name": imported.Name, "number": strconv.FormatUint(number.Number, 10),
			"new": strconv.Itoa(number.New), "changed": strconv.Itoa(number.Changed)}
		if save.RollbackTo > 0 {
			details["rollback_to"] = strconv.FormatUint(save.RollbackTo, 10)
		}
		if number.Source != nil {
			details["commit"] = number.Source.Commit
		}
		return s.audit(ctx, tx, imported.WorkspaceID, domain.AuditImportSaved, domain.AuditTargetImport, string(imported.ID), details)
	})
}

// RemoveImport implements resource.ImportRepository.
func (s *Store) RemoveImport(ctx context.Context, imported *resource.Import, went, stayed int) error {
	return s.core.InTx(ctx, "import removal", func(ctx context.Context, tx *sql.Tx) error {
		deleted, err := tx.ExecContext(ctx, s.bind(`DELETE FROM imports WHERE workspace_id=? AND id=? AND latest_number=?`),
			imported.WorkspaceID, string(imported.ID), imported.Latest.Number)
		if err != nil {
			return fmt.Errorf("delete import: %w", err)
		}
		if err := sqldialect.RowsAffected(deleted, resource.ErrConflict); err != nil {
			return err
		}
		return s.audit(ctx, tx, imported.WorkspaceID, domain.AuditImportRemoved, domain.AuditTargetImport, string(imported.ID), map[string]string{
			"name": imported.Name, "number": strconv.FormatUint(imported.Latest.Number, 10), "removed": strconv.Itoa(went), "stayed": strconv.Itoa(stayed)})
	})
}

func (s *Store) nextImportNumber(ctx context.Context, tx *sql.Tx, imported *resource.Import, number resource.ImportNumber, sealed string) error {
	updated, err := tx.ExecContext(ctx, s.bind(`UPDATE imports SET latest_number=? WHERE workspace_id=? AND id=? AND latest_number=?`),
		number.Number, imported.WorkspaceID, string(imported.ID), imported.Latest.Number)
	if err != nil {
		return fmt.Errorf("update import: %w", err)
	}
	rows, err := updated.RowsAffected()
	if err != nil {
		return fmt.Errorf("update import: %w", err)
	}
	if rows != 1 {
		return resource.ErrConflict
	}
	source := ""
	if number.Source != nil {
		if source, err = encodeJSON(number.Source); err != nil {
			return err
		}
	}
	// #nosec G202 -- importNumberColumns is a constant.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO import_numbers(workspace_id,import_id,content_sealed,`+importNumberColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?)`),
		imported.WorkspaceID, string(imported.ID), sealed, number.Number, sqldialect.Time(number.CreatedAt),
		number.CreatedBy.UserID, number.CreatedBy.APITokenID, number.New, number.Changed, source); err != nil {
		return fmt.Errorf("insert import number: %w", err)
	}
	if number.Number <= resource.KeptImportFiles {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE import_numbers SET content_sealed='' WHERE workspace_id=? AND import_id=? AND number<=? AND content_sealed<>''`),
		imported.WorkspaceID, string(imported.ID), number.Number-resource.KeptImportFiles); err != nil {
		return fmt.Errorf("let go of old import files: %w", err)
	}
	return nil
}

func (s *Store) replaceImportThings(ctx context.Context, tx *sql.Tx, imported *resource.Import, things []resource.ImportThing) error {
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM import_things WHERE workspace_id=? AND import_id=?`), imported.WorkspaceID, string(imported.ID)); err != nil {
		return fmt.Errorf("replace what belongs to an import: %w", err)
	}
	for _, thing := range things {
		tags, err := encodeJSON(append([]string{}, thing.Tags...))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO import_things(workspace_id,kind,thing_id,import_id,existed,tags) VALUES(?,?,?,?,?,?)`),
			imported.WorkspaceID, thing.Kind, thing.ID, string(imported.ID), thing.Existed, tags); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrConflict // another import took it meanwhile
			}
			return fmt.Errorf("insert what belongs to an import: %w", err)
		}
	}
	return nil
}

// GetImport implements resource.ImportRepository.
func (s *Store) GetImport(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.Import, error) {
	if id, err := resource.ParseResourceID(ref); err == nil {
		return s.oneImport(ctx, `i.workspace_id=? AND i.id=?`, workspaceID, string(id))
	}
	return s.oneImport(ctx, `i.workspace_id=? AND i.name=?`, workspaceID, ref)
}

func (s *Store) oneImport(ctx context.Context, where string, args ...any) (*resource.Import, error) {
	found, err := s.queryImports(ctx, where, args...)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrImportNotFound
	}
	return &found[0], nil
}

// ListImports implements resource.ImportRepository.
func (s *Store) ListImports(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.Import, error) {
	return s.queryImports(ctx, `i.workspace_id=? AND i.id>? ORDER BY i.id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

// ListImportsWithin implements resource.ImportRepository.
func (s *Store) ListImportsWithin(ctx context.Context, workspaceID domain.WorkspaceID, scope resource.ImportScope, after resource.ID, limit int) ([]resource.ImportInScope, error) {
	environments := append([]int{0}, scope.Environments...) // 0 is none, so the list is never empty
	marks := core.Placeholders(len(environments))
	args := []any{workspaceID, string(after), string(scope.Only), string(scope.Only), scope.APITokenID}
	for _, id := range environments {
		args = append(args, strconv.Itoa(id))
	}
	for _, id := range environments {
		args = append(args, id)
	}
	found, err := s.queryImports(ctx, `i.workspace_id=? AND i.id>? AND (?='' OR i.id=?)
		AND (n.created_by_token=? OR EXISTS (SELECT 1 FROM import_things t WHERE t.workspace_id=i.workspace_id AND t.import_id=i.id))
		AND NOT EXISTS (SELECT 1 FROM import_things t WHERE t.workspace_id=i.workspace_id AND t.import_id=i.id AND (t.kind IN ('template','config')
			OR (t.kind='env' AND t.thing_id NOT IN (`+marks+`))
			OR (t.kind='host' AND NOT EXISTS (SELECT 1 FROM managed_hosts h WHERE h.workspace_id=t.workspace_id AND h.id=t.thing_id AND h.environment_id IN (`+marks+`)))))
		ORDER BY i.id LIMIT ?`, append(args, resource.PageLimit(limit))...)
	if err != nil {
		return nil, err
	}
	rules, err := s.importRules(ctx, workspaceID, found)
	if err != nil {
		return nil, err
	}
	out := make([]resource.ImportInScope, len(found))
	for i := range found {
		out[i] = resource.ImportInScope{Import: found[i], Rules: rules[found[i].ID]}
	}
	return out, nil
}

// importRules are the rules of the assignments of each import.
func (s *Store) importRules(ctx context.Context, workspaceID domain.WorkspaceID, imports []resource.Import) (map[resource.ID][]domain.TargetRule, error) {
	if len(imports) == 0 {
		return nil, nil
	}
	args := []any{workspaceID}
	for i := range imports {
		args = append(args, string(imports[i].ID))
	}
	// #nosec G202 -- only placeholders are added; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT t.import_id,a.targets FROM import_things t
		JOIN config_assignments a ON a.workspace_id=t.workspace_id AND a.id=t.thing_id
		WHERE t.workspace_id=? AND t.kind='assignment' AND t.import_id IN (`+core.Placeholders(len(imports))+`)`), args...)
	if err != nil {
		return nil, fmt.Errorf("query the assignments of imports: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query the assignments of imports") }()
	found := map[resource.ID][]domain.TargetRule{}
	for rows.Next() {
		var id resource.ID
		var targets string
		if err := rows.Scan(&id, &targets); err != nil {
			return nil, fmt.Errorf("read the assignments of imports: %w", err)
		}
		var rule domain.TargetRule
		if err := decodeJSON(targets, &rule); err != nil {
			return nil, err
		}
		found[id] = append(found[id], rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate the assignments of imports: %w", err)
	}
	return found, nil
}

func (s *Store) queryImports(ctx context.Context, where string, args ...any) ([]resource.Import, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+importColumns+` WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query imports: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query imports") }()
	found := []resource.Import{}
	for rows.Next() {
		var item resource.Import
		var created, source string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.Latest.Number, &created, &item.Latest.CreatedBy.UserID,
			&item.Latest.CreatedBy.APITokenID, &item.Latest.New, &item.Latest.Changed, &source); err != nil {
			return nil, fmt.Errorf("read import: %w", err)
		}
		if created != "" {
			if item.Latest.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
				return nil, err
			}
		}
		if item.Latest.Source, err = importSource(source); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate imports: %w", err)
	}
	return found, nil
}

func scanImportNumber(row core.RowScanner, number *resource.ImportNumber, more ...any) error {
	var created, source string
	if err := row.Scan(append([]any{&number.Number, &created, &number.CreatedBy.UserID, &number.CreatedBy.APITokenID, &number.New, &number.Changed, &source}, more...)...); err != nil {
		return err
	}
	var err error
	if number.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return err
	}
	number.Source, err = importSource(source)
	return err
}

func importSource(stored string) (*resource.ConfigSource, error) {
	if stored == "" {
		return nil, nil //nolint:nilnil // no source is an answer
	}
	var source resource.ConfigSource
	if err := decodeJSON(stored, &source); err != nil {
		return nil, err
	}
	return &source, nil
}

// ListImportNumbers implements resource.ImportRepository.
func (s *Store) ListImportNumbers(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, before uint64, limit int) ([]resource.ImportNumber, error) {
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+importNumberColumns+` FROM import_numbers
		WHERE workspace_id=? AND import_id=? AND (?=0 OR number<?) ORDER BY number DESC LIMIT ?`),
		workspaceID, string(id), int64(before), int64(before), resource.PageLimit(limit)) // #nosec G115 -- a number of ours
	if err != nil {
		return nil, fmt.Errorf("query import numbers: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query import numbers") }()
	found := []resource.ImportNumber{}
	for rows.Next() {
		var number resource.ImportNumber
		if err := scanImportNumber(rows, &number); err != nil {
			return nil, fmt.Errorf("read import number: %w", err)
		}
		found = append(found, number)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate import numbers: %w", err)
	}
	return found, nil
}

// GetImportNumber implements resource.ImportRepository.
func (s *Store) GetImportNumber(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, number uint64) (*resource.ImportNumber, resource.ImportContent, error) {
	var found resource.ImportNumber
	var sealed string
	err := scanImportNumber(s.core.Reader(ctx).QueryRowContext(ctx, s.bind(`SELECT `+importNumberColumns+`,content_sealed FROM import_numbers
		WHERE workspace_id=? AND import_id=? AND number=?`), workspaceID, string(id), number), &found, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, resource.ErrImportNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read import number: %w", err)
	}
	if sealed == "" {
		return &found, nil, resource.ErrImportFileGone
	}
	plain, err := s.cipher.Open(ctx, sealed, importAAD(workspaceID, id, number))
	if err != nil {
		return nil, nil, fmt.Errorf("decrypt import: %w", err)
	}
	return &found, plain, nil
}

// ListImportThings implements resource.ImportRepository.
func (s *Store) ListImportThings(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) ([]resource.ImportThing, error) {
	return s.queryImportThings(ctx, `t.workspace_id=? AND t.import_id=? ORDER BY t.kind, t.thing_id`, workspaceID, string(id))
}

// GetImportThing implements resource.ImportRepository.
func (s *Store) GetImportThing(ctx context.Context, workspaceID domain.WorkspaceID, kind, id string) (*resource.ImportThing, error) {
	found, err := s.queryImportThings(ctx, `t.workspace_id=? AND t.kind=? AND t.thing_id=?`, workspaceID, kind, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// FindImportThings implements resource.ImportRepository.
func (s *Store) FindImportThings(ctx context.Context, workspaceID domain.WorkspaceID, kind string, ids []string) ([]resource.ImportThing, error) {
	if len(ids) == 0 {
		return []resource.ImportThing{}, nil
	}
	args := []any{workspaceID, kind}
	for _, id := range ids {
		args = append(args, id)
	}
	return s.queryImportThings(ctx, `t.workspace_id=? AND t.kind=? AND t.thing_id IN (`+core.Placeholders(len(ids))+`) ORDER BY t.import_id,t.thing_id`, args...)
}

func (s *Store) queryImportThings(ctx context.Context, where string, args ...any) ([]resource.ImportThing, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT t.kind,t.thing_id,t.import_id,i.name,t.existed,t.tags
		FROM import_things t JOIN imports i ON i.id=t.import_id WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query what belongs to an import: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query import things") }()
	found := []resource.ImportThing{}
	for rows.Next() {
		var thing resource.ImportThing
		var tags string
		if err := rows.Scan(&thing.Kind, &thing.ID, &thing.ImportID, &thing.Import, &thing.Existed, &tags); err != nil {
			return nil, fmt.Errorf("read what belongs to an import: %w", err)
		}
		if err := decodeJSON(tags, &thing.Tags); err != nil {
			return nil, err
		}
		found = append(found, thing)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate what belongs to an import: %w", err)
	}
	return slices.Clip(found), nil
}
