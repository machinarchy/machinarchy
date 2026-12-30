package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Files are not a kind of thing (ADR-132 §2): everything here is read from
// configurations, assignments and checks.

// How a file changed in a version.
const (
	FileAdded   = "added"
	FileChanged = "changed"
	FileRemoved = "removed"
)

// memberDirectory names who published a version.
type memberDirectory interface {
	ListWorkspaceMembers(ctx context.Context, workspaceID domain.WorkspaceID) ([]domain.WorkspaceMember, error)
}

// asMemberDirectory reads names from the member store that environment roles
// come from, which lists members too.
func asMemberDirectory(store domain.MemberEnvironmentRoleStore) memberDirectory {
	members, _ := store.(memberDirectory)
	return members
}

// FileQuery filters the list of files.
type FileQuery struct {
	// Host, when set, keeps the files of this host and counts only it.
	Host   resource.ID
	Cursor string
	Limit  int
}

// FileEnvironment is where a file is in one environment.
type FileEnvironment struct {
	Environment string `json:"environment"`
	// Versions are the configuration versions that the assignments there use.
	Versions []uint64 `json:"versions"`
	Hosts    int      `json:"hosts"`
}

// FileEntry is one file of one configuration.
type FileEntry struct {
	Path            string            `json:"path"`
	ConfigurationID resource.ID       `json:"configurationId"`
	Configuration   string            `json:"configuration"`
	LatestVersion   uint64            `json:"latestVersion"`
	Environments    []FileEnvironment `json:"environments"`
	Hosts           int               `json:"hosts"`
	// State is what the latest checks found: "drift" when a host differs,
	// "error" when one could not be checked, "compliant" when every host was the
	// same, and otherwise "unknown".
	State string `json:"state" enums:"compliant,drift,error,unknown"`
	// CheckedAt is the oldest of the latest checks that State rests on.
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// FileChange is a version in which a file changed.
type FileChange struct {
	Version uint64    `json:"version"`
	Change  string    `json:"change" enums:"added,changed,removed"`
	At      time.Time `json:"at"`
	// By is the user name of whoever published the version; empty when the
	// account is gone.
	By     string `json:"by,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// FileOfConfiguration is one configuration's file in full.
type FileOfConfiguration struct {
	FileEntry
	// Version is the newest version that has the file: Text, Mode, Owner and
	// Group are of this one.
	Version uint64 `json:"version"`
	// Text is nil where the caller may not read it, and where the content is
	// not text of the configuration.
	Text       *string `json:"text,omitempty"`
	TextHidden bool    `json:"textHidden,omitempty"`
	FromSecret bool    `json:"fromSecret,omitempty"`
	Mode       string  `json:"mode,omitempty"`
	Owner      string  `json:"owner,omitempty"`
	Group      string  `json:"group,omitempty"`
	// Changes are newest first.
	Changes []FileChange `json:"changes"`
	// OlderVersionsLeftOut says that the configuration has more versions than
	// are read for this answer, so Changes does not reach back to the first.
	OlderVersionsLeftOut bool `json:"olderVersionsLeftOut,omitempty"`
}

// File is one path in every configuration that names it.
type File struct {
	Path           string                `json:"path"`
	Configurations []FileOfConfiguration `json:"configurations"`
}

// fileItems returns the file items of a stored document by path.
func fileItems(document json.RawMessage) (map[string]configv1.Item, error) {
	parsed, err := resource.ParseConfigurationDocument(document)
	if err != nil {
		return nil, errors.New("read stored configuration revision")
	}
	files := map[string]configv1.Item{}
	for _, item := range parsed.Document.Items {
		if item.Type != configv1.TypeFile {
			continue
		}
		var spec configv1.FileSpec
		if err := json.Unmarshal(item.Spec, &spec); err != nil {
			return nil, errors.New("read stored configuration item")
		}
		files[spec.Path] = item
	}
	return files, nil
}

// fileWalk builds the lines of one request.
type fileWalk struct {
	service      *ConfigReportService
	workspace    domain.WorkspaceID
	configs      map[resource.ID]resource.Configuration
	versions     map[resource.ID]map[uint64]map[string]configv1.Item
	targets      map[string]*resource.HostTargetSet // nil where a rule resolves to nothing
	environments map[int]string
}

func (w *fileWalk) filesOf(ctx context.Context, id resource.ID, number uint64) (map[string]configv1.Item, error) {
	if files, ok := w.versions[id][number]; ok {
		return files, nil
	}
	revision, err := w.service.configurations.GetConfigurationRevision(ctx, w.workspace, id, number)
	if err != nil {
		return nil, err
	}
	files, err := fileItems(revision.Document)
	if err != nil {
		return nil, err
	}
	if w.versions[id] == nil {
		w.versions[id] = map[uint64]map[string]configv1.Item{}
	}
	w.versions[id][number] = files
	return files, nil
}

// matched resolves a rule once, however many assignments share it.
func (w *fileWalk) matched(ctx context.Context, rule domain.TargetRule) (*resource.HostTargetSet, error) {
	key, err := json.Marshal(rule)
	if err != nil {
		return nil, err
	}
	if set, ok := w.targets[string(key)]; ok {
		return set, nil
	}
	set, err := w.service.targets.resolveTargets(ctx, w.workspace, rule)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// A rule that names something that is gone matches no host now.
		set = nil
	}
	w.targets[string(key)] = set
	return set, nil
}

func (s *ConfigReportService) newFileWalk(ctx context.Context, workspace domain.WorkspaceID) (*fileWalk, error) {
	walk := &fileWalk{service: s, workspace: workspace, configs: map[resource.ID]resource.Configuration{},
		versions: map[resource.ID]map[uint64]map[string]configv1.Item{}, targets: map[string]*resource.HostTargetSet{},
		environments: map[int]string{}}
	environments, err := s.targets.environments.ListEnvironments(ctx, workspace)
	if err != nil {
		return nil, err
	}
	for _, e := range environments {
		walk.environments[e.ID] = e.Name
	}
	limit := resource.PageLimit(0)
	for after := resource.ID(""); ; {
		page, err := s.configurations.ListConfigurations(ctx, workspace, after, limit)
		if err != nil {
			return nil, err
		}
		for _, configuration := range page {
			after = configuration.ID
			walk.configs[configuration.ID] = configuration
		}
		if len(page) < limit {
			return walk, nil
		}
	}
}

// fileLine collects what one line says while the assignments are read.
type fileLine struct {
	entry  FileEntry
	hosts  map[resource.ID]bool
	places map[int]*filePlace
	states map[string]bool
}

type filePlace struct {
	versions []uint64
	hosts    map[resource.ID]bool
}

type fileKey struct {
	configuration resource.ID
	path          string
}

// lines reads one line for each path and configuration: the files of each
// newest version and of each assigned one. only, when set, keeps one path.
func (w *fileWalk) lines(ctx context.Context, host resource.ID, only string) ([]FileEntry, error) {
	lines := map[fileKey]*fileLine{}
	line := func(configuration resource.Configuration, path string) *fileLine {
		key := fileKey{configuration.ID, path}
		found := lines[key]
		if found == nil {
			found = &fileLine{entry: FileEntry{Path: path, ConfigurationID: configuration.ID, Configuration: configuration.Name,
				LatestVersion: configuration.LatestRevision, Environments: []FileEnvironment{}},
				hosts: map[resource.ID]bool{}, places: map[int]*filePlace{}, states: map[string]bool{}}
			lines[key] = found
		}
		return found
	}
	for _, configuration := range w.configs {
		files, err := w.filesOf(ctx, configuration.ID, configuration.LatestRevision)
		if err != nil {
			return nil, err
		}
		for path := range files {
			if only == "" || path == only {
				line(configuration, path)
			}
		}
	}
	limit := resource.PageLimit(0)
	for after := resource.ID(""); ; {
		page, err := w.service.configurations.ListConfigAssignments(ctx, w.workspace, after, limit)
		if err != nil {
			return nil, err
		}
		for i := range page {
			after = page[i].ID
			if err := w.assigned(ctx, &page[i], only, line); err != nil {
				return nil, err
			}
		}
		if len(page) < limit {
			break
		}
	}
	out := make([]FileEntry, 0, len(lines))
	for _, l := range lines {
		if host != "" {
			if !l.hosts[host] {
				continue
			}
			l.keepHost(host)
		}
		out = append(out, l.finish(w.environments))
	}
	slices.SortFunc(out, func(a, b FileEntry) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Configuration, b.Configuration))
	})
	return out, nil
}

// assigned adds what one assignment says about the files of its version.
func (w *fileWalk) assigned(ctx context.Context, assignment *resource.ConfigAssignment, only string,
	line func(resource.Configuration, string) *fileLine) error {
	configuration, ok := w.configs[assignment.ConfigurationID]
	if !ok {
		return nil
	}
	files, err := w.filesOf(ctx, configuration.ID, assignment.Revision)
	if err != nil {
		return err
	}
	kept := map[string]string{} // path → item ID
	for path, item := range files {
		if only == "" || path == only {
			kept[path] = item.ID
		}
	}
	if len(kept) == 0 {
		return nil
	}
	set, err := w.matched(ctx, assignment.Targets)
	if err != nil {
		return err
	}
	if set == nil {
		// A rule that cannot be resolved is never taken as matching nothing
		// that differs: the line cannot say that all hosts are the same.
		for path := range kept {
			line(configuration, path).states["- "+DriftUnknown] = true
		}
		return nil
	}
	if len(set.Matched) == 0 {
		return nil
	}
	checked, at, err := w.lastCheck(ctx, assignment)
	if err != nil {
		return err
	}
	for path, item := range kept {
		found := line(configuration, path)
		for i := range set.Matched {
			host := set.Matched[i].Metadata
			found.add(host.ID, host.EnvironmentID, assignment.Revision, fileState(checked, host.ID, item), at)
		}
	}
	return nil
}

// lastCheck returns what the latest check of an assignment found on each host,
// and when. A check of an earlier form of the assignment says nothing.
func (w *fileWalk) lastCheck(ctx context.Context, assignment *resource.ConfigAssignment) (map[resource.ID]ConfigDriftHostView, *time.Time, error) {
	checked := map[resource.ID]ConfigDriftHostView{}
	if w.service.reconciliations == nil {
		return checked, nil, nil
	}
	drift, err := w.service.driftService.assignmentDrift(ctx, assignment, 1)
	if err != nil {
		return nil, nil, err
	}
	if drift.State != DriftAcknowledged {
		for _, host := range drift.Hosts {
			checked[host.HostID] = host
		}
	}
	return checked, drift.CheckedAt, nil
}

// add counts one host that has this file.
func (l *fileLine) add(host resource.ID, environment int, version uint64, state string, checkedAt *time.Time) {
	l.hosts[host] = true
	place := l.places[environment]
	if place == nil {
		place = &filePlace{hosts: map[resource.ID]bool{}}
		l.places[environment] = place
	}
	place.hosts[host] = true
	if !slices.Contains(place.versions, version) {
		place.versions = append(place.versions, version)
	}
	l.states[string(host)+" "+state] = true
	if state != DriftUnknown && (l.entry.CheckedAt == nil || checkedAt.Before(*l.entry.CheckedAt)) {
		l.entry.CheckedAt = checkedAt
	}
}

// fileState is what the latest check found for one item on one host.
func fileState(checked map[resource.ID]ConfigDriftHostView, host resource.ID, item string) string {
	found, ok := checked[host]
	switch {
	case !ok:
		return DriftUnknown
	case slices.Contains(found.DriftedItems, item):
		return DriftDrifted
	case found.State == DriftError:
		return DriftError
	case found.State == DriftCompliant || found.State == DriftDrifted:
		return DriftCompliant
	}
	return DriftUnknown
}

// keepHost narrows a line to one host.
func (l *fileLine) keepHost(host resource.ID) {
	l.hosts = map[resource.ID]bool{host: true}
	for environment, place := range l.places {
		if !place.hosts[host] {
			delete(l.places, environment)
			continue
		}
		place.hosts = l.hosts
	}
	for state := range l.states {
		if id, _, _ := strings.Cut(state, " "); id != string(host) {
			delete(l.states, state)
		}
	}
}

func (l *fileLine) finish(environments map[int]string) FileEntry {
	entry := l.entry
	entry.Hosts = len(l.hosts)
	for id, place := range l.places {
		slices.Sort(place.versions)
		entry.Environments = append(entry.Environments, FileEnvironment{Environment: environments[id], Versions: place.versions, Hosts: len(place.hosts)})
	}
	slices.SortFunc(entry.Environments, func(a, b FileEnvironment) int { return cmp.Compare(a.Environment, b.Environment) })
	found := map[string]bool{}
	for state := range l.states {
		_, class, _ := strings.Cut(state, " ")
		found[class] = true
	}
	// One difference is enough; "compliant" needs every host to be checked.
	switch {
	case found[DriftDrifted]:
		entry.State = DriftDrifted
	case found[DriftError]:
		entry.State = DriftError
	case found[DriftCompliant] && !found[DriftUnknown]:
		entry.State = DriftCompliant
	default:
		entry.State, entry.CheckedAt = DriftUnknown, nil
	}
	return entry
}

// ListFiles returns one page of the files that configurations name, one line
// for each path and configuration, and the cursor of the next page.
func (s *ConfigReportService) ListFiles(ctx context.Context, principal domain.Principal, query FileQuery) ([]FileEntry, string, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, "", err
	}
	offset := 0
	if query.Cursor != "" {
		n, err := strconv.Atoi(query.Cursor)
		if err != nil || n <= 0 {
			return nil, "", fmt.Errorf("%w: the cursor is not one that this list gave", domain.ErrInvalidInput)
		}
		offset = n
	}
	if query.Host != "" {
		if _, err := s.hosts.GetHost(ctx, principal.WorkspaceID, query.Host); err != nil {
			return nil, "", err
		}
	}
	walk, err := s.newFileWalk(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	lines, err := walk.lines(ctx, query.Host, "")
	if err != nil {
		return nil, "", err
	}
	limit := resource.PageLimit(query.Limit)
	from := min(offset, len(lines))
	to := min(from+limit, len(lines))
	next := ""
	if to < len(lines) {
		next = strconv.Itoa(to)
	}
	return lines[from:to], next, nil
}
