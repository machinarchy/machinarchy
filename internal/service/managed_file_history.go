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

// fileVersionsRead is how many of the newest versions of a configuration
// ShowFile reads: each one is opened and parsed, and any reader may ask.
const fileVersionsRead = 100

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
		in, err := s.fileHistory(ctx, principal, walk, line, names)
		if err != nil {
			return nil, err
		}
		file.Configurations = append(file.Configurations, *in)
	}
	return file, nil
}

// fileVersions reads the newest versions of a configuration, up to latest, and
// returns those in which the file at path changed, newest first, the newest
// item and the version that has it. The version before the window is read only
// to say what the oldest one in it changed.
func (s *ConfigReportService) fileVersions(ctx context.Context, workspace domain.WorkspaceID, id resource.ID, path string,
	latest uint64, names map[int]string) ([]FileChange, *configv1.Item, uint64, error) {
	changes := []FileChange{}
	var before, newest *configv1.Item
	var version, leftOut uint64
	if latest > fileVersionsRead {
		leftOut = latest - fileVersionsRead
	}
	// At most fileVersionsRead+1 versions, which is one page.
	page, err := s.configurations.ListConfigurationRevisions(ctx, workspace, id, max(leftOut, 1)-1, fileVersionsRead+1)
	if err != nil {
		return nil, nil, 0, err
	}
	for i := range page {
		revision := &page[i]
		item, err := s.fileIn(ctx, revision, path)
		if err != nil {
			return nil, nil, 0, err
		}
		if item != nil {
			newest, version = item, revision.Number
		}
		change := howChanged(before, item)
		before = item
		if change == "" || revision.Number <= leftOut {
			continue
		}
		entry := FileChange{Version: revision.Number, Change: change, At: revision.CreatedAt, By: names[revision.CreatedBy]}
		if revision.Source != nil {
			entry.Commit = revision.Source.Commit
		}
		changes = append(changes, entry)
	}
	slices.Reverse(changes)
	return changes, newest, version, nil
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
func (s *ConfigReportService) fileHistory(ctx context.Context, principal domain.Principal, walk *fileWalk, line FileEntry,
	names map[int]string) (*FileOfConfiguration, error) {
	changes, shown, version, err := s.fileVersions(ctx, principal.WorkspaceID, line.ConfigurationID, line.Path, line.LatestVersion, names)
	if err != nil {
		return nil, err
	}
	if shown == nil {
		// Only an assignment of a version older than those read has the file.
		if shown, version, err = walk.assignedItem(ctx, line); err != nil {
			return nil, err
		}
	}
	in := &FileOfConfiguration{FileEntry: line, Changes: changes, Version: version,
		OlderVersionsLeftOut: line.LatestVersion > fileVersionsRead}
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

// assignedItem is the file of a line in the newest version that an assignment
// of it uses, or nil.
func (w *fileWalk) assignedItem(ctx context.Context, line FileEntry) (*configv1.Item, uint64, error) {
	var newest uint64
	for _, environment := range line.Environments {
		for _, number := range environment.Versions {
			newest = max(newest, number)
		}
	}
	if newest == 0 {
		return nil, 0, nil
	}
	files, err := w.filesOf(ctx, line.ConfigurationID, newest)
	if err != nil {
		return nil, 0, err
	}
	if item, ok := files[line.Path]; ok {
		return &item, newest, nil
	}
	return nil, 0, nil
}
