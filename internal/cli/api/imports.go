package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ImportClient is the surface of `machinarchy import` (ADR-128). A server that
// predates imports answers with 404.
type ImportClient interface {
	// Import makes the list of what a file changes, and saves it unless the
	// request says ValidateOnly. A file with mistakes is an *ImportMistakes.
	Import(ctx context.Context, request ImportRequest) (*ImportResult, error)
	// RollbackImport is Import with the file of an earlier number.
	RollbackImport(ctx context.Context, ref string, request ImportRollback) (*ImportResult, error)
	// RemoveImport takes an import back, or lists what would go and what stays.
	RemoveImport(ctx context.Context, ref string, request ImportRemovalRequest) (*ImportRemoval, error)
	ListImports(ctx context.Context, cursor string) (Page[Import], error)
	// GetImport finds an import by name or ID.
	GetImport(ctx context.Context, ref string) (*ImportDetail, error)
	ListImportNumbers(ctx context.Context, ref, cursor string) (Page[ImportNumber], error)
	// Export writes the file of an import from what the server has now; without
	// a name, everything. With folder, the texts of files are files of their own.
	Export(ctx context.Context, name string, folder bool) (*ImportExport, error)
}

// ImportExport is a file made from what the server has now.
type ImportExport struct {
	File    NamedFile       `json:"file" yaml:"file"`
	Files   []NamedFile     `json:"files,omitempty" yaml:"files,omitempty"`
	LeftOut []ImportLeftOut `json:"leftOut,omitempty" yaml:"leftOut,omitempty"`
	Notes   []string        `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// ImportLeftOut is a thing that the file cannot say, with the reason.
type ImportLeftOut struct {
	Kind string `json:"kind" yaml:"kind"`
	Name string `json:"name" yaml:"name"`
	Env  string `json:"env,omitempty" yaml:"env,omitempty"`
	Why  string `json:"why" yaml:"why"`
}

// NamedFile is a text with its name beside the file that names it.
type NamedFile struct {
	Name string `json:"name" yaml:"name"`
	Text string `json:"text" yaml:"text"`
}

// ImportRequest is an import file with the files that it names.
type ImportRequest struct {
	File               NamedFile   `json:"file"`
	Files              []NamedFile `json:"files,omitempty"`
	ValidateOnly       bool        `json:"validateOnly,omitempty"`
	ExpectHash         string      `json:"expectHash,omitempty"`
	ConfirmEnvironment []string    `json:"confirmEnvironment,omitempty"`
	// Source is the Git commit that the files came from. An older server
	// refuses it, so it is only sent when it is known.
	Source *ConfigSource `json:"source,omitempty"`
}

// ImportRollback brings the file of an earlier number in again.
type ImportRollback struct {
	To                 uint64   `json:"to"`
	ValidateOnly       bool     `json:"validateOnly,omitempty"`
	ExpectHash         string   `json:"expectHash,omitempty"`
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// ImportRemovalRequest takes an import back.
type ImportRemovalRequest struct {
	ValidateOnly       bool     `json:"validateOnly,omitempty"`
	ExpectHash         string   `json:"expectHash,omitempty"`
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// ImportRemovalLine is one thing of the import: it goes, or it stays for the
// reason in Why.
type ImportRemovalLine struct {
	Action string `json:"action" yaml:"action"`
	Kind   string `json:"kind" yaml:"kind"`
	Name   string `json:"name" yaml:"name"`
	Env    string `json:"env,omitempty" yaml:"env,omitempty"`
	Why    string `json:"why,omitempty" yaml:"why,omitempty"`
}

// ImportRemoval is the list of a removal, and what it did.
type ImportRemoval struct {
	Name               string              `json:"name" yaml:"name"`
	ValidateOnly       bool                `json:"validateOnly" yaml:"validateOnly"`
	Lines              []ImportRemovalLine `json:"lines" yaml:"lines"`
	ConfirmEnvironment []string            `json:"confirmEnvironment,omitempty" yaml:"confirmEnvironment,omitempty"`
	Hash               string              `json:"hash" yaml:"hash"`
}

// ImportLine is one thing of an import. Action is new, changed, same, taken
// (as the file says already, and now a part of the import) or left (not in the
// file any more, and it stays).
type ImportLine struct {
	Action     string   `json:"action" yaml:"action"`
	Kind       string   `json:"kind" yaml:"kind"`
	Name       string   `json:"name" yaml:"name"`
	Env        string   `json:"env,omitempty" yaml:"env,omitempty"`
	What       []string `json:"what,omitempty" yaml:"what,omitempty"`
	Changes    []string `json:"changes,omitempty" yaml:"changes,omitempty"`
	ChangesCut bool     `json:"changesCut,omitempty" yaml:"changesCut,omitempty"`
}

// ImportEffect is something that acts by itself after the save.
type ImportEffect struct {
	Kind  string   `json:"kind" yaml:"kind"`
	Name  string   `json:"name" yaml:"name"`
	Hosts []string `json:"hosts,omitempty" yaml:"hosts,omitempty"`
}

// ImportTodo is what is left to do by hand: access, trust, prepare or plan.
type ImportTodo struct {
	Kind  string   `json:"kind" yaml:"kind"`
	Names []string `json:"names" yaml:"names"`
	// The rest is for "prepare". Assignments are those whose lines hosts of
	// Names lack; Agent are the hosts of Names with the agent, where the lines
	// of AgentAssignments are added by hand; Seen says how old the list of a
	// host is that lacks lines.
	Assignments      []string         `json:"assignments,omitempty" yaml:"assignments,omitempty"`
	Agent            []string         `json:"agent,omitempty" yaml:"agent,omitempty"`
	AgentAssignments []string         `json:"agentAssignments,omitempty" yaml:"agentAssignments,omitempty"`
	Seen             []ImportHostSeen `json:"seen,omitempty" yaml:"seen,omitempty"`
}

// ImportHostSeen is when the allow list of a host was last read or written.
type ImportHostSeen struct {
	Host string    `json:"host" yaml:"host"`
	At   time.Time `json:"at" yaml:"at"`
}

// ImportResult is the list of an import, and what a save did.
type ImportResult struct {
	Name               string         `json:"name" yaml:"name"`
	ValidateOnly       bool           `json:"validateOnly" yaml:"validateOnly"`
	Number             uint64         `json:"number" yaml:"number"`
	Changes            bool           `json:"changes" yaml:"changes"`
	Lines              []ImportLine   `json:"lines" yaml:"lines"`
	Afterwards         []ImportEffect `json:"afterwards,omitempty" yaml:"afterwards,omitempty"`
	LeftToDo           []ImportTodo   `json:"leftToDo,omitempty" yaml:"leftToDo,omitempty"`
	ConfirmEnvironment []string       `json:"confirmEnvironment,omitempty" yaml:"confirmEnvironment,omitempty"`
	Notes              []string       `json:"notes,omitempty" yaml:"notes,omitempty"`
	Hash               string         `json:"hash" yaml:"hash"`
}

// Import is what one file brought in under its name.
type Import struct {
	ID     string       `json:"id" yaml:"id"`
	Name   string       `json:"name" yaml:"name"`
	Latest ImportNumber `json:"latest" yaml:"latest"`
}

// ImportNumber is one save of an import.
type ImportNumber struct {
	Number    uint64        `json:"number" yaml:"number"`
	CreatedAt time.Time     `json:"createdAt" yaml:"createdAt"`
	CreatedBy PlanActor     `json:"createdBy" yaml:"createdBy"`
	New       int           `json:"new" yaml:"new"`
	Changed   int           `json:"changed" yaml:"changed"`
	Source    *ConfigSource `json:"source,omitempty" yaml:"source,omitempty"`
}

// ImportMember is a thing that belongs to an import.
type ImportMember struct {
	Kind    string `json:"kind" yaml:"kind"`
	ID      string `json:"id" yaml:"id"`
	Name    string `json:"name" yaml:"name"`
	Env     string `json:"env,omitempty" yaml:"env,omitempty"`
	Existed bool   `json:"existed,omitempty" yaml:"existed,omitempty"`
}

// ImportDetail is an import with what belongs to it now.
type ImportDetail struct {
	Import `yaml:",inline"`
	Things []ImportMember `json:"things" yaml:"things"`
}

// ImportMistake is one thing to fix in a file. Its texts come from the server
// and may quote the file.
type ImportMistake struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Thing   string `json:"thing"`
	Message string `json:"message"`
}

// ImportMistakes is the refusal of a file. Nothing was saved.
type ImportMistakes struct {
	Mistakes []ImportMistake
	err      *Error
}

func (e *ImportMistakes) Error() string { return e.err.Error() }
func (e *ImportMistakes) Unwrap() error { return e.err }

// importMistakes finds the list in a refusal, or gives err back.
func importMistakes(err error) error {
	var refused *Error
	if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest {
		return err
	}
	var body struct {
		Mistakes []ImportMistake `json:"mistakes"`
	}
	if json.Unmarshal(refused.Body, &body) != nil || len(body.Mistakes) == 0 {
		return err
	}

	return &ImportMistakes{Mistakes: body.Mistakes, err: refused}
}

func (c *HTTPClient) Import(ctx context.Context, request ImportRequest) (*ImportResult, error) {
	var result ImportResult
	if err := c.request(ctx, http.MethodPost, managedPath("imports"), request, &result); err != nil {
		return nil, importMistakes(err)
	}

	return &result, nil
}

func (c *HTTPClient) RollbackImport(ctx context.Context, ref string, request ImportRollback) (*ImportResult, error) {
	var result ImportResult
	if err := c.request(ctx, http.MethodPost, managedPath("imports", ref, "rollback"), request, &result); err != nil {
		return nil, importMistakes(err)
	}

	return &result, nil
}

func (c *HTTPClient) RemoveImport(ctx context.Context, ref string, request ImportRemovalRequest) (*ImportRemoval, error) {
	var result ImportRemoval
	if err := c.request(ctx, http.MethodPost, managedPath("imports", ref, "remove"), request, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

func (c *HTTPClient) ListImports(ctx context.Context, cursor string) (Page[Import], error) {
	var page Page[Import]
	err := c.get(ctx, cursorPath(managedPath("imports"), cursor), &page)

	return page, err
}

func (c *HTTPClient) GetImport(ctx context.Context, ref string) (*ImportDetail, error) {
	var detail ImportDetail
	if err := c.get(ctx, managedPath("imports", ref), &detail); err != nil {
		return nil, err
	}

	return &detail, nil
}

func (c *HTTPClient) ListImportNumbers(ctx context.Context, ref, cursor string) (Page[ImportNumber], error) {
	var page Page[ImportNumber]
	err := c.get(ctx, cursorPath(managedPath("imports", ref, "numbers"), cursor), &page)

	return page, err
}

func (c *HTTPClient) Export(ctx context.Context, name string, folder bool) (*ImportExport, error) {
	var export ImportExport
	query := url.Values{"folder": {strconv.FormatBool(folder)}}
	if name != "" {
		query.Set("name", name)
	}
	if err := c.get(ctx, managedPath("export")+"?"+query.Encode(), &export); err != nil {
		return nil, err
	}

	return &export, nil
}
