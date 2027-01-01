package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// The root executor's allow list as a file (ADR-133 §4). `hosts prepare` owns
// one marked block of it; every other byte belongs to whoever runs the host.
const (
	allowBegin       = "# machinarchy: begin. hosts prepare changes only what stands between these two lines."
	allowEnd         = "# machinarchy: end"
	allowAssignments = "# from assignments"
	allowExtra       = "# added with --allow"
	// allowReplaced is the first line of a list that hosts prepare wrote before
	// it kept lines. It is no longer true, so it goes.
	allowReplaced = "# Written by executor.prepare; the next run replaces it.\n"

	// MaxAllowFileBytes bounds a list that is read or written. The executor
	// reads up to 64 KiB and allows nothing beyond that; a look also has to fit
	// into a target's result.
	MaxAllowFileBytes = 48 << 10
	// maxAllowLineBytes is more than the longest line of an item.
	maxAllowLineBytes = configv1.MaxPathBytes + 64
)

// AllowFile is an allow list taken apart.
type AllowFile struct {
	before, after string // everything outside the block, as it was
	assignments   []string
	extra         []string
}

// ParseAllowFile takes a list apart. A block whose marks are damaged counts as
// written by hand.
func ParseAllowFile(text string) AllowFile {
	text = strings.TrimPrefix(text, allowReplaced)
	whole := AllowFile{before: text}
	// The last pair counts: what stands before it is an older, damaged one.
	begin := lastMark(text, allowBegin)
	if begin < 0 {
		return whole
	}
	length := firstMark(text[begin:], allowEnd)
	if length < 0 {
		return whole
	}
	end := begin + length
	out := AllowFile{before: text[:begin], after: strings.TrimPrefix(text[end+len(allowEnd):], "\n")}
	target := &out.extra
	for _, line := range strings.Split(text[begin+len(allowBegin):end], "\n") {
		switch line = strings.TrimSpace(line); {
		case line == "":
		case line == allowAssignments:
			target = &out.assignments
		case line == allowExtra:
			target = &out.extra
		case strings.HasPrefix(line, "#"):
			return whole // somebody wrote a note here: it is theirs
		default:
			*target = append(*target, line)
		}
	}
	return out
}

// firstMark and lastMark find mark where it is a whole line, or say -1.
func firstMark(text, mark string) int { return markIn(text, mark, strings.Index) }

func lastMark(text, mark string) int { return markIn(text, mark, strings.LastIndex) }

func markIn(text, mark string, find func(string, string) int) int {
	at := find("\n"+text+"\n", "\n"+mark+"\n")
	return at // the added newline makes the position the one in text
}

// Outside says that something else than white space stands outside the block: a
// line or a comment somebody wrote.
func (f AllowFile) Outside() bool { return strings.TrimSpace(f.before+f.after) != "" }

// ByHand are the lines outside the block that allow something.
func (f AllowFile) ByHand() []string {
	return append(activeLines(f.before), activeLines(f.after)...)
}

// Ours are the lines in the block, those from assignments first.
func (f AllowFile) Ours() []string { return slices.Concat(f.assignments, f.extra) }

// FromAssignments are the lines of the block that an assignment needed.
func (f AllowFile) FromAssignments() []string { return slices.Clone(f.assignments) }

// Has says the list allows line already.
func (f AllowFile) Has(line string) bool {
	return slices.Contains(f.ByHand(), line) || slices.Contains(f.Ours(), line)
}

// With returns the list with lines added to the block and taken out of it.
func (f AllowFile) With(add []AllowLine, drop []string) AllowFile {
	dropped := func(line string) bool { return slices.Contains(drop, line) }
	f.assignments = slices.DeleteFunc(slices.Clone(f.assignments), dropped)
	f.extra = slices.DeleteFunc(slices.Clone(f.extra), dropped)
	for _, line := range add {
		if f.Has(line.Line) {
			continue
		}
		if line.From == AllowFromAssignment {
			f.assignments = append(f.assignments, line.Line)
		} else {
			f.extra = append(f.extra, line.Line)
		}
	}
	return f
}

// String is the file. Without lines of ours it has no block.
func (f AllowFile) String() string {
	if len(f.assignments)+len(f.extra) == 0 {
		return f.before + f.after
	}
	var out strings.Builder
	out.WriteString(f.before)
	if f.before != "" && !strings.HasSuffix(f.before, "\n") {
		out.WriteString("\n")
	}
	out.WriteString(allowBegin + "\n")
	for _, part := range []struct {
		title string
		lines []string
	}{{allowAssignments, f.assignments}, {allowExtra, f.extra}} {
		if len(part.lines) == 0 {
			continue
		}
		out.WriteString(part.title + "\n")
		for _, line := range part.lines {
			out.WriteString(line + "\n")
		}
	}
	out.WriteString(allowEnd + "\n")
	out.WriteString(f.after)
	return out.String()
}

// activeLines reads lines as the executor does.
func activeLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// allowSum names the content of a list; NoAllowFile stands for a missing one.
func allowSum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// NoAllowFile is the sum of a list that does not exist.
const NoAllowFile = "none"

// Where an added line comes from.
const (
	AllowFromAssignment = "assignment"
	AllowFromPerson     = "allow"
)

// AllowLine is one line of an allow list as hosts prepare shows it.
type AllowLine struct {
	Line string `json:"line"`
	// From says why a line is added: assignment or allow. For a line that
	// stays it is hand or machinarchy.
	From string `json:"from"`
	// Root says that the line is known to amount to root. It helps the reader;
	// other lines can lead there too.
	Root bool `json:"root,omitempty"`
}

