package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type thingKey struct{ kind, id string }

// importContent is what is kept of a number.
type importContent struct {
	File  importfile.File   `json:"file"`
	Files []importfile.File `json:"files,omitempty"`
	Lines []ImportLine      `json:"lines"`
}

// start takes the import of this name, and holds it until the transaction ends.
func (r *importRun) start() error {
	r.held = map[thingKey]resource.ImportThing{}
	if r.file.Name == "" {
		r.imported = &resource.Import{} // the file has no right name, which is said already
		return nil
	}
	var err error
	if r.imported, err = r.imports.LockImport(r.ctx, r.principal.WorkspaceID, r.file.Name); err != nil {
		return err
	}
	things, err := r.imports.ListImportThings(r.ctx, r.principal.WorkspaceID, r.imported.ID)
	if err != nil {
		return err
	}
	for _, thing := range things {
		r.held[thingKey{thing.Kind, thing.ID}] = thing
	}
	r.ctx = domain.WithAuditImport(r.ctx, r.imported.Name, r.imported.Latest.Number+1)
	return nil
}

// mayChangeImport refuses a name whose import holds things that the principal
// may not change: with a smaller file they would leave it unseen. To a token that
// may not know of the import, its name is only taken: also when it holds nothing
// any more and somebody else saved it.
func (r *importRun) mayChangeImport() error {
	if r.imported.Latest.Number > 0 {
		seen, err := r.seesImport(r.ctx, r.principal, r.imported)
		if err != nil {
			return err
		}
		if !seen {
			r.wrong(importfile.Place{File: r.request.File.Name, Line: 1, Thing: "name"}, "", "this name is taken; use another")
			return nil
		}
	}
	if len(r.held) == 0 || r.principal.Role.Allows(domain.PermissionInventoryWrite) && !r.principal.Scoped() {
		return nil
	}
	for key := range r.held {
		thing, err := r.thingNow(key)
		if err != nil {
			return err
		}
		if thing != nil && (thing.environment == 0 || !r.principal.AllowsIn(domain.PermissionInventoryWrite, thing.environment)) {
			r.wrong(importfile.Place{File: r.request.File.Name, Line: 1, Thing: "name"}, "",
				"the import %q holds things that you may not change; use another name", r.file.Name)
			return nil
		}
	}
	return nil
}

// thingNow is a thing as it is now.
type thingNow struct {
	name        string
	environment int // 0 for a thing of the whole workspace, or of several environments
	// outside marks an environment that the principal may not know of.
	outside bool
}

// thingNow finds a thing of an import; nil when it is gone.
func (r *importRun) thingNow(key thingKey) (*thingNow, error) {
	return r.findThing(r.ctx, r.principal, r.envs, key)
}

// join makes a new thing a part of the import.
func (r *importRun) join(kind, id string, tags []string) {
	r.things = append(r.things, resource.ImportThing{Kind: kind, ID: id, ImportID: r.imported.ID, Tags: tags})
}

// belongs makes a thing that is there already a part of the import. ok is false
// after a mistake: it belongs to another one. taken says so in words when it is
// new to this import. A thing that the principal may not change stays outside.
func (r *importRun) belongs(at importfile.Place, kind, id string, tags []string, mayChange bool) (taken []string, ok bool, err error) {
	if thing, held := r.held[thingKey{kind, id}]; held {
		thing.Tags = tags
		r.things = append(r.things, thing)
		return nil, true, nil
	}
	thing, err := r.imports.GetImportThing(r.ctx, r.principal.WorkspaceID, kind, id)
	if err != nil {
		return nil, false, err
	}
	switch {
	case thing != nil && r.principal.Scoped():
		r.wrong(at, "", "it belongs to another import")
		return nil, false, nil
	case thing != nil:
		r.wrong(at, "", "it belongs to the import %q. Change it there, or take it out of that file first", thing.Import)
		return nil, false, nil
	case !mayChange || r.imported.ID == "":
		return nil, true, nil
	}
	r.things = append(r.things, resource.ImportThing{Kind: kind, ID: id, ImportID: r.imported.ID, Existed: true, Tags: tags})
	return []string{"was there before, belongs to this import now"}, true, nil
}

// unchanged adds the line of a thing that is as the file says.
func (r *importRun) unchanged(line ImportLine, taken []string) {
	line.Action, line.What = ImportSame, nil
	if len(taken) > 0 {
		line.Action, line.What = ImportTaken, taken
	}
	r.line(line)
}

// leave lists what belonged to the import and is not in the file any more.
func (r *importRun) leave() error {
	if len(r.mistakes) > 0 {
		return nil // a line that was not understood is not one that is gone
	}
	for _, thing := range r.things {
		delete(r.held, thingKey{thing.Kind, thing.ID})
	}
	var lines []ImportLine
	for key := range r.held {
		thing, err := r.thingNow(key)
		if err != nil {
			return err
		}
		if thing == nil {
			continue
		}
		line := ImportLine{Action: ImportLeft, Kind: key.kind, Name: thing.name, base: key.id}
		for _, environment := range r.envs {
			if environment.ID == thing.environment {
				line.Env = environment.Name
			}
		}
		lines = append(lines, line)
	}
	slices.SortFunc(lines, compareImportLines)
	r.result.Lines = append(r.result.Lines, lines...)
	return nil
}

func compareImportLines(a, b ImportLine) int {
	order := []string{ImportEnv, ImportHost, ImportTemplate, ImportConfig, ImportAssignment}
	if byKind := slices.Index(order, a.Kind) - slices.Index(order, b.Kind); byKind != 0 {
		return byKind
	}
	switch {
	case a.Name+"\x00"+a.Env < b.Name+"\x00"+b.Env:
		return -1
	case a.Name == b.Name && a.Env == b.Env:
		return 0
	}
	return 1
}

// remember stores the number, unless nothing changes.
func (r *importRun) remember() error {
	if !r.result.Changes {
		return nil
	}
	content, err := json.Marshal(importContent{r.request.File, r.request.Files, r.result.Lines})
	if err != nil {
		return fmt.Errorf("encode import: %w", err)
	}
	number := resource.ImportNumber{Number: r.result.Number, CreatedAt: r.now, CreatedBy: actorOf(r.principal), Source: r.request.Source}
	for _, line := range r.result.Lines {
		switch line.Action {
		case ImportNew:
			number.New++
		case ImportChanged:
			number.Changed++
		}
	}
	return r.imports.SaveImport(r.ctx, r.imported, resource.ImportSave{Number: number, Content: content, Things: r.things, RollbackTo: r.request.rollbackTo})
}

// parseEnvironmentID reads the ID of an environment as import_things keeps it.
func parseEnvironmentID(id string) int {
	number, err := strconv.Atoi(id)
	if err != nil {
		return 0
	}
	return number
}

func gone(err error) bool {
	return errors.Is(err, resource.ErrHostNotFound) || errors.Is(err, resource.ErrRunTemplateNotFound) ||
		errors.Is(err, resource.ErrConfigurationNotFound) || errors.Is(err, resource.ErrConfigAssignmentNotFound)
}
