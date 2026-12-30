package api

import (
	"context"
	"net/url"
	"time"
)

// FileEnvironment is where a file is in one environment.
type FileEnvironment struct {
	Environment string   `json:"environment" yaml:"environment"`
	Versions    []uint64 `json:"versions" yaml:"versions"`
	Hosts       int      `json:"hosts" yaml:"hosts"`
}

// FileEntry is one file of one configuration (ADR-132 §2).
type FileEntry struct {
	Path            string            `json:"path" yaml:"path"`
	ConfigurationID string            `json:"configurationId" yaml:"configurationId"`
	Configuration   string            `json:"configuration" yaml:"configuration"`
	LatestVersion   uint64            `json:"latestVersion" yaml:"latestVersion"`
	Environments    []FileEnvironment `json:"environments" yaml:"environments"`
	Hosts           int               `json:"hosts" yaml:"hosts"`
	State           string            `json:"state" yaml:"state"`
	CheckedAt       *time.Time        `json:"checkedAt,omitempty" yaml:"checkedAt,omitempty"`
}

// FileChange is a version in which a file changed.
type FileChange struct {
	Version uint64    `json:"version" yaml:"version"`
	Change  string    `json:"change" yaml:"change"`
	At      time.Time `json:"at" yaml:"at"`
	By      string    `json:"by,omitempty" yaml:"by,omitempty"`
	Commit  string    `json:"commit,omitempty" yaml:"commit,omitempty"`
}

// FileOfConfiguration is one configuration's file in full.
type FileOfConfiguration struct {
	FileEntry  `yaml:",inline"`
	Version    uint64       `json:"version" yaml:"version"`
	Text       *string      `json:"text,omitempty" yaml:"text,omitempty"`
	TextHidden bool         `json:"textHidden,omitempty" yaml:"textHidden,omitempty"`
	FromSecret bool         `json:"fromSecret,omitempty" yaml:"fromSecret,omitempty"`
	Mode       string       `json:"mode,omitempty" yaml:"mode,omitempty"`
	Owner      string       `json:"owner,omitempty" yaml:"owner,omitempty"`
	Group      string       `json:"group,omitempty" yaml:"group,omitempty"`
	Changes    []FileChange `json:"changes" yaml:"changes"`
	// OlderVersionsLeftOut says that Changes does not reach back to the first version.
	OlderVersionsLeftOut bool `json:"olderVersionsLeftOut,omitempty" yaml:"olderVersionsLeftOut,omitempty"`
}

// File is one path in every configuration that names it.
type File struct {
	Path           string                `json:"path" yaml:"path"`
	Configurations []FileOfConfiguration `json:"configurations" yaml:"configurations"`
}

// FilesClient reads the files that configurations name.
type FilesClient interface {
	ListFiles(ctx context.Context, hostID, cursor string) (Page[FileEntry], error)
	ShowFile(ctx context.Context, path string) (*File, error)
}

// ListFiles reads one page of files, of one host when hostID is set.
func (c *HTTPClient) ListFiles(ctx context.Context, hostID, cursor string) (Page[FileEntry], error) {
	values := url.Values{}
	if hostID != "" {
		values.Set("host", hostID)
	}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	var page Page[FileEntry]
	err := c.get(ctx, withQuery(managedPath("files"), values), &page)

	return page, err
}

// ShowFile reads one path in every configuration that names it.
func (c *HTTPClient) ShowFile(ctx context.Context, path string) (*File, error) {
	var file File
	if err := c.get(ctx, withQuery(managedPath("files", "entry"), url.Values{"path": {path}}), &file); err != nil {
		return nil, err
	}

	return &file, nil
}
