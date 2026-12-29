package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// TaskExecutorPrepare installs, updates or removes the root executor service of
// an SSH Host with a login that has sudo (ADR-075 §4.4).
const TaskExecutorPrepare = "executor.prepare"

// MaxPrepareHostsAlone is how many hosts one confirmation by the only owner
// covers (ADR-133 §5).
const MaxPrepareHostsAlone = 10

// TaskExecutorLook reads the allow list of an SSH Host with the Host's own login
// and changes nothing (ADR-133 §2). Its output is an ExecutorLook.
const TaskExecutorLook = "executor.look"

const (
	defaultPrepareTimeoutSeconds = 300
	maxPrepareTimeoutSeconds     = 900
	// MaxPrepareLines is the most lines one run adds to a Host.
	MaxPrepareLines = 256
	// MaxPrepareHosts is the most Hosts one run prepares.
	MaxPrepareHosts = 50
	// maxPrepareInputBytes bounds the lists one run carries.
	maxPrepareInputBytes = 512 << 10
)

// ExecutorLook is what a look found on one Host.
type ExecutorLook struct {
	// Service says the root service is installed.
	Service bool `json:"service"`
	// List is the allow list as it is; Sum is NoAllowFile when there is none.
	List string `json:"list"`
	Sum  string `json:"sum"`
}

// NewExecutorLook names a list that was read; exists is false for a missing one.
func NewExecutorLook(service, exists bool, list string) ExecutorLook {
	look := ExecutorLook{Service: service, Sum: NoAllowFile}
	if exists {
		look.List, look.Sum = list, allowSum(list)
	}
	return look
}

// ParseExecutorLook reads the output of a look.
func ParseExecutorLook(output string) (ExecutorLook, error) {
	var look ExecutorLook
	if json.Unmarshal([]byte(output), &look) != nil || look != NewExecutorLook(look.Service, look.Sum != NoAllowFile, look.List) {
		return ExecutorLook{}, fmt.Errorf("%w: not the result of a look", ErrInvalidResource)
	}
	return look, nil
}

// PrepareInput is the input of executor.prepare: everything the approver sees and
// the Host gets. Only the controller makes one, from a look (ADR-133 §2).
type PrepareInput struct {
	// Profile is the Access Profile whose login has sudo. It is used for this
	// task only and is not the Host's own profile.
	Profile ID `json:"profile"`
	// Access says which entry that is, for whoever approves. A run from before it
	// was shown has none.
	Access *PrepareAccess `json:"access,omitempty"`
	// Look is the Operation that read the lists.
	Look ID `json:"look"`
	// Assignments are those the lines come from.
	Assignments []PrepareAssignment `json:"assignments,omitempty"`
	// Lists holds each Host once. Hosts with the same list share an entry.
	Lists []PrepareList `json:"lists"`
	// Remove uninstalls the root executor.
	Remove bool `json:"remove,omitempty"`
}

// PrepareAssignment is an assignment as it was when the run was made.
type PrepareAssignment struct {
	ID       ID     `json:"id"`
	Name     string `json:"name"`
	Revision uint64 `json:"revision"`
}

// PrepareAccess is the entry with sudo as it was when the run was made. Only its
// login in this revision signs in.
type PrepareAccess struct {
	Name     string `json:"name"`
	User     string `json:"user"`
	Revision uint64 `json:"revision"`
}

func (a *PrepareAccess) valid() bool {
	return a == nil || (strings.TrimSpace(a.Name) != "" && strings.TrimSpace(a.User) != "" && len(a.User) <= 255 && a.Revision > 0)
}

// Is says that revision is the one the approver saw.
func (a *PrepareAccess) Is(revision *AccessProfileRevision) bool {
	return a == nil || (a.User == revision.Spec.Username && a.Revision == revision.Revision)
}

// MayPrepareHosts says the run was let go by somebody who may prepare hosts: a
// second person approved it, or the only owner confirmed it with a fresh code,
// for at most MaxPrepareHostsAlone hosts (ADR-133 §5). Only executor.prepare
// asks this; a rule that wants a second person asks ApprovedBySecondPerson.
func (o *Operation) MayPrepareHosts() bool {
	if o.ApprovedBySecondPerson() {
		return true
	}
	approval := o.Status.Approval
	return o.Spec.Task.Name == TaskExecutorPrepare && approval != nil && approval.Decision == ApprovalConfirmed &&
		approval.DecidedByUserID > 0 && approval.Note != "" && len(o.Spec.Targets) <= MaxPrepareHostsAlone
}

