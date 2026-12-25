package resource

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func templateSpec() RunTemplateSpec {
	restart := "restart"
	return RunTemplateSpec{Program: "systemctl", Args: []RunTemplateArg{
		{Value: &restart}, {Param: &RunTemplateParam{Name: "unit", Type: "unit", Default: "nginx"}}}}
}

func TestRunTemplateArgv(t *testing.T) {
	spec := templateSpec()
	for values, want := range map[string]string{"": "nginx", "sshd.service": "sshd.service"} {
		given := map[string]string{}
		if values != "" {
			given["unit"] = values
		}
		argv, err := spec.Argv(given)
		if err != nil || !slices.Equal(argv, []string{"systemctl", "restart", want}) {
			t.Errorf("Argv(%q) = %v, %v", values, argv, err)
		}
	}
	// A value can never become an option, two arguments or another parameter.
	for name, given := range map[string]map[string]string{
		"option":     {"unit": "--now"},
		"two words":  {"unit": "nginx sshd"},
		"shell":      {"unit": "nginx;reboot"},
		"empty":      {"unit": ""},
		"unknown":    {"other": "x"},
		"extra name": {"unit": "nginx", "other": "x"},
	} {
		if argv, err := spec.Argv(given); err == nil {
			t.Errorf("%s: accepted as %v", name, argv)
		}
	}
	spec.Args[1].Param.Default = ""
	if _, err := spec.Argv(nil); err == nil || !strings.Contains(err.Error(), "needs a value") {
		t.Errorf("missing value: %v", err)
	}
}

func TestNewRunTemplateRefusesBadSpecs(t *testing.T) {
	text := "x"
	control := "a\nb"
	param := func(p RunTemplateParam) []RunTemplateArg { return []RunTemplateArg{{Param: &p}} }
	for name, change := range map[string]func(*RunTemplateSpec){
		"no program":     func(s *RunTemplateSpec) { s.Program = "" },
		"option program": func(s *RunTemplateSpec) { s.Program = "-x" },
		"empty argument": func(s *RunTemplateSpec) { s.Args = []RunTemplateArg{{}} },
		"both": func(s *RunTemplateSpec) {
			s.Args = []RunTemplateArg{{Value: &text, Param: &RunTemplateParam{Name: "a", Type: "word"}}}
		},
		"control":  func(s *RunTemplateSpec) { s.Args = []RunTemplateArg{{Value: &control}} },
		"bad name": func(s *RunTemplateSpec) { s.Args = param(RunTemplateParam{Name: "A b", Type: "word"}) },
		"bad type": func(s *RunTemplateSpec) { s.Args = param(RunTemplateParam{Name: "a", Type: "secret"}) },
		"bad default": func(s *RunTemplateSpec) {
			s.Args = param(RunTemplateParam{Name: "a", Type: "int", Default: "one"})
		},
		"twice": func(s *RunTemplateSpec) {
			s.Args = append(param(RunTemplateParam{Name: "a", Type: "word"}), param(RunTemplateParam{Name: "a", Type: "word"})...)
		},
		"timeout":     func(s *RunTemplateSpec) { s.TimeoutSeconds = MaxDetachedTimeoutSeconds + 1 },
		"concurrency": func(s *RunTemplateSpec) { s.Concurrency = MaxDetachedRunConcurrency + 1 },
		"retry":       func(s *RunTemplateSpec) { s.Retry = &RetrySpec{MaxAttempts: 1, BackoffSeconds: 1} },
		"description": func(s *RunTemplateSpec) { s.Description = strings.Repeat("a", MaxRunTemplateDescriptionBytes+1) },
	} {
		spec := templateSpec()
		change(&spec)
		if _, _, err := NewRunTemplate(1, "restart", spec, 1, time.Now()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	template, first, err := NewRunTemplate(1, "restart", templateSpec(), 1, time.Now())
	if err != nil || template.LatestRevision != 1 || first.Spec.TimeoutSeconds != DefaultTaskTimeoutSeconds {
		t.Fatalf("NewRunTemplate = %+v, %+v, %v", template, first, err)
	}
}

func TestRunTemplateAllowedValues(t *testing.T) {
	spec := func(p RunTemplateParam) RunTemplateSpec {
		return RunTemplateSpec{Program: "deploy", Args: []RunTemplateArg{{Param: &p}}}
	}
	long := strings.Repeat("a", 4097)
	many := make([]string, MaxRunTemplateAllowedValues+1)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	for name, param := range map[string]RunTemplateParam{
		"empty list":              {Name: "env", Type: "word", Allowed: []string{}},
		"value not of the type":   {Name: "env", Type: "int", Allowed: []string{"1", "secret-value"}},
		"option":                  {Name: "env", Type: "any", Allowed: []string{"--secret-value"}},
		"empty value":             {Name: "env", Type: "any", Allowed: []string{""}},
		"control character":       {Name: "env", Type: "any", Allowed: []string{"secret-value\nb"}},
		"too long":                {Name: "env", Type: "any", Allowed: []string{long}},
		"twice":                   {Name: "env", Type: "word", Allowed: []string{"secret-value", "secret-value"}},
		"too many":                {Name: "env", Type: "int", Allowed: many},
		"default not in list":     {Name: "env", Type: "word", Allowed: []string{"test"}, Default: "secret-value"},
		"default in other case":   {Name: "env", Type: "word", Allowed: []string{"test"}, Default: "Test"},
		"default not of the type": {Name: "env", Type: "int", Allowed: []string{"1"}, Default: "x"},
	} {
		_, _, err := NewRunTemplate(1, "deploy", spec(param), 1, time.Now())
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "secret-value") || !strings.Contains(err.Error(), "env") {
			t.Errorf("%s: the message must name the parameter and no value: %v", name, err)
		}
	}

	limited := spec(RunTemplateParam{Name: "env", Type: "word", Allowed: []string{"test", "live"}, Default: "test"})
	if _, _, err := NewRunTemplate(1, "deploy", limited, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	for value, ok := range map[string]bool{"test": true, "live": true, "Live": false, "liv": false, "live2": false, "other": false, "": false} {
		argv, err := limited.Argv(map[string]string{"env": value})
		if (err == nil) != ok {
			t.Errorf("Argv(%q) = %v, %v", value, argv, err)
		}
	}
	if argv, err := limited.Argv(nil); err != nil || !slices.Equal(argv, []string{"deploy", "test"}) {
		t.Errorf("default = %v, %v", argv, err)
	}

	// A revision from before the field takes any value of its type, and is
	// written as it was.
	var old RunTemplateSpec
	stored := `{"program":"deploy","args":[{"param":{"name":"env","type":"word"}}],"timeoutSeconds":60}`
	if err := json.Unmarshal([]byte(stored), &old); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Argv(map[string]string{"env": "anything"}); err != nil {
		t.Errorf("old revision: %v", err)
	}
	if again, err := json.Marshal(old); err != nil || string(again) != stored {
		t.Errorf("old revision is written as %s, %v", again, err)
	}
}
