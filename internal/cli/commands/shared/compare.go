package shared

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// LineChange is one line of a comparison: "+" is only in the later revision,
// "-" only in the earlier one, " " in both. From and To are its line numbers, 0
// where the revision lacks it.
type LineChange struct {
	Op   string `json:"op" yaml:"op"`
	From int    `json:"fromLine,omitempty" yaml:"fromLine,omitempty"`
	To   int    `json:"toLine,omitempty" yaml:"toLine,omitempty"`
	Text string `json:"text" yaml:"text"`
}

// Comparison is what differs between two revisions, as lines of YAML.
type Comparison struct {
	Name    string       `json:"name" yaml:"name"`
	From    uint64       `json:"from" yaml:"from"`
	To      uint64       `json:"to" yaml:"to"`
	Same    bool         `json:"same" yaml:"same"`
	Changes []LineChange `json:"changes" yaml:"changes"`
	lines   []LineChange
}

// ComparedRevisions reads [FROM [TO]]: without TO the latest, without FROM the
// one before it.
func ComparedRevisions(args []string, latest uint64) (from, to uint64, err error) {
	numbers := make([]uint64, len(args))
	for i, arg := range args {
		if numbers[i], err = strconv.ParseUint(arg, 10, 63); err != nil || numbers[i] == 0 {
			return 0, 0, clierr.Usagef("%q is not a revision number", sanitize.Line(arg))
		}
	}
	switch {
	case len(numbers) == 2:
		from, to = numbers[0], numbers[1]
	case len(numbers) == 1:
		from, to = numbers[0], latest
	case latest < 2:
		return 0, 0, clierr.Usagef("there is only one revision, so there is nothing to compare it with")
	default:
		from, to = latest-1, latest
	}
	if from == to {
		return 0, 0, clierr.Usagef("name two different revisions; the latest is %d", latest)
	}

	return from, to, nil
}

// CompareRevisions compares what the server returned for two revisions.
func CompareRevisions(name string, from, to uint64, before, after any) (*Comparison, error) {
	old, err := yamlLines(before)
	if err != nil {
		return nil, err
	}
	changed, err := yamlLines(after)
	if err != nil {
		return nil, err
	}
	result := &Comparison{Name: name, From: from, To: to, Changes: []LineChange{}, lines: compareLines(old, changed)}
	for _, line := range result.lines {
		if line.Op != " " {
			result.Changes = append(result.Changes, line)
		}
	}
	result.Same = len(result.Changes) == 0

	return result, nil
}

func yamlLines(value any) ([]string, error) {
	text, err := yaml.Marshal(wholeNumbers(value))
	if err != nil {
		return nil, fmt.Errorf("write the revision as YAML: %w", err)
	}

	return strings.Split(strings.TrimSuffix(string(text), "\n"), "\n"), nil
}

// wholeNumbers keeps YAML from writing a decoded JSON number as 1e+06.
func wholeNumbers(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, member := range v {
			out[key] = wholeNumbers(member)
		}

		return out
	case []any:
		out := make([]any, len(v))
		for i, member := range v {
			out[i] = wholeNumbers(member)
		}

		return out
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
			return int64(v)
		}
	}

	return value
}

// maxCompared bounds the table of compareLines, 4 bytes a cell. Past it the
// part that differs is shown as removed and added as a whole.
const maxCompared = 4 << 20

// compareLines finds the longest common run of lines and marks the rest.
func compareLines(before, after []string) []LineChange {
	head := 0
	for head < len(before) && head < len(after) && before[head] == after[head] {
		head++
	}
	tail := 0
	for tail < len(before)-head && tail < len(after)-head && before[len(before)-1-tail] == after[len(after)-1-tail] {
		tail++
	}
	a, b := before[head:len(before)-tail], after[head:len(after)-tail]

	lines := make([]LineChange, 0, len(before)+len(b))
	for i := range head {
		lines = append(lines, LineChange{" ", i + 1, i + 1, before[i]})
	}
	// common[i][j] is the length of the longest common part of a[i:] and b[j:].
	width := len(b) + 1
	var common []int32
	if (len(a)+1)*width <= maxCompared {
		common = make([]int32, (len(a)+1)*width)
		for i := len(a) - 1; i >= 0; i-- {
			for j := len(b) - 1; j >= 0; j-- {
				if a[i] == b[j] {
					common[i*width+j] = common[(i+1)*width+j+1] + 1
				} else {
					common[i*width+j] = max(common[(i+1)*width+j], common[i*width+j+1])
				}
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case common != nil && i < len(a) && j < len(b) && a[i] == b[j]:
			lines = append(lines, LineChange{" ", head + i + 1, head + j + 1, a[i]})
			i++
			j++
		case i < len(a) && (j == len(b) || common == nil || common[(i+1)*width+j] >= common[i*width+j+1]):
			lines = append(lines, LineChange{"-", head + i + 1, 0, a[i]})
			i++
		default:
			lines = append(lines, LineChange{"+", 0, head + j + 1, b[j]})
			j++
		}
	}
	for k := tail; k > 0; k-- {
		lines = append(lines, LineChange{" ", len(before) - k + 1, len(after) - k + 1, before[len(before)-k]})
	}

	return lines
}

// comparedContext is how many unchanged lines are shown around a change.
const comparedContext = 3

// Write prints a unified diff, which needs no colour to read, under one line
// that says how much changed.
func (c *Comparison) Write(out io.Writer) {
	if c.Same {
		WriteLine(out, fmt.Sprintf("No difference between revisions %d and %d of %s.", c.From, c.To, sanitize.Line(c.Name)))

		return
	}
	added := 0
	near := make([]bool, len(c.lines))
	for i, line := range c.lines {
		if line.Op == " " {
			continue
		}
		if line.Op == "+" {
			added++
		}
		for k := max(0, i-comparedContext); k <= min(len(c.lines)-1, i+comparedContext); k++ {
			near[k] = true
		}
	}
	WriteLine(out, fmt.Sprintf("%s: %s added, %s removed.", sanitize.Line(c.Name), Plural(added, "line"), Plural(len(c.Changes)-added, "line")))
	WriteLine(out, fmt.Sprintf("--- revision %d", c.From))
	WriteLine(out, fmt.Sprintf("+++ revision %d", c.To))
	from, to := 0, 0 // the last line of each revision passed so far
	for i := 0; i < len(c.lines); {
		end := i
		for end < len(c.lines) && near[end] == near[i] {
			end++
		}
		part := c.lines[i:end]
		olds, news := 0, 0
		for _, line := range part {
			if line.Op != "+" {
				olds++
			}
			if line.Op != "-" {
				news++
			}
		}
		if near[i] {
			WriteLine(out, fmt.Sprintf("@@ -%s +%s @@", span(from, olds), span(to, news)))
			for _, line := range part {
				WriteLine(out, line.Op+sanitize.Text(line.Text))
			}
		}
		from, to, i = from+olds, to+news, end
	}
}

// span is a line range of a unified diff: where it starts and its length. An
// empty one names the line before it.
func span(passed, count int) string {
	if count == 0 {
		return fmt.Sprintf("%d,0", passed)
	}

	return fmt.Sprintf("%d,%d", passed+1, count)
}
