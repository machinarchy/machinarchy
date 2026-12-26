package importfile

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const shop = `name: shop
envs:
  - name: staging
hosts:
  - name: web-01
    address: 10.0.1.11
    env: staging
    access: deploy
    tags: {tier: web}
templates:
  - name: disk-space
    program: df
    args: [-h]
configs:
  - name: nginx
    file: nginx.yaml
assignments:
  - name: web-nginx
    config: nginx
    env: staging
    targets: tier=web
    maxTargets: 10
`

const nginx = `apiVersion: machinarchy.io/config/v1
items:
  - id: conf
    type: file
    spec: {path: /etc/nginx/nginx.conf, contentFile: nginx.conf, mode: "0644"}
  - id: run
    type: service
    spec: {name: nginx.service, state: running}
    requires: [conf]
`

func shopFiles() []File {
	return []File{{"nginx.yaml", nginx}, {"nginx.conf", "worker_processes 2;\n"}}
}

func TestParse(t *testing.T) {
	got, mistakes := Parse(File{"shop.yaml", shop}, shopFiles())
	if len(mistakes) > 0 {
		t.Fatalf("mistakes = %+v", mistakes)
	}
	if got.Name != "shop" || got.Envs[0].Name != "staging" || got.Hosts[0].Address != "10.0.1.11:22" || got.Hosts[0].Tags["tier"] != "web" ||
		*got.Templates[0].Spec.Args[0].Value != "-h" || got.Assignments[0].MaxTargets != 10 {
		t.Fatalf("import = %+v", got)
	}
	if rule := Rule("staging", got.Assignments[0].Targets, []string{"web-02"}); rule.Selector != "environment=staging,tier=web,name!=web-02" || rule.Validate() != nil {
		t.Fatalf("rule = %+v", rule)
	}
	// The stored document is the same as with the text in its place.
	inPlace, err := resource.ParseConfigurationDocument([]byte(strings.Replace(nginx, "contentFile: nginx.conf", `content: "worker_processes 2;\n"`, 1)))
	if err != nil || inPlace.SHA256 != got.Configs[0].Parsed.SHA256 {
		t.Fatalf("digest = %s, want %s, %v", got.Configs[0].Parsed.SHA256, inPlace.SHA256, err)
	}
}

// The order of the fields, quotes, comments and JSON change nothing.
func TestParseTheSameInOtherWords(t *testing.T) {
	first, _ := Parse(File{"shop.yaml", shop}, shopFiles())
	items := `items: [{type: service, id: run, requires: ["conf"], spec: {"state": 'running', name: "nginx.service"}}]`
	a, mistakesA := Parse(File{"a.yaml", "name: a\nconfigs:\n  - name: x\n    " + items + "\n"}, nil)
	_ = a
	if len(mistakesA) != 1 || !strings.Contains(mistakesA[0].Message, `requires names "conf"`) {
		t.Fatalf("mistakes = %+v", mistakesA)
	}
	other := strings.Replace(nginx, `spec: {name: nginx.service, state: running}`, "# started at boot\n    spec:\n      state: \"running\"\n      name: 'nginx.service'", 1)
	second, mistakes := Parse(File{"shop.yaml", shop}, []File{{"nginx.yaml", other}, shopFiles()[1]})
	if len(mistakes) > 0 || second.Configs[0].Parsed.SHA256 != first.Configs[0].Parsed.SHA256 {
		t.Fatalf("other words give another digest: %+v", mistakes)
	}
	json, mistakes := Parse(File{"shop.json", `{"name":"shop","configs":[{"name":"m","items":[{"id":"m","type":"file","spec":{"path":"/etc/m","content":"\ud83d\ude00 \\ud83d"}}]}]}`}, nil)
	if len(mistakes) > 0 || !strings.Contains(string(json.Configs[0].Parsed.Canonical), "😀 \\\\ud83d") {
		t.Fatalf("json = %+v", mistakes)
	}
}

