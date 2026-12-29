package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ShowFile returns one path in every configuration that names it now or in an
// assigned version. The text is only for who may read the texts of
// configurations (ADR-132 §4).
func (s *ConfigReportService) ShowFile(ctx context.Context, principal domain.Principal, path string) (*File, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	walk, err := s.newFileWalk(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, err
	}
	lines, err := walk.lines(ctx, "", path)
	if err != nil {
		return nil, err
	}
	if path == "" || len(lines) == 0 {
		return nil, resource.ErrFileNotFound
	}
	names := map[int]string{}
	if s.members != nil {
		members, err := s.members.ListWorkspaceMembers(ctx, principal.WorkspaceID)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			names[m.UserID] = m.Username
		}
	}
	file := &File{Path: path}
	for _, line := range lines {
		in, err := s.fileHistory(ctx, principal, line, names)
		if err != nil {
			return nil, err
		}
		file.Configurations = append(file.Configurations, *in)
	}
	return file, nil
}

// fileVersions reads every version of a configuration and returns those in
// which the file at path changed, newest first, the newest item and the version
// that has it.
func (s *ConfigReportService) fileVersions(ctx context.Context, workspace domain.WorkspaceID, id resource.ID, path string,
	names map[int]string) ([]FileChange, *configv1.Item, uint64, error) {
	changes := []FileChange{}
	var before, newest *configv1.Item
	var version uint64
	limit := resource.PageLimit(0)
	for after := uint64(0); ; {
		page, err := s.configurations.ListConfigurationRevisions(ctx, workspace, id, after, limit)
		if err != nil {
			return nil, nil, 0, err
		}
		for i := range page {
			revision := &page[i]
			after = revision.Number
			item, err := s.fileIn(ctx, revision, path)
			if err != nil {
				return nil, nil, 0, err
			}
			if item != nil {
				newest, version = item, revision.Number
			}
			change := howChanged(before, item)
			before = item
			if change == "" {
				continue
			}
			entry := FileChange{Version: revision.Number, Change: change, At: revision.CreatedAt, By: names[revision.CreatedBy]}
			if revision.Source != nil {
				entry.Commit = revision.Source.Commit
			}
			changes = append(changes, entry)
		}
		if len(page) < limit {
			slices.Reverse(changes)
			return changes, newest, version, nil
		}
	}
}

// fileIn returns the file item at path of a listed version, or nil.
func (s *ConfigReportService) fileIn(ctx context.Context, revision *resource.ConfigurationRevision, path string) (*configv1.Item, error) {
	document := revision.Document
	// A listed version need not carry its document.
	if len(document) == 0 {
		stored, err := s.configurations.GetConfigurationRevision(ctx, revision.WorkspaceID, revision.ConfigurationID, revision.Number)
		if err != nil {
			return nil, err
		}
		document = stored.Document
	}
	files, err := fileItems(document)
	if err != nil {
		return nil, err
	}
	if item, ok := files[path]; ok {
		return &item, nil
	}
	return nil, nil //nolint:nilnil // the version has no such file
}

// howChanged compares the file in two versions that follow each other.
func howChanged(before, now *configv1.Item) string {
	switch {
	case before == nil && now != nil:
		return FileAdded
	case before != nil && now == nil:
		return FileRemoved
	case before != nil && string(before.Spec) != string(now.Spec):
		return FileChanged
	}
	return ""
}

// fileHistory adds the changes and the newest content to a line.
func (s *ConfigReportService) fileHistory(ctx context.Context, principal domain.Principal, line FileEntry, names map[int]string) (*FileOfConfiguration, error) {
	changes, shown, version, err := s.fileVersions(ctx, principal.WorkspaceID, line.ConfigurationID, line.Path, names)
	if err != nil {
		return nil, err
	}
	in := &FileOfConfiguration{FileEntry: line, Changes: changes, Version: version}
	if shown == nil {
		return in, nil
	}
	var spec configv1.FileSpec
	if err := json.Unmarshal(shown.Spec, &spec); err != nil {
		return nil, errors.New("read stored configuration item")
	}
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}
	in.FromSecret, in.Mode, in.Owner, in.Group = spec.ContentFrom != nil, text(spec.Mode), text(spec.Owner), text(spec.Group)
	if readsConfigTexts(principal) {
		in.Text = spec.Content
	} else {
		in.TextHidden = spec.Content != nil
	}
	return in, nil
}
