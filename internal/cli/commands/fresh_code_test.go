package commands_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// codeServer is a server whose changes need the fresh code 123456, or answer
// refusal to every one. It keeps the codes it was sent.
func codeServer(t *testing.T, refusal string) (*apiServer, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var codes []string
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"revision":{"revision":7,"config":{"operations":{"enabled":true,"allowedPrograms":["uptime"]}}}}`)
			return
		case strings.HasSuffix(r.URL.Path, "/validate"):
			_, _ = io.WriteString(w, `{"valid":true}`)
			return
		}
		code := r.Header.Get("Machinarchy-Code")
		mu.Lock()
		codes = append(codes, code)
		mu.Unlock()
		answer, status := refusal, http.StatusForbidden
		switch {
		case answer != "":
		case code == "":
			answer = "fresh_code_required"
		case code == "999999":
			answer, status = "second_factor_locked", http.StatusTooManyRequests
		case code != "123456":
			answer = "second_factor_invalid"
		default:
			_, _ = io.WriteString(w, `{"revision":8}`)
			return
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "refused: " + answer, "code": answer})
	})
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return codes
	}
}

func TestAChangeAsksForAFreshCode(t *testing.T) {
	for name, tt := range map[string]struct {
		refusal, stdin string
		args           []string
		exit           int
		codes, want    string
	}{
		"right code":       {stdin: "y\n123456\n", codes: "|123456", want: "fresh code from your authenticator app: "},
		"second try":       {stdin: "y\n000000\n123456\n", codes: "|000000|123456", want: "wrong or was already used"},
		"always wrong":     {stdin: "y\n1\n2\n3\n", exit: clierr.ExitAuth, codes: "|1|2|3", want: "Each code works once"},
		"codes stopped":    {stdin: "y\n999999\n", exit: clierr.ExitUnavailable, codes: "|999999", want: "too many wrong ones"},
		"no answer":        {stdin: "y\n\n", exit: clierr.ExitAuth, codes: "", want: "Run the command yourself at a terminal"},
		"no terminal":      {args: []string{"--yes"}, exit: clierr.ExitAuth, codes: "", want: "Run the command yourself at a terminal"},
		"no second factor": {refusal: "fresh_code_needs_second_factor", stdin: "y\n", exit: clierr.ExitAuth, codes: "", want: "Two-factor sign-in in your account menu"},
	} {
		t.Run(name, func(t *testing.T) {
			server, codes := codeServer(t, tt.refusal)
			got := allow(t, server, tt.stdin, append([]string{"df"}, tt.args...)...)
			if got.code != tt.exit || !strings.Contains(got.stderr, tt.want) {
				t.Errorf("result = %+v, want exit %d and %q", got, tt.exit, tt.want)
			}
			if sent := strings.Join(codes(), "|"); sent != tt.codes {
				t.Errorf("codes sent %q, want %q", sent, tt.codes)
			}
			if strings.Contains(got.stderr, "Only an owner") {
				t.Error("an owner is told to ask an owner")
			}
		})
	}
}
