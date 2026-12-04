package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func sampleHosts() []api.Host {
	checked := time.Date(2026, 12, 4, 12, 0, 0, 0, time.FixedZone("", 2*3600))
	return []api.Host{
		{Metadata: api.HostMetadata{ID: "7", Name: "web-01", EnvironmentID: 2}, Spec: api.HostSpec{AccessTarget: api.HostAccessTarget{Endpoint: "10.0.0.7:22"}},
			Status: api.HostStatus{Phase: "Active", Conditions: []api.Condition{{Type: "Ready", Status: "True", Reason: "SSHVerified"}}, LastObservedAt: &checked}},
		{Metadata: api.HostMetadata{ID: "12", Name: "db"}, Status: api.HostStatus{Phase: "Pending"}},
	}
}

func render(t *testing.T, format Format, options Options, call func(*Printer) error) string {
	t.Helper()

	var buffer bytes.Buffer
	printer, err := NewPrinter(&buffer, format, options)
	if err != nil {
		t.Fatalf("NewPrinter: %v", err)
	}
	if err := call(printer); err != nil {
		t.Fatalf("render: %v", err)
	}

	return buffer.String()
}

func TestParseFormat(t *testing.T) {
	valid := map[string]Format{
		"":      FormatTable,
		"table": FormatTable,
		"TABLE": FormatTable,
		"json":  FormatJSON,
		" Json": FormatJSON,
		"yaml":  FormatYAML,
		"yml":   FormatYAML,
		"name":  FormatTable, // listing of identifiers; the config store turns quiet on
	}
	for input, want := range valid {
		got, err := ParseFormat(input)
		if err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v; want %q", input, got, err, want)
		}
	}

	for _, input := range []string{"xml", "csv", "wide"} {
		_, err := ParseFormat(input)
		if err == nil {
			t.Errorf("ParseFormat(%q) succeeded", input)
			continue
		}
		if clierr.ExitCode(err) != clierr.ExitUsage {
			t.Errorf("ParseFormat(%q) exit code = %d, want %d", input, clierr.ExitCode(err), clierr.ExitUsage)
		}
		want := `unsupported output format "` + input + `"; choose table, json, yaml, or name`
		if err.Error() != want {
			t.Errorf("ParseFormat(%q) message = %q, want %q", input, err.Error(), want)
		}
	}
}

func TestNewPrinterValidation(t *testing.T) {
	if _, err := NewPrinter(nil, FormatTable, Options{}); err == nil {
		t.Error("NewPrinter accepted a nil writer")
	}

	_, err := NewPrinter(&bytes.Buffer{}, Format("xml"), Options{})
	if err == nil || clierr.ExitCode(err) != clierr.ExitUsage {
		t.Errorf("NewPrinter(xml) = %v (exit %d), want a usage error", err, clierr.ExitCode(err))
	}
}

func TestHostTable(t *testing.T) {
	output := render(t, FormatTable, Options{}, func(p *Printer) error { return p.Hosts(sampleHosts()) })

	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want a header and two rows:\n%s", len(lines), output)
	}

	checked := strings.Fields(sampleHosts()[0].Status.LastObservedAt.Local().Format("2006-01-02 15:04"))
	want := [][]string{
		{"NAME", "ID", "ENVIRONMENT", "ENDPOINT", "PHASE", "READY", "REASON", "CHECKED"},
		{"web-01", "7", "2", "10.0.0.7:22", "Active", "True", "SSHVerified", checked[0], checked[1]},
		{"db", "12", "-", "-", "Pending", "-", "-", "-"},
	}
	for index, line := range lines {
		got := strings.Fields(line)
		if strings.Join(got, "|") != strings.Join(want[index], "|") {
			t.Errorf("line %d = %v, want %v", index, got, want[index])
		}
	}

	// Columns must line up: the ID column starts at the same offset on every row.
	offset := strings.Index(lines[0], "ID")
	for _, line := range lines[1:] {
		if len(line) <= offset || line[offset-2] != ' ' {
			t.Errorf("row %q is not aligned with the header at offset %d", line, offset)
		}
	}
}

// An empty list prints the message alone, not inside an empty table (G-13C-03).
func TestEmptyHostTableSaysSoPlainly(t *testing.T) {
	output := render(t, FormatTable, Options{}, func(p *Printer) error { return p.Hosts(nil) })
	if output != "No resources found.\n" {
		t.Fatalf("output = %q", output)
	}
}

func TestNoHeaders(t *testing.T) {
	output := render(t, FormatTable, Options{NoHeaders: true}, func(p *Printer) error { return p.Hosts(sampleHosts()) })

	if strings.Contains(output, "NAME") {
		t.Fatalf("header was printed:\n%s", output)
	}
	if lines := strings.Split(strings.TrimRight(output, "\n"), "\n"); len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), output)
	}
}

