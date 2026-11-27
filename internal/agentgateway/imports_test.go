package agentgateway

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBrokerImportsStayInAdapters keeps the broker library out of the gateway
// core (ADR-059): within the gateway only natsjwt.go may import nats-io, and
// nothing may import amqp091-go; the adapters live in internal/broker.
func TestBrokerImportsStayInAdapters(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		slash := filepath.ToSlash(path)
		inNATS := slash == "natsjwt.go"
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			if !inNATS && strings.Contains(spec.Path.Value, "nats-io/") {
				t.Errorf("%s imports %s; only natsjwt.go may", path, spec.Path.Value)
			}
			if strings.Contains(spec.Path.Value, "rabbitmq/amqp091-go") {
				t.Errorf("%s imports %s; only internal/broker/rabbitmq may", path, spec.Path.Value)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
