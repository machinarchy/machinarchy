package hosts

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// groupTag begins the tag of a group: a host of the group web gets
// group-web=true. A host can be in many groups, so one tag group=... would not
// do.
const groupTag = "group-"

// The groups that Ansible makes itself; they say nothing about a host.
var madeGroups = map[string]bool{"all": true, "ungrouped": true}

type ansibleVar struct {
	where, value string
	// closed: encrypted with Ansible Vault, or not a plain value.
	closed bool
}

type ansibleVars map[string]ansibleVar

type ansibleHost struct {
	where  string
	vars   ansibleVars
	groups map[string]bool
}

type ansibleGroup struct {
	vars    ansibleVars
	parents map[string]bool
}

type inventory struct {
	source
	hosts  map[string]*ansibleHost
	order  []string
	groups map[string]*ansibleGroup
	// unread are the names of variables that say nothing to us.
	unread map[string]bool
	nodes  int
}

// The variables that say how a host is reached, with their old names.
var ansibleNames = map[string]string{
	"ansible_host": "host", "ansible_ssh_host": "host",
	"ansible_port": "port", "ansible_ssh_port": "port",
	"ansible_user": "user", "ansible_ssh_user": "user",
	"ansible_connection": "connection", "ansible_ssh_private_key_file": "key", "ansible_private_key_file": "key",
	"ansible_ssh_common_args": "common args", "ansible_ssh_extra_args": "extra args", "ansible_ssh_args": "args",
}

// parseAnsible reads a static inventory, INI or YAML. path is "" for standard
// input. It never runs a script and never connects.
func parseAnsible(data []byte, path string) (source, error) {
	if bytes.HasPrefix(data, []byte("#!")) {
		return source{}, lineError("line 1", "this is a script (a dynamic inventory); it is not run. Import a plain inventory file")
	}
	inv := inventory{hosts: map[string]*ansibleHost{}, groups: map[string]*ansibleGroup{}, unread: map[string]bool{}}
	read := inv.readINI
	if isYAMLInventory(data, path) {
		read = inv.readYAML
	}
	if err := read(data); err != nil {
		return source{}, err
	}
	for _, name := range inv.order {
		inv.host(name)
	}
	if len(inv.unread) > 0 {
		names := slices.Sorted(maps.Keys(inv.unread))
		more := ""
		if len(names) > 10 {
			names, more = names[:10], fmt.Sprintf(" and %d more", len(names)-10)
		}
		inv.note("", "Other variables are not read: %s%s", shortenTo(strings.Join(names, ", "), 400), more)
	}
	if path != "" {
		for _, folder := range []string{"group_vars", "host_vars"} {
			if info, err := os.Stat(filepath.Join(filepath.Dir(path), folder)); err == nil && info.IsDir() {
				inv.note("", "The folder %s is not read", folder)
			}
		}
	}

	return inv.source, nil
}

var yamlKeyLine = regexp.MustCompile(`^["']?[A-Za-z0-9_.-]+["']?:(\s|$)`)

func isYAMLInventory(data []byte, path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml", ".json":
		return true
	case ".ini":
		return false
	}
	for _, line := range lines(data) {
		text := strings.TrimSpace(line)
		if text == "" || text[0] == '#' || text[0] == ';' {
			continue
		}

		return text == "---" || text[0] == '{' || yamlKeyLine.MatchString(text)
	}

	return false
}

// groupsLeft refuses more groups than an inventory has: each host asks all that
// it is in.
func (inv *inventory) groupsLeft(where string) error {
	if len(inv.groups) > maxNamedHosts {
		return lineError(where, "the file names more than %d groups; import a part of it", maxNamedHosts)
	}

	return nil
}

func (inv *inventory) group(name string) *ansibleGroup {
	g := inv.groups[name]
	if g == nil {
		g = &ansibleGroup{vars: ansibleVars{}, parents: map[string]bool{}}
		inv.groups[name] = g
	}

	return g
}

// addHosts expands a name such as web[01:10] and puts the hosts in the group.
func (inv *inventory) addHosts(where, name, group string, vars ansibleVars) error {
	names, err := expandRange(name)
	if err != nil {
		return lineError(where, "%s", err)
	}
	if err := inv.count(where, len(names)); err != nil {
		return err
	}
	for _, name := range names {
		h := inv.hosts[name]
		if h == nil {
			h = &ansibleHost{where: where, vars: ansibleVars{}, groups: map[string]bool{}}
			inv.hosts[name] = h
			inv.order = append(inv.order, name)
		}
		h.groups[group] = true
		maps.Copy(h.vars, vars)
	}

	return nil
}