// Every mistake of ADR-128 §9 and of the list in the plan gets its place and
// the right word.
func TestMistakes(t *testing.T) {
	item := func(text string) string { return "name: a\nconfigs:\n  - name: x\n    items:\n" + text }
	file := func(spec string) string {
		return item("      - id: conf\n        type: file\n        spec: {path: /etc/a, " + spec + "}\n")
	}
	host := func(more string) string {
		return "name: a\nhosts:\n  - name: web-01\n    address: 10.0.0.1\n    env: staging\n" + more
	}
	template := func(more string) string { return "name: a\ntemplates:\n  - name: disk\n" + more }
	assignment := func(more string) string {
		return "name: a\nassignments:\n  - name: web\n    config: nginx\n    env: staging\n" + more
	}
	for name, tc := range map[string]struct {
		text  string
		files []File
		line  int
		thing string
		want  string
	}{
		"a wrong letter":          {strings.Replace(shop, "address:", "adddress:", 1), shopFiles(), 6, "hosts, web-01", `there is no "adddress" here. Did you mean "address"?`},
		"a section":               {"name: a\nservice: []\n", nil, 2, "", `there is no "service" here. Allowed: name, envs, hosts, templates, configs, assignments`},
		"another program":         {"name: a\nservers: []\n", nil, 2, "", `Did you mean "hosts"?`},
		"program with args":       {template("    program: df -h\n"), nil, 4, "templates, disk", "program: df  and  args: [-h]"},
		"command":                 {template("    command: df\n"), nil, 4, "templates, disk", `Did you mean "program"?`},
		"parameter type":          {template("    program: systemctl\n    args:\n      - param: {name: unit, type: service}\n"), nil, 6, "templates, disk, argument 1", `type cannot be "service". Allowed: unit, word, int, path, any`},
		"a number argument":       {template("    program: head\n    args: [5]\n"), nil, 5, "templates, disk, argument 1", `put it in quotes: "5"`},
		"no id":                   {item("      - type: package\n        spec: {name: nginx}\n"), nil, 5, "configs, x, item 1", "id is missing"},
		"unknown item type":       {item("      - id: a\n        type: files\n        spec: {path: /a}\n"), nil, 6, "configs, x, item a", `there is no type "files". Did you mean "file"?`},
		"contents":                {file("contents: hi"), nil, 7, "configs, x, item conf", `Did you mean "content"?`},
		"started":                 {item("      - id: run\n        type: service\n        spec: {name: nginx.service, state: started}\n"), nil, 7, "configs, x, item run", `state cannot be "started". Allowed: running, stopped`},
		"service name":            {item("      - id: run\n        type: service\n        spec: {name: nginx, state: running}\n"), nil, 7, "configs, x, item run", "name: nginx.service"},
		"mode":                    {file("content: a, mode: 0644"), nil, 7, "configs, x, item conf", `mode must be in quotes:  mode: "0644"`},
		"no content":              {file("mode: \"0644\""), nil, 7, "configs, x, item conf", "content is missing"},
		"requires":                {item("      - id: a\n        type: package\n        spec: {name: b}\n        requires: [c]\n"), nil, 8, "configs, x, item a", `requires names "c", but no item of this configuration has that id`},
		"the same id":             {item("      - {id: a, type: package, spec: {name: b}}\n      - {id: a, type: package, spec: {name: c}}\n"), nil, 6, "configs, x, item a", "another item has the same id"},
		"the same name":           {host("  - name: WEB-01\n    address: 10.0.0.2\n    env: staging\n"), nil, 6, "hosts, WEB-01", "this name is already used in line 3"},
		"tags as a list":          {host("    tags: [tier=web]\n"), nil, 6, "hosts, web-01", "tags: {tier: web, zone: a}"},
		"a reserved tag":          {host("    tags: {name: web}\n"), nil, 6, "hosts, web-01, tags", `"name" cannot be a tag`},
		"a number as tag":         {host("    tags: {rack: 7}\n"), nil, 6, "hosts, web-01, tags", `rack must be in quotes:  rack: "7"`},
		"a host key":              {host("    hostKey: abc\n"), nil, 6, "hosts, web-01", "fingerprint"},
		"no maxTargets":           {assignment("    targets: tier=web\n"), nil, 3, "assignments, web", "for example  maxTargets: 10"},
		"maxTargets as text":      {assignment("    targets: tier=web\n    maxTargets: many\n"), nil, 7, "assignments, web", "maxTargets must be a whole number"},
		"mixed targets":           {assignment("    targets: tier=web,web-01\n    maxTargets: 1\n"), nil, 6, "assignments, web", "not both"},
		"env in targets":          {assignment("    targets: environment=x\n    maxTargets: 1\n"), nil, 6, "assignments, web", "env:"},
		"a tab":                   {"name: a\nhosts:\n\t- name: b\n", nil, 3, "", "this line starts with a tab"},
		"an open bracket":         {"name: a\nenvs: [{name: b}\nhosts: []\n", nil, 2, "", "a bracket [ is not closed"},
		"wrong spaces":            {"name: a\nhosts:\n  - name: b\n   address: c\n", nil, 3, "", "spaces"},
		"an open quote":           {"name: \"a\nhosts: []\n", nil, 3, "", "a quote is not closed"},
		"a colon":                 {"name: a: b\n", nil, 1, "", "colon"},
		"an anchor":               {"name: &a shop\n", nil, 1, "", "anchors"},
		"two documents":           {"name: a\n---\nname: b\n", nil, 2, "", "a second document"},
		"empty":                   {"", nil, 0, "", "the file is empty"},
		"file not there":          {shop, nil, 16, "configs, nginx", `there is no file "nginx.yaml" beside shop.yaml`},
		"a text as the items":     {"name: a\nconfigs:\n  - name: x\n    file: nginx.conf\n", []File{{"nginx.conf", "worker_processes 2;\nhttp { }\n"}}, 4, "configs, x", "Did you mean  contentFile  in an item?"},
		"file not named":          {"name: a\n", []File{{"b.yaml", "x"}}, 0, "", "nothing in the import names it"},
		"file and items":          {"name: a\nconfigs:\n  - name: x\n    file: a.yaml\n    items: []\n", nil, 4, "configs, x", "either"},
		"outside the folder":      {file("contentFile: ../a"), nil, 7, "configs, x, item conf", "in the folder of the file you gave or below it"},
		"contentFile and content": {file("contentFile: a, content: b"), []File{{"a", "b"}}, 7, "configs, x, item conf", "only one of"},
		"a private key":           {file("contentFile: a"), []File{{"a", "-----BEGIN OPENSSH PRIVATE KEY-----\n"}}, 7, "configs, x, item conf", "machinarchy secret create"},
		"a private key in place":  {file(`content: "-----BEGIN PRIVATE KEY-----"`), nil, 7, "configs, x, item conf", "machinarchy secret create"},
		"a zero byte":             {file("contentFile: a"), []File{{"a", "a\x00b"}}, 7, "configs, x, item conf", "zero byte"},
		"33 KiB":                  {file("contentFile: a"), []File{{"a", strings.Repeat("a", 33<<10)}}, 7, "configs, x, item conf", "33 KiB; at most 32 KiB"},
		"no value":                {"name: a\nhosts:\n", nil, 2, "", "hosts has no value"},
	} {
		t.Run(name, func(t *testing.T) {
			_, mistakes := Parse(File{"shop.yaml", tc.text}, tc.files)
			for _, m := range mistakes {
				if m.Line == tc.line && m.Thing == tc.thing && strings.Contains(m.Message, tc.want) {
					if strings.Contains(m.Message, "api.") || strings.Contains(m.Message, "yaml:") || strings.Contains(m.Message, "invalid_") {
						t.Errorf("a word of the program: %q", m.Message)
					}
					return
				}
			}
			t.Errorf("mistakes = %+v", mistakes)
		})
	}
}