// PrepareLogin is a Host's own login as it was when the run was made. The change
// is approved for this one only.
type PrepareLogin struct {
	User string `json:"user"`
	// Profile and Revision are the Host's own Access Profile.
	Profile  ID     `json:"profile"`
	Revision uint64 `json:"revision"`
}

func (l PrepareLogin) valid() bool {
	return strings.TrimSpace(l.User) != "" && len(l.User) <= 255 && l.Profile.Validate() == nil && l.Revision > 0
}

// PrepareList is one change of an allow list. Keep, Add and Drop say the same as
// Before and After, line by line.
type PrepareList struct {
	Hosts []ID `json:"hosts"`
	// Login is the hosts' own login, which joins or leaves the group that may use
	// the root service.
	Login PrepareLogin `json:"login"`
	// Service says the root service was there when the list was read.
	Service bool `json:"service"`
	// Before is the list that was read, with BeforeSum; the Host refuses the
	// change when it has another one by now.
	Before    string      `json:"before"`
	BeforeSum string      `json:"beforeSha256"`
	Keep      []AllowLine `json:"keep"`
	Add       []AllowLine `json:"add"`
	Drop      []string    `json:"drop"`
	// AfterSum names the list that will be written, NoAllowFile for none.
	AfterSum string `json:"afterSha256"`
}

// Lines a look shows as staying.
const (
	allowByHand = "hand"
	allowOurs   = "machinarchy"
)

// NewPrepareList works out what happens to the list of a Host that looks like
// look. Lines that are there already are not added.
func NewPrepareList(look ExecutorLook, add []AllowLine, drop []string, remove bool) (PrepareList, error) {
	file := ParseAllowFile(look.List)
	list := PrepareList{Hosts: []ID{}, Service: look.Service, Before: look.List, BeforeSum: look.Sum, Keep: []AllowLine{}, Add: []AllowLine{}, Drop: []string{}}
	if remove {
		add, drop = nil, file.Ours()
	}
	for _, line := range drop {
		if !slices.Contains(file.Ours(), line) {
			return PrepareList{}, fmt.Errorf("%w: hosts prepare did not add the line %q, so it is taken out on the host by hand", ErrInvalidResource, line)
		}
		if !slices.Contains(list.Drop, line) {
			list.Drop = append(list.Drop, line)
		}
	}
	for _, line := range add {
		if err := CheckAllowLine(line.Line); err != nil {
			return PrepareList{}, err
		}
		if line.From != AllowFromAssignment && line.From != AllowFromPerson {
			return PrepareList{}, fmt.Errorf("%w: a line comes from an assignment or a person", ErrInvalidResource)
		}
		if slices.Contains(list.Drop, line.Line) {
			return PrepareList{}, fmt.Errorf("%w: the line %q is both added and taken out", ErrInvalidResource, line.Line)
		}
		if file.Has(line.Line) || slices.ContainsFunc(list.Add, func(other AllowLine) bool { return other.Line == line.Line }) {
			continue
		}
		line.Root = AmountsToRoot(line.Line)
		list.Add = append(list.Add, line)
	}
	if len(list.Add) > MaxPrepareLines {
		return PrepareList{}, fmt.Errorf("%w: one run adds at most %d lines", ErrInvalidResource, MaxPrepareLines)
	}
	for _, line := range file.ByHand() {
		list.Keep = append(list.Keep, AllowLine{Line: line, From: allowByHand, Root: AmountsToRoot(line)})
	}
	for _, line := range file.Ours() {
		if !slices.Contains(list.Drop, line) {
			list.Keep = append(list.Keep, AllowLine{Line: line, From: allowOurs, Root: AmountsToRoot(line)})
		}
	}
	after, exists := list.after(remove)
	if len(after) > MaxAllowFileBytes {
		return PrepareList{}, fmt.Errorf("%w: the list of the host would be larger than %d KiB", ErrInvalidResource, MaxAllowFileBytes>>10)
	}
	list.AfterSum = NoAllowFile
	if exists {
		list.AfterSum = allowSum(after)
	}
	return list, nil
}

