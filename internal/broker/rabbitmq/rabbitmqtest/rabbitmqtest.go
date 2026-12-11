// Package rabbitmqtest gives tests an isolated RabbitMQ virtual host on a
// real server (ADR-065). Tests that need RabbitMQ call URL; without a server
// they skip, and with MACHINARCHY_REQUIRE_AMQP_TESTS set (CI) they fail.
package rabbitmqtest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

const (
	// URLEnv is the broker's AMQP URL, for example amqp://guest:guest@127.0.0.1:5672/.
	URLEnv = "MACHINARCHY_TEST_AMQP_URL"
	// ManagementEnv is the management API base URL (http://127.0.0.1:15672).
	// With it every call gets its own virtual host; without it all callers
	// share the broker's default virtual host and must not run in parallel.
	ManagementEnv = "MACHINARCHY_TEST_AMQP_MANAGEMENT_URL"
	// RequireEnv turns a missing broker into a failure instead of a skip.
	RequireEnv = "MACHINARCHY_REQUIRE_AMQP_TESTS"
)

// URL returns an AMQP URL (without credentials in the config sense: the
// guest account of the test broker) for a fresh virtual host that is deleted
// at cleanup. The user and password come from URLEnv.
func URL(t testing.TB) string {
	t.Helper()
	base := os.Getenv(URLEnv)
	if base == "" {
		if os.Getenv(RequireEnv) != "" {
			t.Fatalf("%s is set but %s is empty", RequireEnv, URLEnv)
		}
		t.Skipf("%s is not set; no RabbitMQ to test against (see CONTRIBUTING.md)", URLEnv)
	}
	management := os.Getenv(ManagementEnv)
	if management == "" {
		return base
	}
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatalf("%s: %v", URLEnv, err)
	}
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	vhost := "test_" + hex.EncodeToString(suffix)
	user := "guest"
	if parsed.User != nil && parsed.User.Username() != "" {
		user = parsed.User.Username()
	}
	password, _ := parsed.User.Password()
	// A client of its own, so no idle connection outlives the test.
	transport := &http.Transport{}
	client := &http.Client{Timeout: 10 * time.Second, Transport: transport}
	t.Cleanup(transport.CloseIdleConnections)
	call := func(method, path, body string) {
		// #nosec G704 -- the management URL is test configuration.
		request, err := http.NewRequest(method, management+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		request.SetBasicAuth(user, password)
		request.Header.Set("Content-Type", "application/json")
		// #nosec G704 -- the management URL is test configuration.
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("RabbitMQ management %s %s: %v", method, path, err)
		}
		_ = response.Body.Close()
		if response.StatusCode >= 300 {
			t.Fatalf("RabbitMQ management %s %s: status %d", method, path, response.StatusCode)
		}
	}
	call(http.MethodPut, "/api/vhosts/"+vhost, "")
	call(http.MethodPut, "/api/permissions/"+vhost+"/"+url.PathEscape(user), `{"configure":".*","write":".*","read":".*"}`)
	t.Cleanup(func() { call(http.MethodDelete, "/api/vhosts/"+vhost, "") })
	parsed.Path = "/" + vhost
	parsed.RawPath = ""
	return parsed.String()
}
