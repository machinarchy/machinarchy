package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

func TestSubmitOperationIdempotencyHeader(t *testing.T) {
	var headers []string
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Values("Idempotency-Key")
		data, _ := io.ReadAll(r.Body)
		body = string(data)
		_, _ = w.Write([]byte(`{"id":"o1","idempotencyKey":"deploy-1"}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewHTTPClient(profile.Target{Server: server.URL, Token: "token"})
	if err != nil {
		t.Fatal(err)
	}
	op, err := client.SubmitOperation(context.Background(), OperationInput{IdempotencyKey: "deploy-1"})
	if err != nil || len(headers) != 1 || headers[0] != "deploy-1" || op.IdempotencyKey != "deploy-1" || strings.Contains(body, "deploy-1") {
		t.Fatalf("headers %v, body %s, operation %+v, %v", headers, body, op, err)
	}
	if _, err := client.SubmitOperation(context.Background(), OperationInput{}); err != nil || len(headers) != 0 {
		t.Fatalf("no key sent headers %v, %v", headers, err)
	}
}
