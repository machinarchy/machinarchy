package resource

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const fullWorkflow = `
apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - id: drain
        kind: run
        argv: [lbctl, drain]
        timeoutSeconds: 60
        onFailure: compensate
        compensate:
          - {id: return, kind: run, argv: [lbctl, enable], timeoutSeconds: 60}
      - id: stop
        kind: capability
        task: service.control
        input: {name: web, action: stop}
        when: {hostMatches: {selector: "role=web"}}
  - parallel: true
    steps:
      - {id: deploy, kind: apply, assignment: web}
      - {id: verify, kind: health_check, assignment: web, delaySeconds: 30}
  - steps:
      - {id: sign-off, kind: approval}
`

func TestParseWorkflowDocument(t *testing.T) {
	parsed, err := ParseWorkflowDocument([]byte(fullWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Document.Stages) != 3 || len(parsed.Document.Tasks()) != 3 || len(parsed.SHA256) != 64 {
		t.Fatalf("parsed = %+v", parsed.Document)
	}
	// The canonical JSON is accepted again and has the same digest.
	again, err := ParseWorkflowDocument(parsed.Canonical)
	if err != nil || again.SHA256 != parsed.SHA256 {
		t.Fatalf("canonical form = %v", err)
	}
}

func TestParseWorkflowDocumentRefusals(t *testing.T) {
	doc := func(steps string) string {
		return `{"apiVersion":"machinarchy.io/workflow/v1","stages":[{"steps":[` + steps + `]}]}`
	}
	run := `{"id":"a","kind":"run","argv":["uptime"],"timeoutSeconds":60}`
	many := func(count int) string {
		steps := make([]string, count)
		for i := range steps {
			steps[i] = fmt.Sprintf(`{"id":"s%d","kind":"approval"}`, i)
		}
		return strings.Join(steps, ",")
	}
	stages := func(count, each int) string {
		list := make([]string, count)
		for i := range list {
			steps := make([]string, each)
			for j := range steps {
				steps[j] = fmt.Sprintf(`{"id":"s%d-%d","kind":"approval"}`, i, j)
			}
			list[i] = `{"steps":[` + strings.Join(steps, ",") + `]}`
		}
		return `{"apiVersion":"machinarchy.io/workflow/v1","stages":[` + strings.Join(list, ",") + `]}`
	}
	compensations := make([]string, MaxWorkflowCompensationSteps+1)
	for i := range compensations {
		compensations[i] = fmt.Sprintf(`{"id":"c%d","kind":"run","argv":["true"],"timeoutSeconds":5}`, i)
	}
	withCompensation := func(inner string) string {
		return doc(`{"id":"a","kind":"apply","assignment":"web","compensate":[` + inner + `]}`)
	}

	for name, document := range map[string]string{
		"empty":                    ``,
		"not an object":            `[1]`,
		"too large":                strings.Repeat(" ", MaxWorkflowBytes+1),
		"other apiVersion":         `{"apiVersion":"machinarchy.io/workflow/v2","stages":[{"steps":[` + run + `]}]}`,
		"no stages":                `{"apiVersion":"machinarchy.io/workflow/v1","stages":[]}`,
		"empty stage":              doc(``),
		"too many stages":          stages(MaxWorkflowStages+1, 1),
		"too many steps in stage":  doc(many(MaxWorkflowStageSteps + 1)),
		"too many steps":           stages(6, MaxWorkflowStageSteps),
		"unknown field":            doc(`{"id":"a","kind":"approval","retry":1}`),
		"field in other case":      doc(`{"id":"a","kind":"run","Argv":["uptime"],"timeoutSeconds":60}`),
		"repeated JSON key":        doc(`{"id":"a","kind":"run","argv":["uptime"],"argv":["reboot"],"timeoutSeconds":60}`),
		"repeated YAML key":        "apiVersion: machinarchy.io/workflow/v1\nstages: []\nstages: []\n",
		"YAML anchor":              "apiVersion: &v machinarchy.io/workflow/v1\nstages: []\n",
		"two documents":            "apiVersion: machinarchy.io/workflow/v1\n---\na: 1\n",
		"no id":                    doc(`{"kind":"approval"}`),
		"repeated id":              doc(run + `,` + run),
		"unknown kind":             doc(`{"id":"a","kind":"shell"}`),
		"shell string":             doc(`{"id":"a","kind":"run","argv":"uptime","timeoutSeconds":60}`),
		"run without argv":         doc(`{"id":"a","kind":"run","timeoutSeconds":60}`),
		"run without timeout":      doc(`{"id":"a","kind":"run","argv":["uptime"]}`),
		"run timeout too long":     doc(`{"id":"a","kind":"run","argv":["uptime"],"timeoutSeconds":999999}`),
		"run with task":            doc(`{"id":"a","kind":"run","argv":["uptime"],"timeoutSeconds":60,"task":"service.status"}`),
		"capability without task":  doc(`{"id":"a","kind":"capability"}`),
		"capability exec.run":      doc(`{"id":"a","kind":"capability","task":"exec.run","input":{"argv":["uptime"]},"timeoutSeconds":60}`),
		"capability internal task": doc(`{"id":"a","kind":"capability","task":"config.apply"}`),
		"capability elevation":     doc(`{"id":"a","kind":"capability","task":"executor.prepare"}`),
		"capability input list":    doc(`{"id":"a","kind":"capability","task":"service.status","input":[1]}`),
		"fraction":                 doc(`{"id":"a","kind":"capability","task":"service.status","input":{"n":1.5}}`),
		"apply without assignment": doc(`{"id":"a","kind":"apply"}`),
		"apply with timeout":       doc(`{"id":"a","kind":"apply","assignment":"web","timeoutSeconds":60}`),
		"apply with argv":          doc(`{"id":"a","kind":"apply","assignment":"web","argv":["uptime"]}`),
		"delay on apply":           doc(`{"id":"a","kind":"apply","assignment":"web","delaySeconds":1}`),
		"delay too long":           doc(`{"id":"a","kind":"health_check","assignment":"web","delaySeconds":3601}`),
		"empty condition":          doc(`{"id":"a","kind":"apply","assignment":"web","when":{"hostMatches":{}}}`),
		"expression condition":     doc(`{"id":"a","kind":"apply","assignment":"web","when":"exit == 0"}`),
		"unknown onFailure":        doc(`{"id":"a","kind":"apply","assignment":"web","onFailure":"continue"}`),
		"conditional approval":     doc(`{"id":"a","kind":"approval","when":{"hostMatches":{"all":true}}}`),
		"too many compensations":   withCompensation(strings.Join(compensations, ",")),
		"compensation by apply":    withCompensation(`{"id":"c","kind":"apply","assignment":"web"}`),
		"nested compensation":      withCompensation(`{"id":"c","kind":"run","argv":["true"],"timeoutSeconds":5,"compensate":[` + run + `]}`),
		"compensation id repeated": withCompensation(`{"id":"a","kind":"run","argv":["true"],"timeoutSeconds":5}`),
	} {
		if _, err := ParseWorkflowDocument([]byte(document)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v", name, err)
		}
	}
}

// A refusal never repeats what was submitted: arguments may be sensitive.
func TestWorkflowRefusalHidesValues(t *testing.T) {
	for _, document := range []string{
		`{"apiVersion":"machinarchy.io/workflow/v1","stages":[{"steps":[{"id":"a","kind":"run","argv":["hunter2"],"timeoutSeconds":999999}]}]}`,
		`{"apiVersion":"machinarchy.io/workflow/v1","stages":[{"steps":[{"id":"a","kind":"run","argv":["x"],"hunter2":1}]}]}`,
		`{"apiVersion":"hunter2","stages":[]}`,
	} {
		_, err := ParseWorkflowDocument([]byte(document))
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("refusal = %v", err)
		}
	}
}