// after is the list the Host ends with. A removed service leaves a list only
// when somebody wrote something there by hand, comments included.
func (l PrepareList) after(remove bool) (text string, exists bool) {
	file := ParseAllowFile(l.Before).With(l.Add, l.Drop)
	return file.String(), !remove || file.Outside()
}

// Changes says whether a line is added or taken out.
func (l PrepareList) Changes() bool { return len(l.Add)+len(l.Drop) > 0 }

// ForHost returns the change of one Host's list and the list it ends with.
func (i PrepareInput) ForHost(id ID) (change PrepareList, after string, exists, ok bool) {
	for _, list := range i.Lists {
		if slices.Contains(list.Hosts, id) {
			after, exists = list.after(i.Remove)
			return list, after, exists, true
		}
	}
	return PrepareList{}, "", false, false
}

// ErrPrepareOutdated refuses an input that this version would not have made: from
// before ADR-133, when the whole list was replaced, or by other rules for a list.
var ErrPrepareOutdated = fmt.Errorf("%w: this executor.prepare comes from another version of machinarchy; ask for it again, with the machinarchy command of the server's version", ErrInvalidResource)

// PrepareInput returns the input of an executor.prepare task.
func (t TaskSpec) PrepareInput() (PrepareInput, error) {
	if t.Name != TaskExecutorPrepare {
		return PrepareInput{}, fmt.Errorf("%w: not an %s task", ErrInvalidResource, TaskExecutorPrepare)
	}
	return decodePrepareInput(t.Input)
}

// outdatedPrepareInput says raw is from before ADR-133.
func outdatedPrepareInput(raw json.RawMessage) bool {
	var input struct {
		Lists  json.RawMessage `json:"lists"`
		Allow  json.RawMessage `json:"allow"`
		Remove bool            `json:"remove"`
	}
	return json.Unmarshal(raw, &input) == nil && input.Lists == nil && (input.Allow != nil || input.Remove)
}

// decodePrepareInput reads the input and works every list out again, so what is
// shown, what is approved and what is written cannot differ. A list that comes out
// otherwise is ErrPrepareOutdated: such a run stays readable and never starts.
func decodePrepareInput(raw json.RawMessage) (PrepareInput, error) {
	invalid := fmt.Errorf("%w: invalid %s input", ErrInvalidResource, TaskExecutorPrepare)
	if len(raw) > maxPrepareInputBytes {
		return PrepareInput{}, fmt.Errorf("%w: the lists of these hosts are too long for one run; prepare fewer hosts at once", ErrInvalidResource)
	}
	if outdatedPrepareInput(raw) {
		return PrepareInput{}, ErrPrepareOutdated
	}
	var input PrepareInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return PrepareInput{}, invalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return PrepareInput{}, invalid
	}
	if input.Profile.Validate() != nil || input.Look.Validate() != nil || !input.Access.valid() || len(input.Lists) == 0 {
		return PrepareInput{}, invalid
	}
	seen := map[ID]bool{}
	for _, list := range input.Lists {
		if len(list.Hosts) == 0 || !list.Login.valid() {
			return PrepareInput{}, invalid
		}
		for _, id := range list.Hosts {
			if id.Validate() != nil || seen[id] {
				return PrepareInput{}, invalid
			}
			seen[id] = true
		}
		look := NewExecutorLook(list.Service, list.BeforeSum != NoAllowFile, list.Before)
		again, err := NewPrepareList(look, list.Add, list.Drop, input.Remove)
		if err != nil {
			return PrepareInput{}, fmt.Errorf("%w: %w", ErrPrepareOutdated, err)
		}
		again.Hosts, again.Login = list.Hosts, list.Login
		if !reflect.DeepEqual(again, list) {
			return PrepareInput{}, ErrPrepareOutdated
		}
	}
	if len(seen) > MaxPrepareHosts {
		return PrepareInput{}, fmt.Errorf("%w: one run prepares at most %d hosts", ErrInvalidResource, MaxPrepareHosts)
	}
	return input, nil
}

// ExecutorPrepareAuditor records what is about to be written to a Host as
// root. The change is not made when it cannot be recorded.
type ExecutorPrepareAuditor interface {
	AuditExecutorPrepare(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID, details map[string]string) error
	// AuditExecutorPrepared records how it ended.
	AuditExecutorPrepared(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID, details map[string]string) error
}
