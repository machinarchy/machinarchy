package resource

import (
	"slices"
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
