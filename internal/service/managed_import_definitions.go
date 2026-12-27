package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (r *importRun) saveTemplates() error {
	for _, template := range r.file.Templates {
		if err := r.saveTemplate(template); err != nil {
			return err
		}
	}
	return nil
}

func (r *importRun) saveTemplate(template importfile.Template) error {
	// Before anything is looked up: a token limited to some environments hears
	// nothing about what belongs to none, not even that it is there.
	if r.principal.Scoped() {
		r.inWorkspace(template.Place, domain.PermissionRunsExecute)
		return nil
	}
	line := ImportLine{Kind: ImportTemplate, Name: template.Name}
	current, err := r.templates.GetRunTemplate(r.ctx, r.principal.WorkspaceID, template.Name)
	switch {
	case errors.Is(err, resource.ErrRunTemplateNotFound):
		current = nil
	case err != nil:
		return err
	}
	if template.Spec.TimeoutSeconds == 0 {
		return nil // it was not read whole, which is said already
	}
	if current == nil {
		if !r.inWorkspace(template.Place, domain.PermissionRunsExecute) {
			return nil
		}
		created, first, err := resource.NewRunTemplate(r.principal.WorkspaceID, template.Name, template.Spec, r.principal.UserID, r.now)
		if err != nil {
			return r.refuse(template.Place, "", err)
		}
		if err := r.templates.CreateRunTemplate(r.ctx, created, first); err != nil {
			return err
		}
		r.join(ImportTemplate, string(created.ID), nil)
		line.Action, line.What = ImportNew, []string{"runs " + template.Spec.Program}
		r.line(line)
		return nil
	}
	taken, ok, err := r.belongs(template.Place, ImportTemplate, string(current.ID), nil, r.principal.Role.Allows(domain.PermissionRunsExecute))
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	latest, err := r.templates.GetRunTemplateRevision(r.ctx, r.principal.WorkspaceID, current.ID, current.LatestRevision)
	if err != nil {
		return err
	}
	before, err := valueLines(latest.Spec)
	if err != nil {
		return err
	}
	after, err := valueLines(template.Spec)
	if err != nil {
		return err
	}
	if slices.Equal(before, after) {
		r.unchanged(line, taken)
		return nil
	}
	if !r.inWorkspace(template.Place, domain.PermissionRunsExecute) {
		return nil
	}
	next, err := resource.NewRunTemplateRevision(r.principal.WorkspaceID, current.ID, current.LatestRevision+1, template.Spec, r.principal.UserID, r.now)
	if err != nil {
		return r.refuse(template.Place, "", err)
	}
	if err := r.templates.PublishRunTemplateRevision(r.ctx, next); err != nil {
		return err
	}
	line.Action, line.base = ImportChanged, fmt.Sprint(current.LatestRevision)
	line.What = append([]string{fmt.Sprintf("version %d", next.Number)}, taken...)
	if readsConfigTexts(r.principal) {
		line.Changes, line.ChangesCut = changedLines(before, after)
	}
	r.line(line)
	return nil
}

func (r *importRun) saveConfigs() error {
	for _, config := range r.file.Configs {
		if err := r.saveConfig(config); err != nil {
			return err
		}
	}
	return nil
}

