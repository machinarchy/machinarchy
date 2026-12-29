package shared

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// FileMistakes shows everything that is wrong with a file at once, as ADR-128
// §9 prints it. With -o json or yaml it is one error, which is printed as a
// document.
func FileMistakes(f *cli.Factory, mistakes []api.ImportMistake) error {
	slices.SortStableFunc(mistakes, func(a, b api.ImportMistake) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
	})
	places, width := make([]string, len(mistakes)), 0
	for i, one := range mistakes {
		places[i] = sanitize.Line(one.File)
		if one.Line > 0 {
			places[i] += fmt.Sprintf(":%d", one.Line)
		}
		width = max(width, len(places[i]))
	}
	if format, err := f.OutputFormat(output.FormatTable); err == nil && format != output.FormatTable {
		texts := make([]string, len(mistakes))
		for i, one := range mistakes {
			texts[i] = strings.Trim(places[i]+" "+sanitize.Line(one.Thing), " ") + ": " + sanitize.Line(one.Message)
		}

		return clierr.Usagef("%s to fix. Nothing was saved. %s", Plural(len(mistakes), "thing"), strings.Join(texts, "; "))
	}
	out := f.Streams.ErrOut
	WriteLine(out, "Error: "+Plural(len(mistakes), "thing")+" to fix. Nothing was saved.\n")
	for i, one := range mistakes {
		WriteLine(out, strings.TrimRight(fmt.Sprintf("  %-*s  %s", width, places[i], sanitize.Line(one.Thing)), " "))
		WriteLine(out, "      "+sanitize.Line(one.Message))
	}

	return clierr.Reported(clierr.ExitUsage)
}
