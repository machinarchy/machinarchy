package shared

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// How long the question whether there is a web UI may delay a command.
const webAddressBudget = 2 * time.Second

// WriteRunAddress prints where the run is in the web UI, on stderr and only
// for a person: not with --quiet or -o json. It says nothing when the server
// has no web UI or does not answer.
func WriteRunAddress(ctx context.Context, f *cli.Factory, client api.Client, id string) {
	if f.Config().Quiet() {
		return
	}
	if printer, err := f.Printer(f.Streams.Out, output.FormatTable); err != nil || printer.Format() != output.FormatTable {
		return
	}
	reader, ok := client.(interface {
		ServerVersion(ctx context.Context) (*api.ServerVersion, error)
	})
	if !ok {
		return
	}
	target, err := f.ResolveTarget()
	if err != nil {
		return
	}
	budget, cancel := context.WithTimeout(ctx, webAddressBudget)
	defer cancel()
	if info, err := reader.ServerVersion(budget); err != nil || !info.UI {
		return
	}
	address := strings.TrimRight(target.Server, "/") + "/runs/" + url.PathEscape(id)
	WriteLine(f.Streams.ErrOut, f.Style().Paint(ui.RoleDim, "Web:")+"  "+sanitize.Line(address))
}