// unprintable says that r cannot be seen: a control or formatting character, a
// space other than the plain one, or one that counts as printable and shows
// nothing (fillers, variation selectors, the empty Braille pattern). Whoever
// approves a line could not tell. sanitize.Visible spells out the same ones.
func unprintable(r rune) bool {
	return !unicode.IsPrint(r) || r == 0x2800 || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// CheckAllowLine refuses a line that hosts prepare never adds (ADR-133 §3): one
// the executor would not read as written, a folder, and the tasks that would
// give whoever holds the signing key all of root.
func CheckAllowLine(line string) error {
	refuse := func(why string) error { return fmt.Errorf("%w: the line %q %s", ErrInvalidResource, line, why) }
	if len(line) > maxAllowLineBytes {
		return fmt.Errorf("%w: a line of the allow list is at most %d bytes", ErrInvalidResource, maxAllowLineBytes)
	}
	if line == "" || line != strings.TrimSpace(line) || !utf8.ValidString(line) || strings.ContainsFunc(line, unprintable) {
		return refuse("is empty, or has an invisible character or a space at its start or end")
	}
	task, target, scoped := strings.Cut(line, " ")
	if !scoped {
		switch {
		case task == agentv1.TaskConfigObserve || task == agentv1.TaskConfigApply:
			return refuse("allows nothing: a host allows it for each item, such as config.apply file /etc/motd")
		case task == TaskExecRun || task == agentv1.TaskExecutorUpgrade:
			return refuse("cannot be added by hosts prepare: Machinarchy has no use for it, and it would give whoever holds the controller's signing key all of root")
		case task != agentv1.TaskExecutorProbe && task != agentv1.CapabilitySystemFacts:
			return refuse("names no task that the root service offers")
		}
		return nil
	}
	if task != agentv1.TaskConfigObserve && task != agentv1.TaskConfigApply {
		return refuse("names something after a task that takes nothing")
	}
	itemType, key, _ := strings.Cut(target, " ")
	valid := false
	switch itemType {
	case configv1.TypeFile, configv1.TypeDirectory:
		if strings.HasSuffix(key, "/") {
			return refuse("covers a folder: write it on the host by hand if that is wanted")
		}
		valid = path.IsAbs(key) && path.Clean(key) == key && len(key) <= configv1.MaxPathBytes
	case configv1.TypePackage:
		valid = configv1.ValidPackageName(key)
	case configv1.TypeService:
		valid = configv1.ValidServiceName(key)
	case configv1.TypeUser, configv1.TypeGroup:
		valid = configv1.ValidAccountName(key)
	default:
		return refuse("names no type of item: file, directory, package, service, user or group")
	}
	if !valid {
		return refuse("does not name one exact target")
	}
	return nil
}

// rootGroups and rootFiles are known ways from an allowed line to all of root.
var (
	rootGroups = []string{"root", "sudo", "wheel", "admin", "docker", "lxd", "incus-admin", "libvirt", "disk", "shadow"}
	rootFiles  = []string{"/etc/sudoers", "/etc/passwd", "/etc/shadow", "/etc/group", "/etc/gshadow", "/etc/crontab", "/etc/ld.so.preload", "/etc/ld.so.conf",
		"/etc/profile", "/etc/environment", "/etc/bash.bashrc", "/etc/bashrc", "/etc/rc.local", "/etc/sudo.conf", "/etc/anacrontab"}
	rootFolders = []string{"/root/", "/etc/sudoers.d/", "/etc/systemd/", "/etc/cron.d/", "/etc/cron.hourly/", "/etc/cron.daily/", "/etc/cron.weekly/", "/etc/cron.monthly/",
		"/etc/pam.d/", "/etc/ssh/", "/etc/ld.so.conf.d/", "/etc/profile.d/", "/etc/polkit-1/", "/etc/udev/", "/var/spool/cron/",
		"/etc/init.d/", "/etc/apt/apt.conf.d/", "/etc/logrotate.d/", "/etc/update-motd.d/", "/etc/modprobe.d/", "/usr/lib/", "/usr/libexec/", "/lib/systemd/", "/usr/local/lib/systemd/", "/usr/local/bin/", "/usr/local/sbin/", "/usr/bin/", "/usr/sbin/", "/bin/", "/sbin/"}
)

// AmountsToRoot says that line is a known way to all of root.
func AmountsToRoot(line string) bool {
	if line == TaskExecRun || line == agentv1.TaskExecutorUpgrade {
		return true
	}
	fields := strings.SplitN(line, " ", 3)
	if len(fields) != 3 || fields[0] != agentv1.TaskConfigApply {
		return false
	}
	key := fields[2]
	switch fields[1] {
	case configv1.TypeGroup:
		return slices.Contains(rootGroups, key)
	case configv1.TypeFile, configv1.TypeDirectory:
		if slices.Contains(rootFiles, key) {
			return true
		}
		return slices.ContainsFunc(rootFolders, func(folder string) bool {
			// A folder that holds one of them, too: whoever owns it can put
			// another one in its place, and a line by hand may end in "/".
			holds := fields[1] == configv1.TypeDirectory || strings.HasSuffix(key, "/")
			return strings.HasPrefix(key+"/", folder) || (holds && strings.HasPrefix(folder, strings.TrimSuffix(key, "/")+"/"))
		})
	}
	return false
}
