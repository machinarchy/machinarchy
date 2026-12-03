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

func TestExpandHostGroups(t *testing.T) {
	id := func(n int) ID { return ID(fmt.Sprintf("00000000-0000-4000-8000-%012d", n)) }
	define := func(groups map[ID]HostGroup, n int, selector string, includes ...int) {
		group := HostGroup{ID: id(n), Name: fmt.Sprintf("g%d", n), Selector: selector}
		for _, included := range includes {
			group.Includes = append(group.Includes, id(included))
		}
		groups[id(n)] = group
	}
	expressions := func(selectors []*domain.Selector) string {
		out := make([]string, len(selectors))
		for i, selector := range selectors {
			out[i] = selector.String()
		}
		return strings.Join(out, ";")
	}

	// A diamond: both branches include one leaf, which counts once, as does a
	// selector two groups share.
	diamond := map[ID]HostGroup{}
	define(diamond, 1, "", 2, 3)
	define(diamond, 2, "role=b", 4)
	define(diamond, 3, "role=a", 4)
	define(diamond, 4, "role=a")
	for _, refs := range [][]string{{"g1"}, {string(id(1))}, {" g3 ", "g2", "g2"}} {
		got, err := ExpandHostGroups(refs, diamond)
		if err != nil || expressions(got) != "role=a;role=b" {
			t.Fatalf("expand %q = %q, %v", refs, expressions(got), err)
		}
	}

	cycle := map[ID]HostGroup{}
	define(cycle, 1, "a", 2)
	define(cycle, 2, "b", 1)
	dangling := map[ID]HostGroup{}
	define(dangling, 1, "a", 2)
	deep := map[ID]HostGroup{}
	for n := 1; n <= MaxGroupDepth; n++ {
		define(deep, n, "a", n+1)
	}
	define(deep, MaxGroupDepth+1, "a")
	wide := map[ID]HostGroup{}
	refs := []string{}
	for n := 1; n <= MaxGroupReach+1; n++ {
		define(wide, n, "a")
		refs = append(refs, fmt.Sprintf("g%d", n))
	}
	broken := map[ID]HostGroup{}
	define(broken, 1, "==")
	for name, tc := range map[string]struct {
		refs   []string
		groups map[ID]HostGroup
	}{
		"unknown name":     {[]string{"g1", "nope"}, diamond},
		"unknown ID":       {[]string{string(id(99))}, diamond},
		"stored cycle":     {[]string{"g1"}, cycle},
		"missing include":  {[]string{"g1"}, dangling},
		"too deep":         {[]string{"g1"}, deep},
		"too many reached": {refs, wide},
		"bad selector":     {[]string{"g1"}, broken},
	} {
		if got, err := ExpandHostGroups(tc.refs, tc.groups); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %q, %v", name, expressions(got), err)
		}
	}
}