func (inv *inventory) setVar(vars ansibleVars, name string, value ansibleVar) {
	if short, found := ansibleNames[name]; found {
		vars[short] = value
	} else {
		inv.unread[name] = true
	}
}

var hostRange = regexp.MustCompile(`\[([0-9]+|[A-Za-z]):([0-9]+|[A-Za-z])(?::([0-9]+))?\]`)

var errRange = errors.New("a range must look like [1:10], [01:10] or [a:f]")

// expandRange turns web[01:10] into ten names, and [a:c] into three.
func expandRange(name string) ([]string, error) {
	match := hostRange.FindStringSubmatchIndex(name)
	if match == nil {
		if strings.ContainsAny(name, "[]") {
			return nil, errRange
		}

		return []string{name}, nil
	}
	if len(name) > 300 {
		return nil, errors.New("a name with a range is longer than 300 characters")
	}
	step := 1
	if match[6] >= 0 {
		var err error
		if step, err = strconv.Atoi(name[match[6]:match[7]]); err != nil || step < 1 {
			return nil, errRange
		}
	}
	parts, err := rangeParts(name[match[2]:match[3]], name[match[4]:match[5]], step)
	if err != nil {
		return nil, err
	}
	rest, err := expandRange(name[match[1]:])
	if err != nil {
		return nil, err
	}
	if len(parts)*len(rest) > maxNamedHosts {
		return nil, fmt.Errorf("the range names more than %d hosts", maxNamedHosts)
	}
	var names []string
	for _, part := range parts {
		for _, end := range rest {
			names = append(names, name[:match[0]]+part+end)
		}
	}

	return names, nil
}

// rangeParts counts from one end to the other: numbers, keeping leading zeros,
// or single letters.
func rangeParts(from, to string, step int) ([]string, error) {
	first, err1 := strconv.Atoi(from)
	last, err2 := strconv.Atoi(to)
	show := strconv.Itoa
	switch {
	case err1 == nil && err2 == nil:
		if len(from) > 1 && from[0] == '0' {
			if len(from) != len(to) {
				return nil, errors.New("both ends of a range with leading zeros need the same length")
			}
			show = func(n int) string { return fmt.Sprintf("%0*d", len(from), n) }
		}
	case err1 != nil && err2 != nil && len(from) == 1 && len(to) == 1:
		first, last = int(from[0]), int(to[0])
		show = func(n int) string { return fmt.Sprintf("%c", n) }
	default:
		return nil, errRange
	}
	if last < first {
		return nil, errors.New("the range ends before it begins")
	}
	if (last-first)/step >= maxNamedHosts {
		return nil, fmt.Errorf("the range names more than %d hosts", maxNamedHosts)
	}
	parts := make([]string, 0, (last-first)/step+1)
	for i := range cap(parts) { // counting up to last could overflow
		parts = append(parts, show(first+i*step))
	}

	return parts, nil
}

var errSection = errors.New("a section must look like [group], [group:vars] or [group:children]")

func (inv *inventory) readINI(data []byte) error {
	section, kind := "ungrouped", "hosts"
	for i, line := range lines(data) {
		where := atLine("", i+1)
		text := strings.TrimSpace(line)
		if text == "" || text[0] == '#' || text[0] == ';' {
			continue
		}
		err := inv.groupsLeft(where)
		if err != nil {
			return err
		}
		if text[0] == '[' {
			if section, kind, err = iniSection(text); err == nil {
				inv.group(section)
			}
		} else {
			err = inv.iniLine(where, text, section, kind)
		}
		if err != nil {
			return atPlace(where, err)
		}
	}

	return nil
}

func iniSection(text string) (name, kind string, err error) {
	head, rest, closed := strings.Cut(text[1:], "]")
	rest = strings.TrimSpace(rest)
	if !closed || rest != "" && rest[0] != '#' && rest[0] != ';' {
		return "", "", errSection
	}
	name, kind, found := strings.Cut(head, ":")
	if !found {
		kind = "hosts"
	}
	if name = strings.TrimSpace(name); name == "" || !slices.Contains([]string{"hosts", "vars", "children"}, kind) {
		return "", "", errSection
	}

	return name, kind, nil
}

