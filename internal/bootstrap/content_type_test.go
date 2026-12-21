package bootstrap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/docs"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// TestEveryRouteWithABodyAcceptsOnlyJSON sends each documented route that
// takes a body the content types a browser can post cross-site without a
// preflight. Every one must be refused before it is read.
func TestEveryRouteWithABodyAcceptsOnlyJSON(t *testing.T) {
	c := newEngineServer(t, bootconfig.SQLite, "content-type", "content-type-owner-secret-phrase")
	var session struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "content-type-owner-secret-phrase"}, http.StatusOK, &session)

	recorder := httptest.NewRecorder()
	docs.SpecHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				In string `json:"in"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}

	checked := 0
	for path, operations := range spec.Paths {
		// Environments and members have numeric IDs.
		value := string(id)
		if strings.HasPrefix(path, "/api/v1/environments/") || strings.HasPrefix(path, "/api/v1/members/") {
			value = "1"
		}
		target := strings.ReplaceAll(strings.ReplaceAll(path, "{id}", value), "{environmentId}", "1")
		for method, operation := range operations {
			hasBody := false
			for _, parameter := range operation.Parameters {
				hasBody = hasBody || parameter.In == "body"
			}
			if !hasBody {
				continue
			}
			for _, contentType := range []string{"application/x-www-form-urlencoded", "text/plain", "multipart/form-data; boundary=x", ""} {
				checked++
				request := httptest.NewRequest(strings.ToUpper(method), target, strings.NewReader("name=x&role=owner"))
				request.RemoteAddr = fmt.Sprintf("10.9.%d.%d:40000", checked>>8&255, checked&255)
				request.Header.Set("Authorization", "Bearer "+session.Token)
				if contentType != "" {
					request.Header.Set("Content-Type", contentType)
				}
				response := httptest.NewRecorder()
				c.handler.ServeHTTP(response, request)
				if response.Code != http.StatusUnsupportedMediaType {
					t.Errorf("%s %s with Content-Type %q = %d %s, want 415", strings.ToUpper(method), path, contentType, response.Code, response.Body)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("the spec lists no route with a body")
	}
}
