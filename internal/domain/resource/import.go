package resource

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

var (
	// ErrImportNotFound means that no import has this name or number.
	ErrImportNotFound = errors.New("there is no such import")
	// ErrImportFileGone means that the file of an old number is no longer kept.
	ErrImportFileGone = errors.New("the file of this number is no longer kept: the server keeps the last 10")
)

// KeptImportFiles is how many files the server keeps of one import.
const KeptImportFiles = 10

// The kinds of things that belong to an import.
const (
	ImportKindEnv        = "env"
	ImportKindHost       = "host"
	ImportKindTemplate   = "template"
	ImportKindConfig     = "config"
	ImportKindAssignment = "assignment"
)

// Import is what one file brought in under its name (ADR-128 §6).
type Import struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"-"`
	Name        string             `json:"name"`
	// Latest is the last number that was saved.
	Latest ImportNumber `json:"latest"`
}

// ImportNumber is one save of an import.
type ImportNumber struct {
	Number    uint64    `json:"number"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy ActorRef  `json:"createdBy"`
	New       int       `json:"new"`
	Changed   int       `json:"changed"`
	// Source is the commit that the file came from, as whoever imported it says.
	Source *ConfigSource `json:"source,omitempty"`
}

// ImportContent is what is kept, encrypted, of a number: the file with the
// files that it names, and the list. Its form belongs to the service.
type ImportContent json.RawMessage

// ImportThing says that something belongs to an import.
type ImportThing struct {
	Kind     string
	ID       string
	ImportID ID
	// Import is the name of the import, for reading only.
	Import string
	// Existed says that it was there before the import took it in, so taking
	// the import back leaves it.
	Existed bool
	// Tags are the keys that the import gave a host.
	Tags []string
}

// ImportSave is the argument of ImportRepository.SaveImport.
type ImportSave struct {
	ImportID ID
	Number   ImportNumber
	Content  ImportContent
	// Things are all that belongs to the import from now on.
	Things []ImportThing
	// RollbackTo is the number whose file was brought in again; 0 for a file
	// that somebody sent.
	RollbackTo uint64
}

// ImportScope is what a token limited to some environments may learn of.
type ImportScope struct {
	Environments []int
	APITokenID   int
	// Only looks at this import alone; empty for all.
	Only ID
}

// ImportInScope is an import that the scope may show. Rules are those of its
// assignments: a rule says itself where it stands, and the store cannot read it.
type ImportInScope struct {
	Import
	Rules []domain.TargetRule
}

// ImportRepository stores imports. Its writes belong into the transaction that
// saves the things themselves.
type ImportRepository interface {
	// LockImport finds the import of a name, or makes one without a number
	// (Latest.Number is 0), and holds it until the transaction ends, so two
	// saves of one name come one after the other.
	LockImport(ctx context.Context, workspaceID domain.WorkspaceID, name string) (*Import, error)
	// SaveImport adds the number after the latest, replaces what belongs to
	// the import, and lets go of files beyond KeptImportFiles. A thing of
	// another import is ErrConflict. It is audited.
	SaveImport(ctx context.Context, imported *Import, save ImportSave) error
	// RemoveImport deletes the import with its numbers and files; what still
	// belongs to it belongs to nothing afterwards. ErrConflict when it has
	// another latest number by now. It is audited with how many things went
	// with it and how many stayed.
	RemoveImport(ctx context.Context, imported *Import, went, stayed int) error
	// GetImport finds an import by ID or name.
	GetImport(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*Import, error)
	// ListImports returns imports ordered by ID, after the given ID.
	ListImports(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]Import, error)
	// ListImportsWithin is ListImports without those that hold something outside
	// of the scope: another environment, a host in one, or a template or
	// configuration, which belong to none. One that holds nothing is there only
	// for the token that saved it last. Assignments are for the caller to judge.
	ListImportsWithin(ctx context.Context, workspaceID domain.WorkspaceID, scope ImportScope, after ID, limit int) ([]ImportInScope, error)
	// ListImportNumbers returns the numbers below before (0: all), newest first.
	ListImportNumbers(ctx context.Context, workspaceID domain.WorkspaceID, id ID, before uint64, limit int) ([]ImportNumber, error)
	// GetImportNumber returns ErrImportFileGone with the number when its
	// content is no longer kept.
	GetImportNumber(ctx context.Context, workspaceID domain.WorkspaceID, id ID, number uint64) (*ImportNumber, ImportContent, error)
	// ListImportThings returns what belongs to an import.
	ListImportThings(ctx context.Context, workspaceID domain.WorkspaceID, id ID) ([]ImportThing, error)
	// GetImportThing says to which import something belongs; nil for none.
	GetImportThing(ctx context.Context, workspaceID domain.WorkspaceID, kind, id string) (*ImportThing, error)
	// FindImportThings returns those of the given things of one kind that
	// belong to an import.
	FindImportThings(ctx context.Context, workspaceID domain.WorkspaceID, kind string, ids []string) ([]ImportThing, error)
}