func (inv *inventory) iniLine(where, text, section, kind string) error {
	if kind == "vars" {
		name, value, found := strings.Cut(text, "=")
		if !found {
			return errors.New("a variable must look like name=value")
		}
		value = strings.TrimSpace(value)
		if words, ok := splitWords(value); ok && len(words) == 1 {
			value = words[0]
		}
		inv.setVar(inv.group(section).vars, strings.TrimSpace(name), ansibleVar{where: where, value: value})

		return nil
	}
	words, ok := splitWords(text)
	if !ok {
		return errors.New("a quote has no end")
	}
	if len(words) == 0 {
		return nil
	}
	if kind == "children" {
		if len(words) > 1 {
			return errors.New("a child is one name of a group")
		}
		inv.group(words[0]).parents[section] = true

		return nil
	}
	vars := ansibleVars{}
	name := words[0]
	// The old form NAME:PORT; a colon inside [ ] is a range.
	tail := strings.LastIndex(name, "]") + 1
	if at := strings.Index(name[tail:], ":"); at >= 0 && strings.Count(name[tail:], ":") == 1 {
		vars["port"] = ansibleVar{where: where, value: name[tail+at+1:]}
		name = name[:tail+at]
	}
	for _, word := range words[1:] {
		key, value, found := strings.Cut(word, "=")
		if !found || key == "" {
			return errors.New("after the host there must be variables such as name=value")
		}
		inv.setVar(vars, key, ansibleVar{where: where, value: value})
	}

	return inv.addHosts(where, name, section, vars)
}

func (inv *inventory) readYAML(data []byte) error {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}

		return lineError(yamlLine(err), "the YAML is not valid")
	}
	root := &doc
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		root = resolve(doc.Content[0])
	}
	if isNull(root) {
		return nil
	}
	if root.Kind != yaml.MappingNode {
		return lineError(atLine("", root.Line), "this is not an inventory: it must begin with a group such as all:")
	}

	return inv.pairs(root, func(name string, _, value *yaml.Node) error { return inv.yamlGroup(name, value, "", 0) })
}

var yamlLineNumber = regexp.MustCompile(`line \d+`)

// yamlLine keeps only the line of an error: its text can repeat a value.
func yamlLine(err error) string {
	if match := yamlLineNumber.FindString(err.Error()); match != "" {
		return match
	}

	return "line 1"
}

func isNull(n *yaml.Node) bool {
	return n == nil || n.Kind == 0 || n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// resolve follows an alias. A node can contain itself through one; the limits
// of pairs and yamlGroup end that.
func resolve(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.AliasNode {
		return n.Alias
	}

	return n
}

const (
	maxYAMLNodes  = 20_000
	maxGroupDepth = 20
)

// pairs calls visit for each entry of a map.
func (inv *inventory) pairs(n *yaml.Node, visit func(name string, key, value *yaml.Node) error) error {
	n = resolve(n)
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return lineError(atLine("", n.Line), "a map was expected here, name: value")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if inv.nodes++; inv.nodes > maxYAMLNodes {
			return lineError(atLine("", n.Line), "the file is too large when its references are followed")
		}
		key, value := n.Content[i], resolve(n.Content[i+1])
		if key.Kind != yaml.ScalarNode {
			return lineError(atLine("", key.Line), "a name was expected here")
		}
		if key.Tag == "!!merge" {
			inv.note(atLine("", key.Line), "a merge (<<) is not read")

			continue
		}
		if err := visit(key.Value, key, value); err != nil {
			return err
		}
	}

	return nil
}

func (inv *inventory) yamlGroup(name string, node *yaml.Node, parent string, depth int) error {
	if depth > maxGroupDepth {
		return lineError(atLine("", node.Line), "groups are nested deeper than %d", maxGroupDepth)
	}
	if err := inv.groupsLeft(atLine("", node.Line)); err != nil {
		return err
	}
	g := inv.group(name)
	if parent != "" {
		g.parents[parent] = true
	}

	return inv.pairs(node, func(part string, key, value *yaml.Node) error {
		switch part {
		case "hosts":
			return inv.pairs(value, func(host string, key, vars *yaml.Node) error {
				own := ansibleVars{}
				if err := inv.yamlVars(own, vars); err != nil {
					return err
				}

				return inv.addHosts(atLine("", key.Line), host, name, own)
			})
		case "vars":
			return inv.yamlVars(g.vars, value)
		case "children":
			return inv.pairs(value, func(child string, _, node *yaml.Node) error { return inv.yamlGroup(child, node, name, depth+1) })
		}
		inv.note(atLine("", key.Line), "%s in the group %s is not read", shorten(part), shorten(name))

		return nil
	})
}

