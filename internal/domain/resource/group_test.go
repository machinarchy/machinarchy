package resource

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestNewHostGroup(t *testing.T) {
	selector := HostGroupSpec{Selector: " environment=production "}
	group, err := NewHostGroup(1, "web.eu_1-a", selector, 1, time.Now())
	if err != nil || group.Selector != "environment=production" || group.Revision != 1 {
		t.Fatalf("group = %+v, %v", group, err)
	}
	if _, err := NewHostGroup(1, strings.Repeat("a", 63), HostGroupSpec{Includes: []string{"x"}}, 1, time.Now()); err != nil {
		t.Fatalf("63 characters and includes only: %v", err)
	}
	for _, name := range []string{"", "Web", "-web", "web-", "a b", "a/b", strings.Repeat("a", 64), "0b8f3a1e-1111-4222-8333-944455556666"} {
		if _, err := NewHostGroup(1, name, selector, 1, time.Now()); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("name %q error = %v", name, err)
		}
	}
	for label, spec := range map[string]HostGroupSpec{
		"empty":            {},
		"bad selector":     {Selector: "=="},
		"unknown fact":     {Selector: "facts.nope=1"},
		"long selector":    {Selector: "a=" + strings.Repeat("b", domain.MaxSelectorLength)},
		"long description": {Selector: "a", Description: strings.Repeat("d", 513)},
		"many includes":    {Includes: make([]string, MaxGroupIncludes+1)},
	} {
		if _, err := NewHostGroup(1, "web", spec, 1, time.Now()); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s error = %v", label, err)
		}
	}
}

// chain returns n groups where each includes the next.
func chain(n int) map[ID]HostGroup {
	groups := map[ID]HostGroup{}
	for i := range n {
		id := ID(fmt.Sprintf("g%02d", i))
		group := HostGroup{ID: id, Name: string(id)}
		if i+1 < n {
			group.Includes = []ID{ID(fmt.Sprintf("g%02d", i+1))}
		}
		groups[id] = group
	}
	return groups
}

// star returns one group including n leaves.
func star(n int) map[ID]HostGroup {
	groups := map[ID]HostGroup{}
	root := HostGroup{ID: "root", Name: "root"}
	for i := range n {
		id := ID(fmt.Sprintf("leaf%02d", i))
		groups[id] = HostGroup{ID: id, Name: string(id)}
		root.Includes = append(root.Includes, id)
	}
	groups[root.ID] = root
	return groups
}

func TestCheckHostGroups(t *testing.T) {
	cycle := chain(3)
	cycle["g02"] = HostGroup{ID: "g02", Name: "g02", Includes: []ID{"g00"}}
	diamond := map[ID]HostGroup{"a": {ID: "a", Includes: []ID{"b", "c"}}, "b": {ID: "b", Includes: []ID{"d"}},
		"c": {ID: "c", Includes: []ID{"d"}}, "d": {ID: "d"}}
	for label, test := range map[string]struct {
		groups map[ID]HostGroup
		ok     bool
	}{
		"empty":           {nil, true},
		"diamond":         {diamond, true},
		"depth at limit":  {chain(MaxGroupDepth), true},
		"too deep":        {chain(MaxGroupDepth + 1), false},
		"reach at limit":  {star(MaxGroupReach - 1), true},
		"reaches too far": {star(MaxGroupReach), false},
		"self":            {map[ID]HostGroup{"a": {ID: "a", Includes: []ID{"a"}}}, false},
		"indirect cycle":  {cycle, false},
		"missing include": {map[ID]HostGroup{"a": {ID: "a", Includes: []ID{"b"}}}, false},
	} {
		if err := CheckHostGroups(test.groups); (err == nil) != test.ok || (err != nil && !errors.Is(err, domain.ErrInvalidInput)) {
			t.Errorf("%s error = %v, want ok=%v", label, err, test.ok)
		}
	}
}

func TestResolveGroupIncludes(t *testing.T) {
	first, second := ID("0b8f3a1e-1111-4222-8333-944455556666"), ID("1b8f3a1e-1111-4222-8333-944455556666")
	groups := map[ID]HostGroup{first: {ID: first, Name: "web"}, second: {ID: second, Name: "db"}}
	ids, err := ResolveGroupIncludes([]string{"db", "web", string(first), strings.ToUpper(string(second))}, groups)
	if err != nil || len(ids) != 2 || ids[0] != first || ids[1] != second {
		t.Fatalf("ids = %v, %v", ids, err)
	}
	for _, ref := range []string{"", "nope", "2b8f3a1e-1111-4222-8333-944455556666"} {
		if _, err := ResolveGroupIncludes([]string{ref}, groups); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("ref %q error = %v", ref, err)
		}
	}
}
