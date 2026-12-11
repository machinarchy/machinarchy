package shared

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// applyTo fills a request's program or capability from an old run, with the
// flags the person gave this time on top.
func (o RunOptions) ApplyTo(request *RunRequest, original api.OperationSpec, hosts int) error {
	switch run := original.Program(); {
	case run != nil && len(run.Argv) > 0:
		spec := *run
		spec.Retry = nil // --retry-failed never marks a run safe to repeat by itself.
		if o.TimeoutSet {
			spec.TimeoutSeconds = o.TimeoutSeconds
		}
		if spec.TimeoutSeconds == 0 {
			spec.TimeoutSeconds = DefaultRunTimeout
		}
		if o.Detach || spec.TimeoutSeconds > MaxAttachedTimeout {
			spec.Detach = true
		}
		spec.Concurrency = o.ConcurrencyFor(spec.Detach, hosts, spec.Concurrency)
		request.Run = &spec
	default:
		spec := *original.Capability()
		spec.Input = slices.Clone(spec.Input)
		if o.TimeoutSet {
			spec.TimeoutSeconds = o.TimeoutSeconds
		}
		if spec.TimeoutSeconds == 0 {
			spec.TimeoutSeconds = DefaultRunTimeout
		}
		request.Do = &spec
	}

	return nil
}

// inputObject builds the input of a capability from KEY=VALUE words, all
// strings, sent as they were typed; the CLI changes no value.
func inputObject(pairs []string) (json.RawMessage, error) {
	object := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, clierr.Newf(clierr.ExitUsage, "write inputs as KEY=VALUE, for example: --do service.status service=nginx.service",
				"%q is not KEY=VALUE", sanitize.Line(pair))
		}
		if _, dup := object[key]; dup {
			return nil, clierr.Usagef("the input %q is given twice", sanitize.Line(key))
		}
		object[key] = value
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return nil, fmt.Errorf("encode the capability input: %w", err)
	}

	return encoded, nil
}

// validObject checks that text is one JSON object and returns it unchanged.
func validObject(text string) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &object); err != nil || object == nil {
		return nil, clierr.Newf(clierr.ExitUsage, `for example: --input-json '{"service":"nginx.service"}'`, "--input-json must be one JSON object")
	}

	return []byte(strings.TrimSpace(text)), nil
}
