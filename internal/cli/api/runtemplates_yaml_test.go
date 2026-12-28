package api

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestRunTemplateArgInYAML(t *testing.T) {
	t.Parallel()
	read := func(text string) (RunTemplateSpec, error) {
		var spec RunTemplateSpec
		decoder := yaml.NewDecoder(strings.NewReader(text))
		decoder.KnownFields(true)
		return spec, decoder.Decode(&spec)
	}
	var spec RunTemplateSpec
	if err := yaml.Unmarshal([]byte("program: df\nargs: [-h, 5, {value: x}, {param: {name: unit, type: unit}}]\n"), &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Args) != 4 || *spec.Args[0].Value != "-h" || *spec.Args[1].Value != "5" || *spec.Args[2].Value != "x" || spec.Args[3].Param.Name != "unit" {
		t.Errorf("args = %+v", spec.Args)
	}
	for text, want := range map[string]string{
		"args: [{valu: x}]": `unknown field "valu"`,
		"args: [{param: {name: a, type: any, tpye: b}}]": `unknown field "tpye"`,
		"args: [[a]]": "cannot unmarshal",
	} {
		if _, err := read(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v", text, err)
		}
	}
	out, err := yaml.Marshal(spec)
	if err != nil || !strings.Contains(string(out), "- value: -h") {
		t.Errorf("written = %s, %v", out, err)
	}
}
