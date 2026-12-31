package hosts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

const (
	testToken = "mae_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	testSum   = "50d858e0985ecc7f60418aaf0cc5ab587f42c2570a884095a9e8ccacd0f6545c"
	testURL   = "https://ops.example.com/install/agent.sh"
)

func TestInstallCommandForms(t *testing.T) {
	installer := agentInstaller{url: testURL, sha256: testSum}
	allow := []string{"config.apply file /etc/a", "config.apply group web"}
	for want, got := range map[string]string{
		"curl -fsS " + testURL + " | sudo bash -s -- " + testToken: installer.command(true, testToken, nil),
		"curl -fsS " + testURL + " | sudo bash":                    installer.command(true, "", nil),
		"curl -fsS " + testURL + " | sudo bash -s -- " + testToken + " \\\n  --allow 'config.apply file /etc/a' \\\n  --allow 'config.apply group web'": installer.command(true, testToken, allow),
		"curl -fsS " + testURL + " | sudo bash -s -- \\\n  --allow 'config.apply file /etc/a' \\\n  --allow 'config.apply group web'":                   installer.command(true, "", allow),
		"curl -fsSko agent.sh " + testURL + " &&\necho '" + testSum + "  agent.sh' | sha256sum -c --quiet &&\nsudo bash agent.sh " + testToken:          installer.command(false, testToken, nil),
	} {
		if got != want {
			t.Errorf("command = %q\nwant      %q", got, want)
		}
	}
}

// Whoever stands between the machine and the server could send another script.
func TestInstallCommandNeverRunsAnUncheckedScript(t *testing.T) {
	for _, address := range []string{"https://ops.example.com", "https://10.0.0.1", "http://ops.example.com", "https://[fd00::1]:8443", "https://ops.lan"} {
		installer := agentInstaller{url: address + "/install/agent.sh", sha256: testSum}
		known := installer.knownCertificate(profile.Target{})
		if known != (address == "https://ops.example.com") {
			t.Errorf("%s: known = %t", address, known)
		}
		for _, token := range []string{"", testToken} {
			for _, form := range []bool{known, false} {
				got := installer.command(form, token, []string{"config.apply group web"})
				insecure := strings.Contains(got, "-k") || strings.Contains(got, "fsSk") || strings.Contains(got, "--insecure")
				if insecure && (strings.Contains(got, "| sudo") || !strings.Contains(got, "sha256sum -c --quiet &&\nsudo bash agent.sh")) {
					t.Errorf("an unchecked script would run as root: %s", got)
				}
			}
		}
	}
	installer := agentInstaller{url: testURL, sha256: testSum}
	for name, target := range map[string]profile.Target{"CA file": {CAFile: "ca.crt"}, "fingerprint": {Authority: []byte("certificate")}} {
		if installer.knownCertificate(target) {
			t.Errorf("%s: the certificate counts as known everywhere", name)
		}
	}
}

func TestInstallerOfRefusesWhatWouldChangeTheCommand(t *testing.T) {
	for _, key := range []api.ControllerKey{
		{InstallURL: testURL + ";id", InstallSHA256: testSum},
		{InstallURL: testURL + "\n", InstallSHA256: testSum},
		{InstallURL: "https://ops.example.com/$(id)/install/agent.sh", InstallSHA256: testSum},
		{InstallURL: "file:///install/agent.sh", InstallSHA256: testSum},
		{InstallURL: "https://user:pw@ops.example.com/install/agent.sh", InstallSHA256: testSum},
		{InstallURL: "https://ops.example.com/other.sh", InstallSHA256: testSum},
		{InstallURL: "https://" + strings.Repeat("a", 600) + "/install/agent.sh", InstallSHA256: testSum},
		{InstallURL: testURL, InstallSHA256: testSum + "'"},
		{InstallURL: testURL},
		{InstallSHA256: testSum},
	} {
		if got, err := installerOf(&key); err == nil {
			t.Errorf("%q %q was taken: %+v", key.InstallURL, key.InstallSHA256, got)
		}
	}
	if got, err := installerOf(&api.ControllerKey{}); err != nil || got != nil {
		t.Errorf("an older server = %+v, %v", got, err)
	}
	if got, err := installerOf(&api.ControllerKey{InstallURL: testURL, InstallSHA256: testSum}); err != nil || got == nil {
		t.Errorf("a right answer = %+v, %v", got, err)
	}
}

