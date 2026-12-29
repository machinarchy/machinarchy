package importfile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func writtenConfig(t *testing.T, name, document string) Config {
	t.Helper()
	parsed, err := resource.ParseConfigurationDocument([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return Config{Name: name, Parsed: parsed}
}

func fileItem(id, path, content string) string {
	return `{"id":"` + id + `","type":"file","spec":{"path":"` + path + `","content":` + content + `,"mode":"0644"}}`
}

// What was written must read back as the same thing, also with the texts that
// YAML would take for something else.
func TestWriteReadsBackTheSame(t *testing.T) {
	flag, odd := "-h", "yes: # no"
	in := Import{
		Name: "shop",
		Envs: []Env{{Name: "staging", Description: "For: trying\nthings"}, {Name: "production", Protected: true}},
		Hosts: []Host{{Name: "web-01", Address: "192.0.2.11:22", Env: "staging", Access: "deploy", Tags: map[string]string{"tier": "web", "on": "true", "n": "012"}},
			{Name: "v6", Address: "[2001:db8::1]:2222", Env: "production", Access: NoAccess}},
		Templates: []Template{{Name: "disk", Spec: resource.RunTemplateSpec{Program: "df", TimeoutSeconds: 60, Concurrency: 5, Args: []resource.RunTemplateArg{{Value: &flag}, {Value: &odd},
			{Param: &resource.RunTemplateParam{Name: "unit", Label: "Which", Type: "unit", Default: "a.service", Allowed: []string{"a.service", "b.service"}}}},
			Targets: &domain.TargetRule{Selector: "tier=web"}, Retry: &resource.RetrySpec{MaxAttempts: 2, BackoffSeconds: 10}}}},
		Configs: []Config{writtenConfig(t, "nginx", `{"apiVersion":"machinarchy.io/config/v1","items":[`+strings.Join([]string{
			fileItem("plain", "/etc/a/x.conf", `"one\ntwo\n"`), fileItem("same-name", "/etc/b/x.conf", `"three\nfour"`),
			fileItem("spaces", "/etc/c/.hidden", `"  first\n\n\ttab \r\nlast  \n\n"`), fileItem("signs", "/etc/d", `"\u001b[31m \ud83d\ude00 \u2028\n#: - 'x'"`), fileItem("empty", "/etc/e", `""`)}, ",")+
			`,{"id":"svc","type":"service","requires":["plain"],"spec":{"name":"nginx.service","state":"running","enabled":true}}]}`)},
		Assignments: []Assignment{{Name: "web-nginx", Config: "nginx", Revision: 3, Env: "staging", Targets: Targets{Terms: []string{"tier=web", "region in (eu,us)"}}, Except: []string{"web-02"},
			MaxTargets: 10, Mode: resource.ModeEnforce, LocalConvergence: true, LocalIntervalSeconds: 600, LocalWindowSeconds: 7200},
			{Name: "all", Config: "nginx", Env: "production", Targets: Targets{All: true}, MaxTargets: 1, Mode: resource.ModeDetect, MaxBatchSize: 2},
			{Name: "names", Config: "nginx", Env: "production", Targets: Targets{Names: []string{"web-01", "db-*"}}, MaxTargets: 1}},
	}
	for _, folder := range []bool{false, true} {
		written := Write(in, folder)
		if len(written.LeftOut) > 0 {
			t.Fatalf("left out: %+v", written.LeftOut)
		}
		got, mistakes := Parse(written.File, written.Files)
		if len(mistakes) > 0 {
			t.Fatalf("%+v\n%s", mistakes, written.File.Text)
		}
		if again := Write(*got, folder); again.File != written.File || !reflect.DeepEqual(again.Files, written.Files) {
			t.Errorf("written again it differs:\n%s\n%s", written.File.Text, again.File.Text)
		}
		if got.Configs[0].Parsed.SHA256 != in.Configs[0].Parsed.SHA256 || !reflect.DeepEqual(got.Templates[0].Spec, in.Templates[0].Spec) ||
			!reflect.DeepEqual(got.Hosts[0].Tags, in.Hosts[0].Tags) || got.Hosts[1].Address != in.Hosts[1].Address || !reflect.DeepEqual(got.Assignments[0].Targets, in.Assignments[0].Targets) {
			t.Errorf("it reads back as something else:\n%s", written.File.Text)
		}
		var names []string
		for _, file := range written.Files {
			names = append(names, file.Name)
		}
		if want := []string{"nginx/x.conf", "nginx/x-2.conf", "nginx/hidden", "nginx/d"}; folder && !reflect.DeepEqual(names, want) {
			t.Errorf("files %v, want %v", names, want)
		}
		if !folder && (len(names) > 0 || !strings.Contains(written.File.Text, "content: |\n            one\n            two\n")) {
			t.Errorf("the text of a file must stand as it is:\n%s", written.File.Text)
		}
	}
}

// What the file cannot say is named, and the rest is written.
func TestWriteLeavesOut(t *testing.T) {
	in := Import{Name: "shop",
		Hosts: []Host{{Name: "ok", Address: "192.0.2.11:22", Env: "staging"}, {Name: "odd", Address: "not an address", Env: "staging"}},
		Configs: []Config{writtenConfig(t, "tls", `{"apiVersion":"machinarchy.io/config/v1","items":[`+
			fileItem("key", "/etc/key", `"-----BEGIN PRIVATE KEY-----\nAAAA\n"`)+`]}`)}}
	for _, folder := range []bool{false, true} {
		written := Write(in, folder)
		if len(written.LeftOut) != 2 || written.LeftOut[0].Name != "odd" || written.LeftOut[1].Name != "tls" || !strings.Contains(written.LeftOut[1].Why, "private key") {
			t.Errorf("left out: %+v", written.LeftOut)
		}
		if strings.Contains(written.File.Text, "PRIVATE") || len(written.Files) > 0 || strings.Contains(written.File.Text, "configs") {
			t.Errorf("%s%v", written.File.Text, written.Files)
		}
		if got, mistakes := Parse(written.File, written.Files); len(mistakes) > 0 || len(got.Hosts) != 1 {
			t.Errorf("%+v", mistakes)
		}
	}
}
