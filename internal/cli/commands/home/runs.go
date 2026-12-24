package home

import (
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
)

// homeRun is one recent run of the home document.
type homeRun struct {
	ID        string         `json:"id" yaml:"id"`
	State     string         `json:"state" yaml:"state"`
	Targets   map[string]int `json:"targets" yaml:"targets"`
	CreatedAt time.Time      `json:"createdAt" yaml:"createdAt"`
	// Title and Template are what ran, as in the list of runs.
	Title       string              `json:"title,omitempty" yaml:"title,omitempty"`
	TitleHidden bool                `json:"titleHidden,omitempty" yaml:"titleHidden,omitempty"`
	Template    *api.RunTemplateRef `json:"template,omitempty" yaml:"template,omitempty"`

	// what is the title of the text screen.
	what string
}

func homeRunOf(run api.OperationSummary) homeRun {
	return homeRun{ID: run.ID, State: run.State, Targets: run.Targets, CreatedAt: run.CreatedAt,
		Title: run.Title, TitleHidden: run.TitleHidden, Template: run.Template, what: shared.RunTitle(run)}
}

// withTitle puts what ran behind text, when the server says it.
func withTitle(text, title string) string {
	if title == "" {
		return text
	}

	return text + "  " + title
}