// The CLI asks for the script as the machine will, without a credential.
func TestTryInstallerSaysWhatIsWrong(t *testing.T) {
	const script = "#!/usr/bin/env bash\n"
	sum := sha256.Sum256([]byte(script))
	right := hex.EncodeToString(sum[:])
	mux := http.NewServeMux()
	mux.HandleFunc("/install/agent.sh", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("a credential was sent for the script")
		}
		_, _ = w.Write([]byte(script))
	})
	mux.HandleFunc("/moved/install/agent.sh", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/install/agent.sh", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	secure := httptest.NewTLSServer(mux)
	defer secure.Close()
	// Loopback is a warning of its own, so another name leads to the test server.
	usual, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatal("unexpected default transport")
	}
	defer func() { http.DefaultTransport = usual }()
	leadTo := func(address string) {
		changed := usual.Clone()
		changed.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}
		http.DefaultTransport = changed
	}

	leadTo(server.Listener.Addr().String())
	for name, c := range map[string]struct{ url, sum, warning string }{
		"right":     {"http://ops.example.com/install/agent.sh", right, ""},
		"redirect":  {"http://ops.example.com/moved/install/agent.sh", right, "redirects to /install/agent.sh"},
		"no answer": {"http://ops.example.com/gone/install/agent.sh", right, "did not answer here: it answered 404"},
		"changed":   {"http://ops.example.com/install/agent.sh", testSum, "gives another script"},
		"localhost": {"http://localhost:8080/install/agent.sh", right, "only the machine it runs on can reach"},
	} {
		known, warning := tryInstaller(context.Background(), agentInstaller{url: c.url, sha256: c.sum}, profile.Target{})
		if known || (c.warning == "") != (warning == "") || !strings.Contains(warning, c.warning) {
			t.Errorf("%s: known %t, warning %q, want %q", name, known, warning, c.warning)
		}
	}

	// A public name with a certificate that this computer does not know.
	leadTo(secure.Listener.Addr().String())
	if known, warning := tryInstaller(context.Background(), agentInstaller{url: testURL, sha256: right}, profile.Target{}); known || warning != "" {
		t.Errorf("an unknown certificate needs the checksum: known %t, warning %q", known, warning)
	}
}

// The commands are pasted into whatever shell the person has.
func TestInstallCommandIsReadTheSameByEveryShell(t *testing.T) {
	line := `config.apply file /srv/it's "$HOME" !x \n *`
	programs := map[string]string{
		"curl":      "printf '%s\\n' \"$@\" >curl.args\ncase $1 in -fsSko) echo script >\"$2\" ;; esac\n",
		"sha256sum": "cat >sum.in\n",
		"sudo":      "printf '%s\\n' \"$@\" >sudo.args\n",
	}
	for _, shell := range []string{"sh", "bash", "zsh", "dash"} {
		path, err := exec.LookPath(shell)
		if err != nil {
			t.Logf("%s is not here", shell)
			continue
		}
		for _, address := range []string{"https://ops.example.com", "https://[fd00::1]:8443"} {
			for _, known := range []bool{true, false} {
				dir := t.TempDir()
				for name, body := range programs {
					if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o700); err != nil { // #nosec G306 -- a stand-in program
						t.Fatal(err)
					}
				}
				read := func(name string) string {
					data, _ := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- a file of the test
					return string(data)
				}
				installer := agentInstaller{url: address + "/install/agent.sh", sha256: testSum}
				command := exec.Command(path, "-c", installer.command(known, testToken, []string{line, "executor.probe"})) // #nosec G204 -- the command under test
				command.Dir, command.Env = dir, []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=/home/x"}
				if out, err := command.CombinedOutput(); err != nil {
					t.Fatalf("%s, known %t: %v %s", shell, known, err, out)
				}
				start := "bash\nagent.sh\n"
				if known {
					start = "bash\n-s\n--\n"
				}
				if got := read("sudo.args"); got != start+testToken+"\n--allow\n"+line+"\n--allow\nexecutor.probe\n" {
					t.Errorf("%s, known %t: sudo got %q", shell, known, got)
				}
				if got := read("curl.args"); !strings.HasSuffix(got, installer.url+"\n") {
					t.Errorf("%s: curl got %q", shell, got)
				}
				if got := read("sum.in"); !known && got != testSum+"  agent.sh\n" {
					t.Errorf("%s: sha256sum got %q", shell, got)
				}
			}
		}
	}
}
