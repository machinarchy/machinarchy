package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ImportDetail is an import with what belongs to it now.
type ImportDetail struct {
	resource.Import
	Things []ImportMember `json:"things"`
}

// ImportMember is one thing of an import.
type ImportMember struct {
	Kind string `json:"kind" enums:"env,host,template,config,assignment"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Env  string `json:"env,omitempty"`
	// Existed says that it was there before the import.
	Existed bool `json:"existed,omitempty"`
}

// ImportNumberDetail is one number with its file and list, as long as they are
// kept.
type ImportNumberDetail struct {
	Name string `json:"name"`
	resource.ImportNumber
	// TextHidden says that the caller may not read the file.
	TextHidden bool `json:"textHidden,omitempty"`
	// FileGone says that the file is no longer kept.
	FileGone bool              `json:"fileGone,omitempty"`
	File     *importfile.File  `json:"file,omitempty"`
	Files    []importfile.File `json:"files,omitempty"`
	Lines    []ImportLine      `json:"lines,omitempty"`
}

// ListImports lists the imports of the workspace: names, numbers, who and when.
func (s *ImportService) ListImports(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Import], error) {
	if err := s.mayRead(principal); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.imports.ListImports(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.Import]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}

func (s *ImportService) mayRead(principal domain.Principal) error {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return err
	}
	if principal.Scoped() {
		return domain.ErrPermissionDenied // the routes are closed to such a token
	}
	if s.imports == nil || s.environments == nil {
		return errNoImports
	}
	return nil
}

// GetImport shows an import, by ID or name, with what belongs to it.
func (s *ImportService) GetImport(ctx context.Context, principal domain.Principal, ref string) (*ImportDetail, error) {
	if err := s.mayRead(principal); err != nil {
		return nil, err
	}
	imported, err := s.imports.GetImport(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	things, err := s.imports.ListImportThings(ctx, principal.WorkspaceID, imported.ID)
	if err != nil {
		return nil, err
	}
	environments, err := s.environmentsByName(ctx, principal)
	if err != nil {
		return nil, err
	}
	detail := &ImportDetail{Import: *imported, Things: []ImportMember{}}
	for _, thing := range things {
		now, err := s.findThing(ctx, principal, environments, thingKey{thing.Kind, thing.ID})
		if err != nil {
			return nil, err
		}
		if now == nil {
			continue
		}
		member := ImportMember{Kind: thing.Kind, ID: thing.ID, Name: now.name, Existed: thing.Existed}
		for _, environment := range environments {
			if environment.ID == now.environment {
				member.Env = environment.Name
			}
		}
		detail.Things = append(detail.Things, member)
	}
	return detail, nil
}

// ListImportNumbers lists the numbers of an import, newest first.
func (s *ImportService) ListImportNumbers(ctx context.Context, principal domain.Principal, ref string, before uint64, limit int) (*resource.Page[resource.ImportNumber], error) {
	if err := s.mayRead(principal); err != nil {
		return nil, err
	}
	imported, err := s.imports.GetImport(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.imports.ListImportNumbers(ctx, principal.WorkspaceID, imported.ID, before, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.ImportNumber]{Items: found}
	if len(found) == limit {
		page.NextCursor = strconv.FormatUint(found[len(found)-1].Number, 10)
	}
	return page, nil
}

// GetImportNumber shows one number. Its file holds the programs of templates,
// so it is shown to who may run commands. Who may do so in some environments
// only sees it when everything in it stands in them (ADR-128 §7).
func (s *ImportService) GetImportNumber(ctx context.Context, principal domain.Principal, ref string, number uint64) (*ImportNumberDetail, error) {
	if err := s.mayRead(principal); err != nil {
		return nil, err
	}
	imported, err := s.imports.GetImport(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	saved, content, err := s.imports.GetImportNumber(ctx, principal.WorkspaceID, imported.ID, number)
	if err != nil && !errors.Is(err, resource.ErrImportFileGone) {
		return nil, err
	}
	detail := &ImportNumberDetail{Name: imported.Name, ImportNumber: *saved, FileGone: err != nil}
	if detail.FileGone {
		return detail, nil
	}
	var kept importContent
	if err := json.Unmarshal(content, &kept); err != nil {
		return nil, errors.New("read stored import")
	}
	readable, err := s.readsImport(ctx, principal, kept.Lines)
	if err != nil {
		return nil, err
	}
	if !readable {
		detail.TextHidden = true
		return detail, nil
	}
	detail.File, detail.Files, detail.Lines = &kept.File, kept.Files, kept.Lines
	return detail, nil
}

// Rollback brings the file of an earlier number in again, as a new number with
// the same list, question and rules (ADR-128 §6). Only ValidateOnly, ExpectHash
// and ConfirmEnvironment of the request count. Whoever may not read that file
// cannot bring it back: the list says what stands in it.
func (s *ImportService) Rollback(ctx context.Context, principal domain.Principal, ref string, number uint64, request ImportRequest) (*ImportResult, error) {
	if err := errors.Join(authorizeHostWrite(principal), s.mayRead(principal)); err != nil {
		return nil, err
	}
	old, err := s.GetImportNumber(ctx, principal, ref, number)
	switch {
	case err != nil:
		return nil, err
	case old.FileGone:
		return nil, resource.ErrImportFileGone
	case old.File == nil:
		return nil, domain.ErrPermissionDenied
	}
	return s.Import(ctx, principal, ImportRequest{File: *old.File, Files: old.Files, ValidateOnly: request.ValidateOnly, ExpectHash: request.ExpectHash,
		ConfirmEnvironment: request.ConfirmEnvironment, Source: old.Source, rollbackTo: number})
}

func (s *ImportService) readsImport(ctx context.Context, principal domain.Principal, lines []ImportLine) (bool, error) {
	if principal.Role.Allows(domain.PermissionRunsExecute) {
		return true, nil
	}
	environments, err := s.environmentsByName(ctx, principal)
	if err != nil {
		return false, err
	}
	for _, line := range lines {
		if environment := environments[strings.ToLower(line.Env)]; environment == nil || !principal.AllowsIn(domain.PermissionRunsExecute, environment.ID) {
			return false, nil
		}
	}
	return len(lines) > 0, nil
}

// environmentsByName are those that the principal sees, by lower-case name.
func (s *ImportService) environmentsByName(ctx context.Context, principal domain.Principal) (map[string]*domain.Environment, error) {
	list, err := s.environments.ListEnvironments(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, err
	}
	found := make(map[string]*domain.Environment, len(list))
	for _, environment := range list {
		if principal.SeesEnvironment(environment.ID) {
			found[strings.ToLower(environment.Name)] = environment
		}
	}
	return found, nil
}

// findThing finds a thing of an import by its ID; nil when it is gone.
func (s *ImportService) findThing(ctx context.Context, principal domain.Principal, environments map[string]*domain.Environment, key thingKey) (*thingNow, error) {
	var found thingNow
	var err error
	switch key.kind {
	case ImportEnv:
		id := parseEnvironmentID(key.id)
		for _, environment := range environments {
			if environment.ID == id {
				return &thingNow{name: environment.Name}, nil
			}
		}
		return nil, nil
	case ImportHost:
		var host *resource.Host
		if host, err = s.host.hosts.GetHost(ctx, principal.WorkspaceID, resource.ID(key.id)); err == nil {
			found = thingNow{host.Metadata.Name, host.Metadata.EnvironmentID}
		}
	case ImportTemplate:
		var template *resource.RunTemplate
		if template, err = s.templates.GetRunTemplate(ctx, principal.WorkspaceID, key.id); err == nil {
			found = thingNow{name: template.Name}
		}
	case ImportConfig:
		var configuration *resource.Configuration
		if configuration, err = s.reader.configurations.GetConfiguration(ctx, principal.WorkspaceID, key.id); err == nil {
			found = thingNow{name: configuration.Name}
		}
	case ImportAssignment:
		var assignment *resource.ConfigAssignment
		if assignment, err = s.reader.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, key.id); err == nil {
			found = thingNow{name: assignment.Name}
			if name, _, _, ok := importfile.ReadRule(assignment.Targets); ok && environments[strings.ToLower(name)] != nil {
				found.environment = environments[strings.ToLower(name)].ID
			}
		}
	}
	if gone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &found, nil
}