func (inv *inventory) yamlVars(vars ansibleVars, node *yaml.Node) error {
	return inv.pairs(node, func(name string, key, value *yaml.Node) error {
		v := ansibleVar{where: atLine("", key.Line)}
		switch {
		case isNull(value):
		case value.Kind != yaml.ScalarNode || strings.HasPrefix(value.Tag, "!") && !strings.HasPrefix(value.Tag, "!!"):
			v.closed = true
		default:
			v.value = value.Value
		}
		inv.setVar(vars, name, v)

		return nil
	})
}

// lineage returns the groups of a host with their parents, the nearest first.
// Groups can form a circle in a damaged file, so each counts once.
func (inv *inventory) lineage(h *ansibleHost) []string {
	var all []string
	seen := map[string]bool{"all": true}
	next := slices.Sorted(maps.Keys(h.groups))
	for len(next) > 0 {
		var parents []string
		// Of groups at the same distance the last by name counts, as in Ansible.
		for _, name := range slices.Backward(next) {
			if seen[name] {
				continue
			}
			seen[name] = true
			all = append(all, name)
			if g := inv.groups[name]; g != nil {
				parents = slices.AppendSeq(parents, maps.Keys(g.parents))
			}
		}
		slices.Sort(parents)
		next = slices.Compact(parents)
	}

	return append(all, "all")
}

// lookup returns a variable of the host, or else of its nearest group.
func (inv *inventory) lookup(h *ansibleHost, groups []string, key string) ansibleVar {
	if v, set := h.vars[key]; set {
		return v
	}
	for _, group := range groups {
		if g := inv.groups[group]; g != nil {
			if v, set := g.vars[key]; set {
				return v
			}
		}
	}

	return ansibleVar{}
}

// unclear reports a value that only Ansible could work out.
func (v ansibleVar) unclear() bool {
	return v.closed || strings.Contains(v.value, "{{") || strings.Contains(v.value, "{%")
}

// connections are the ones over SSH.
var connections = []string{"", "ssh", "smart", "paramiko", "paramiko_ssh", "ansible.builtin.ssh", "ansible.builtin.paramiko_ssh", "ansible.netcommon.libssh"}

func (inv *inventory) host(name string) {
	h := inv.hosts[name]
	groups := inv.lineage(h)
	leaveOut := func(why string) { inv.note(h.where, "%s is left out: %s", shorten(name), why) }

	if v := inv.lookup(h, groups, "connection"); v.closed || !slices.Contains(connections, v.value) {
		leaveOut("it is not reached over SSH (ansible_connection)")

		return
	}
	for _, key := range []string{"common args", "extra args", "args"} {
		if v := inv.lookup(h, groups, key); v.unclear() || strings.Contains(strings.ToLower(v.value), "proxy") || strings.Contains(v.value, "-J") {
			leaveOut("its SSH options lead through another host, or are a template")

			return
		}
	}
	address, port, user := inv.lookup(h, groups, "host"), inv.lookup(h, groups, "port"), inv.lookup(h, groups, "user")
	if address.unclear() || port.unclear() {
		leaveOut("its address or port is a template or encrypted")

		return
	}
	if address.value == "" {
		address.value = name
	}
	if port.value != "" {
		var err error
		if port.value, err = parsePort(port.value); err != nil {
			leaveOut(err.Error() + " (" + port.where + ")")

			return
		}
	}
	r := importRecord{Where: h.where, Name: name, Tags: inv.tags(groups)}
	if !user.unclear() && userName.MatchString(user.value) {
		r.User = user.value
	}
	if key := inv.lookup(h, groups, "key"); inv.add(r, address.value, port.value) && !key.unclear() {
		inv.keys.add(key.value, name)
	}
}

// tags turns groups into tags. A group whose name no tag can have is said once.
func (inv *inventory) tags(groups []string) map[string]string {
	tags := map[string]string{}
	for _, group := range groups {
		if madeGroups[group] {
			continue
		}
		if validateTags(map[string]string{groupTag + group: "true"}, nil) != nil {
			inv.noteOnce("The group %s gives no tag: a tag has letters, digits, '.', '_' and '-', and this one at most %d characters", shorten(group), maxLabelLength-len(groupTag))

			continue
		}
		tags[groupTag+group] = "true"
	}

	return tags
}