func (r *importRun) saveConfig(config importfile.Config) error {
	if config.Parsed == nil {
		return nil // its mistakes are said already
	}
	if r.principal.Scoped() { // as in saveTemplate
		r.inWorkspace(config.Place, domain.PermissionInventoryWrite)
		return nil
	}
	line := ImportLine{Kind: ImportConfig, Name: config.Name}
	current, err := r.reader.configurations.GetConfiguration(r.ctx, r.principal.WorkspaceID, config.Name)
	switch {
	case errors.Is(err, resource.ErrConfigurationNotFound):
		current = nil
	case err != nil:
		return err
	}
	imported := &importedConfig{secrets: len(config.Parsed.SecretRefs) > 0}
	if current == nil {
		if !r.mayPublish(config) {
			return nil
		}
		created, first, err := resource.NewConfiguration(r.principal.WorkspaceID, config.Name, config.Parsed, r.principal.UserID, r.now)
		if err != nil {
			return r.refuse(config.Place, "", err)
		}
		first.Source = r.request.Source
		if err := r.reader.configurations.CreateConfiguration(r.ctx, created, first); err != nil {
			return err
		}
		imported.id, imported.latest = created.ID, 1
		r.configs[config.Name] = imported
		r.join(ImportConfig, string(created.ID), nil)
		line.Action, line.What = ImportNew, []string{countItems(len(config.Parsed.Document.Items))}
		r.line(line)
		return nil
	}
	imported.id, imported.latest = current.ID, current.LatestRevision
	r.configs[config.Name] = imported
	taken, ok, err := r.belongs(config.Place, ImportConfig, string(current.ID), nil, r.principal.Role.Allows(domain.PermissionInventoryWrite))
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	latest, err := r.reader.configurations.GetConfigurationRevision(r.ctx, r.principal.WorkspaceID, current.ID, current.LatestRevision)
	if err != nil {
		return err
	}
	if latest.SHA256 == config.Parsed.SHA256 {
		r.unchanged(line, taken)
		return nil
	}
	if !r.mayPublish(config) {
		return nil
	}
	stored, err := resource.ParseConfigurationDocument(latest.Document)
	if err != nil {
		return errors.New("read stored configuration revision")
	}
	next := resource.NewConfigurationRevision(r.principal.WorkspaceID, current.ID, current.LatestRevision+1, config.Parsed, r.principal.UserID, r.now)
	next.Source = r.request.Source
	if err := r.reader.configurations.PublishConfigurationRevision(r.ctx, next); err != nil {
		return err
	}
	imported.latest = next.Number
	line.Action, line.base = ImportChanged, fmt.Sprint(current.LatestRevision)
	before, err := itemTexts(stored)
	if err != nil {
		return err
	}
	after, err := itemTexts(config.Parsed)
	if err != nil {
		return err
	}
	for _, id := range changedItems(before, after) {
		line.What = append(line.What, "item "+id)
	}
	if len(line.What) == 0 {
		line.What = []string{"the order of the items"}
	}
	line.What = append(line.What, taken...)
	if readsConfigTexts(r.principal) {
		line.Changes, line.ChangesCut = changedLines(allLines(before), allLines(after))
	}
	r.line(line)
	return nil
}

func countItems(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

// secretProblems checks the secrets that the configurations name, for who may
// name any.
func (s *ImportService) secretProblems(ctx context.Context, principal domain.Principal, file *importfile.Import) (map[string]error, error) {
	problems := map[string]error{}
	if !maySetSecrets(principal) {
		return problems, nil
	}
	for _, config := range file.Configs {
		if config.Parsed == nil {
			continue
		}
		for _, ref := range config.Parsed.SecretRefs {
			err := s.secrets.checkItemSecret(ctx, principal, ref)
			if err != nil && !errors.Is(err, domain.ErrInvalidInput) {
				return nil, err
			}
			if err != nil {
				problems[config.Name] = err
			}
		}
	}
	return problems, nil
}

// mayPublish checks the right to store a version.
func (r *importRun) mayPublish(config importfile.Config) bool {
	if !r.inWorkspace(config.Place, domain.PermissionInventoryWrite) {
		return false
	}
	if len(config.Parsed.SecretRefs) == 0 {
		return true
	}
	if !maySetSecrets(r.principal) {
		r.wrong(config.Place, "", "it names a secret, so only a signed-in owner can bring it in, not a token")
		return false
	}
	if err := r.secretProblems[config.Name]; err != nil {
		r.wrong(config.Place, "", "%s", importfile.Plain(err))
		return false
	}
	return true
}
