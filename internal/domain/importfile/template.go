package importfile

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

var paramTypes = []string{"unit", "word", "int", "path", "any"}

func (r *reader) template(e *entry) resource.RunTemplateSpec {
	before := len(r.mistakes)
	spec := resource.RunTemplateSpec{Description: e.text("description", false, ""),
		Program: e.text("program", true, "what it runs, for example  program: df"), TimeoutSeconds: e.number("timeoutSeconds"), Concurrency: e.number("concurrency")}
	if words := strings.Fields(spec.Program); len(words) > 1 {
		quoted := make([]string, len(words)-1)
		for i, word := range words[1:] {
			quoted[i] = shown(word)
		}
		e.wrong("program", "the program stands alone, its arguments in a list:  program: %s  and  args: [%s]", shown(words[0]), strings.Join(quoted, ", "))
	}
	for i, node := range e.list("args") {
		at := Place{File: e.File, Line: node.Line, Thing: fmt.Sprintf("%s, argument %d", e.Thing, i+1)}
		spec.Args = append(spec.Args, r.argument(node, at))
	}
	if node := e.nodes["targets"]; node != nil {
		spec.Targets = r.templateTargets(node, e.Place)
	}
	if node := e.nodes["retry"]; node != nil {
		if retry := r.entry(node, Place{File: e.File, Line: node.Line, Thing: e.Thing + ", retry"}, []string{"maxAttempts", "backoffSeconds"}); retry != nil {
			spec.Retry = &resource.RetrySpec{MaxAttempts: retry.number("maxAttempts"), BackoffSeconds: retry.number("backoffSeconds")}
		}
	}
	if len(r.mistakes) == before {
		checked, err := resource.NewRunTemplateRevision(0, "", 1, spec, 0, time.Time{})
		if err != nil {
			e.check("", err)
			return spec
		}
		return checked.Spec
	}
	return spec
}

func (r *reader) argument(node *yaml.Node, at Place) resource.RunTemplateArg {
	if node.Kind == yaml.ScalarNode {
		if node.Tag != "!!str" {
			r.add(at.Mistake("", "an argument is a text; put it in quotes: \"%s\"", shown(node.Value)))
		}
		return resource.RunTemplateArg{Value: &node.Value}
	}
	arg := r.entry(node, at, []string{"value", "param"})
	if arg == nil {
		return resource.RunTemplateArg{}
	}
	if (arg.nodes["value"] == nil) == (arg.nodes["param"] == nil) {
		arg.wrong("", "an argument is a text such as  -h , or a  param: {name: …, type: …}")
		return resource.RunTemplateArg{}
	}
	if value := arg.nodes["value"]; value != nil {
		if value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
			arg.wrong("value", "value must be a text in quotes")
		}
		return resource.RunTemplateArg{Value: &value.Value}
	}
	fields := r.entry(arg.nodes["param"], at, []string{"name", "label", "type", "default", "allowed"})
	if fields == nil {
		return resource.RunTemplateArg{}
	}
	param := &resource.RunTemplateParam{Name: fields.text("name", true, "for example  name: unit"), Label: fields.text("label", false, ""),
		Type: fields.text("type", true, "one of "+strings.Join(paramTypes, ", ")), Default: fields.text("default", false, "")}
	if param.Type != "" && !slices.Contains(paramTypes, param.Type) {
		hint := ""
		if param.Type == "service" {
			hint = " (a service is a unit)"
		}
		fields.wrong("type", "type cannot be %q. Allowed: %s%s", shown(param.Type), strings.Join(paramTypes, ", "), hint)
	}
	if fields.Has("allowed") {
		param.Allowed = []string{}
		for _, value := range fields.list("allowed") {
			param.Allowed = append(param.Allowed, r.scalar(value, Place{File: at.File, Line: value.Line, Thing: at.Thing}, "allowed"))
		}
	}
	return resource.RunTemplateArg{Param: param}
}

// templateTargets is the default target as `templates create` takes it.
func (r *reader) templateTargets(node *yaml.Node, place Place) *domain.TargetRule {
	place.Thing += ", targets"
	place.Line = node.Line
	e := r.entry(node, place, []string{"selector", "include", "exclude", "all", "groups"})
	if e == nil {
		return nil
	}
	texts := func(field string) []string {
		var out []string
		for _, value := range e.list(field) {
			out = append(out, r.scalar(value, Place{File: e.File, Line: value.Line, Thing: e.Thing}, field))
		}
		return out
	}
	return &domain.TargetRule{Selector: e.text("selector", false, ""), Include: texts("include"), Exclude: texts("exclude"), All: e.flag("all"), Groups: texts("groups")}
}