func TestQuietPrintsOnlyIdentifiers(t *testing.T) {
	output := render(t, FormatTable, Options{Quiet: true}, func(p *Printer) error { return p.Hosts(sampleHosts()) })
	if output != "7\n12\n" {
		t.Fatalf("quiet list = %q", output)
	}

	output = render(t, FormatTable, Options{Quiet: true}, func(p *Printer) error { return p.Host(sampleHosts()[1]) })
	if output != "12\n" {
		t.Fatalf("quiet single = %q", output)
	}

	output = render(t, FormatTable, Options{Quiet: true}, func(p *Printer) error { return p.Hosts(nil) })
	if output != "" {
		t.Fatalf("quiet empty = %q, want nothing", output)
	}

	// Quiet only concerns human-readable output; documents stay complete.
	output = render(t, FormatJSON, Options{Quiet: true}, func(p *Printer) error { return p.Hosts(sampleHosts()) })
	if !strings.Contains(output, `"name": "web-01"`) {
		t.Fatalf("quiet must not strip JSON documents: %s", output)
	}
}

func TestJSONOutput(t *testing.T) {
	output := render(t, FormatJSON, Options{}, func(p *Printer) error { return p.Hosts(sampleHosts()) })

	var decoded []map[string]any
	if err := json.Unmarshal([]byte(output), &decoded); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, output)
	}
	if len(decoded) != 2 || decoded[0]["metadata"].(map[string]any)["name"] != "web-01" {
		t.Fatalf("decoded = %v", decoded)
	}
	if !strings.Contains(output, "\n  {") {
		t.Errorf("JSON is not indented with two spaces:\n%s", output)
	}

	single := render(t, FormatJSON, Options{}, func(p *Printer) error { return p.Host(sampleHosts()[0]) })
	var object map[string]any
	if err := json.Unmarshal([]byte(single), &object); err != nil || object["metadata"].(map[string]any)["id"] != "7" {
		t.Fatalf("single = %s, err = %v", single, err)
	}
}

func TestYAMLOutput(t *testing.T) {
	output := render(t, FormatYAML, Options{}, func(p *Printer) error { return p.Hosts(sampleHosts()) })

	for _, want := range []string{"name: web-01", "endpoint: 10.0.0.7:22", "environmentId: 2", "phase: Active"} {
		if !strings.Contains(output, want) {
			t.Errorf("YAML output lacks %q:\n%s", want, output)
		}
	}
}

func TestOutputNeverContainsCredentialFields(t *testing.T) {
	for _, format := range []Format{FormatJSON, FormatYAML} {
		output := strings.ToLower(render(t, format, Options{}, func(p *Printer) error { return p.Hosts(sampleHosts()) }))
		for _, forbidden := range []string{"password", "secret", "private", "passphrase", "token"} {
			if strings.Contains(output, forbidden) {
				t.Errorf("%s output of a host contains %q", format, forbidden)
			}
		}
	}
}

func TestTableCellsCannotBreakRows(t *testing.T) {
	hosts := []api.Host{{Metadata: api.HostMetadata{ID: "1", Name: "evil\tname\nwith\rbreaks"}}}
	output := render(t, FormatTable, Options{}, func(p *Printer) error { return p.Hosts(hosts) })

	if lines := strings.Split(strings.TrimRight(output, "\n"), "\n"); len(lines) != 2 {
		t.Fatalf("a host name produced %d lines, want header + 1 row:\n%q", len(lines), output)
	}
}

func TestDocumentRefusesTableFormat(t *testing.T) {
	printer, err := NewPrinter(&bytes.Buffer{}, FormatTable, Options{})
	if err != nil {
		t.Fatal(err)
	}

	err = printer.Document(map[string]string{"a": "b"})
	if err == nil || clierr.ExitCode(err) != clierr.ExitUsage {
		t.Fatalf("Document on a table printer = %v (exit %d), want a usage error", err, clierr.ExitCode(err))
	}
}

func TestGenericTable(t *testing.T) {
	output := render(t, FormatTable, Options{}, func(p *Printer) error {
		return p.Table([]string{"A", "B"}, [][]string{{"1", "2"}, {"3", "4"}})
	})
	if lines := strings.Split(strings.TrimRight(output, "\n"), "\n"); len(lines) != 3 {
		t.Fatalf("output = %q", output)
	}

	output = render(t, FormatTable, Options{NoHeaders: true}, func(p *Printer) error {
		return p.Table([]string{"A", "B"}, [][]string{{"1", "2"}})
	})
	if strings.Contains(output, "A") || !strings.Contains(output, "1") {
		t.Fatalf("output = %q", output)
	}
}
