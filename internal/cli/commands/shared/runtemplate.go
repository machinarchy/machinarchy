package shared

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// RunTemplates is the run template surface of client.
func RunTemplates(client api.Client) (api.RunTemplateClient, error) {
	templates, ok := client.(api.RunTemplateClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with run templates")
	}

	return templates, nil
}

// FindRunTemplate reads one template by name or ID.
func FindRunTemplate(ctx context.Context, client api.RunTemplateClient, ref string) (*api.RunTemplate, error) {
	// Template names have the syntax of group names.
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a template name or ID", sanitize.Line(ref))
	}
	template, err := client.GetRunTemplate(ctx, ref)
	if NotFound(err) {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy templates",
			"no template %q (a server older than run templates answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read template: %w", err)
	}

	return template, nil
}

// ReadRunTemplate reads a template and one revision of it, 0 for the latest.
func ReadRunTemplate(ctx context.Context, client api.RunTemplateClient, ref string, number uint64) (*api.RunTemplate, *api.RunTemplateRevision, error) {
	template, err := FindRunTemplate(ctx, client, ref)
	if err != nil {
		return nil, nil, err
	}
	if number == 0 {
		number = template.LatestRevision
	}
	revision, err := client.GetRunTemplateRevision(ctx, template.ID, number)
	if err != nil {
		return nil, nil, fmt.Errorf("read revision %d: %w", number, err)
	}

	return template, revision, nil
}

// TemplateValues reads --param KEY=VALUE pairs.
func TemplateValues(pairs []string) (map[string]string, error) {
	values := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		name, value, found := strings.Cut(pair, "=")
		if !found || name == "" {
			return nil, clierr.Usagef("--param takes KEY=VALUE")
		}
		if _, twice := values[name]; twice {
			return nil, clierr.Usagef("--param %s is given twice", sanitize.Line(name))
		}
		values[name] = value
	}

	return values, nil
}

// maxValuesNamed keeps the message readable; `templates show` has them all.
const maxValuesNamed = 20

func allowedValues(allowed []string) string {
	named := make([]string, 0, maxValuesNamed)
	for _, value := range allowed[:min(len(allowed), maxValuesNamed)] {
		named = append(named, sanitize.Line(value))
	}
	text := strings.Join(named, ", ")
	if more := len(allowed) - len(named); more > 0 {
		text += fmt.Sprintf(" and %d more (machinarchy templates show)", more)
	}

	return text
}

// TemplateArgv is the command a revision runs with values, to show before the
// run. The server builds and checks its own.
func TemplateArgv(spec api.RunTemplateSpec, values map[string]string) ([]string, error) {
	argv := []string{spec.Program}
	used := 0
	for _, arg := range spec.Args {
		switch {
		case arg.Value != nil:
			argv = append(argv, *arg.Value)
		case arg.Param != nil:
			value, given := values[arg.Param.Name]
			if given {
				used++
			} else if value = arg.Param.Default; value == "" {
				name := sanitize.Line(arg.Param.Name)
				if arg.Param.Allowed != nil {
					return nil, clierr.Usagef("the template needs --param %s=VALUE, one of: %s", name, allowedValues(arg.Param.Allowed))
				}

				return nil, clierr.Usagef("the template needs --param %s=VALUE", name)
			}
			if arg.Param.Allowed != nil && !slices.Contains(arg.Param.Allowed, value) {
				return nil, clierr.Usagef("--param %s takes one of: %s", sanitize.Line(arg.Param.Name), allowedValues(arg.Param.Allowed))
			}
			argv = append(argv, value)
		}
	}
	if used != len(values) {
		return nil, clierr.Usagef("the template does not have every parameter given with --param")
	}

	return argv, nil
}