// A mistake in a named file says that file and its own line, and it comes
// together with those of the import.
func TestAllMistakesAtOnce(t *testing.T) {
	text := strings.NewReplacer("address:", "adddress:", "    maxTargets: 10\n", "").Replace(shop)
	_, mistakes := Parse(File{"shop.yaml", text}, []File{{"nginx.yaml", strings.Replace(nginx, "state: running", "state: started", 1)}, shopFiles()[1]})
	var got []string
	for _, m := range mistakes {
		got = append(got, fmt.Sprintf("%s:%d %s", m.File, m.Line, m.Thing))
	}
	want := []string{"nginx.yaml:8 configs, nginx, item run", "shop.yaml:6 hosts, web-01", "shop.yaml:18 assignments, web-nginx"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q\n%+v", got, want, mistakes)
	}
}

func TestParseTargetsAndAddress(t *testing.T) {
	for text, want := range map[string]string{"all": "environment=e", "web-01": "environment=e,name=web-01", "web-*,db-1": "environment=e,name in (web-*,db-1)",
		"tier=web, region in (eu,us)": "environment=e,tier=web,region in (eu,us)", "!canary": "environment=e,!canary"} {
		targets, problem := ParseTargets(text)
		if rule := Rule("e", targets, nil); problem != "" || rule.Selector != want || rule.Validate() != nil {
			t.Errorf("%s = %q, %q, %v", text, rule.Selector, problem, rule.Validate())
		}
	}
	for _, text := range []string{"", "a,,b", "a b", "all,web-01", "tier=web,web-01", "a in (b", "facts.oss=linux", "Environment=x"} {
		if _, problem := ParseTargets(text); problem == "" {
			t.Errorf("%q was taken", text)
		}
	}
	for text, want := range map[string]string{"10.0.0.5": "10.0.0.5:22", "web:2222": "web:2222", "[2001:db8::1]": "[2001:db8::1]:22", "[2001:db8::1]:23": "[2001:db8::1]:23",
		"web:0": "", "2001:db8::1": "", "a b": "", "http://a": "", "[10.0.0.1]": "", "web:022": ""} {
		if got, ok := Address(text); ok != (want != "") || got != want {
			t.Errorf("Address(%q) = %q, %v", text, got, ok)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(shop, nginx)
	f.Add("name: a\nconfigs: [{name: x, items: [{id: a, type: file, spec: {path: /a, contentFile: nginx.yaml}}]}]", "text")
	f.Add("{\"name\":\"\\ud83d\"}", "a: &b [*b]")
	f.Fuzz(func(t *testing.T, text, other string) {
		got, mistakes := Parse(File{"a.yaml", text}, []File{{"nginx.yaml", other}})
		if len(mistakes) > MaxMistakes+1 {
			t.Fatalf("%d mistakes", len(mistakes))
		}
		for _, m := range mistakes {
			if m.Message == "" || strings.ContainsAny(m.Message+m.Thing+m.File, "\x00\x1b\n") {
				t.Fatalf("mistake = %+v", m)
			}
		}
		if len(mistakes) > 0 {
			return
		}
		for _, c := range got.Configs {
			if c.Parsed == nil {
				t.Fatal("a configuration without a document and without a mistake")
			}
		}
		for _, a := range got.Assignments {
			if err := Rule(a.Env, a.Targets, a.Except).Validate(); err != nil {
				t.Fatalf("rule of %+v: %v", a, err)
			}
		}
	})
}
