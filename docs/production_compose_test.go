package docs_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The production Compose file (docs/operator/install.md) starts only with
// secrets that the person made, runs no image that can change under it, and
// says no setting that .env.example does not explain.
func TestProductionCompose(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		content, err := os.ReadFile("../deployments/production/" + name) // #nosec G304 -- fixed names below
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	compose, first, example := read("docker-compose.yml"), read("first-start.yml"), read(".env.example")
	settings := read("server.env")

	images := regexp.MustCompile(`(?m)^\s+image: (.+)$`).FindAllStringSubmatch(compose+first, -1)
	if len(images) != 2 {
		t.Errorf("images = %v, want the server and Caddy", images)
	}
	for _, image := range images {
		pinned := regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(image[1])
		release := strings.HasPrefix(image[1], "ghcr.io/machinarchy/machinarchy-monolith:${INSTALL_VERSION:?")
		if !pinned && !release {
			t.Errorf("image %q is neither pinned by digest nor the release that .env names", image[1])
		}
	}

	// A secret reaches the server as a file only, so `docker inspect` does not
	// show it, and Compose stops when the variable is not set.
	secrets := map[string]string{
		"INSTALL_SESSION_SIGNING_KEY": compose, "INSTALL_ENCRYPTION_SECRET": compose, "INSTALL_OWNER_PASSWORD": first,
	}
	for name, file := range secrets {
		if !strings.Contains(file, "\n    environment: "+name+"\n") {
			t.Errorf("%s is not the source of a Compose secret", name)
		}
		if strings.Contains(compose+first, "${"+name) {
			t.Errorf("%s is put into a container's environment", name)
		}
		if name != "INSTALL_OWNER_PASSWORD" && !strings.Contains(example, "\n"+name+"=\n") {
			t.Errorf(".env.example does not list %s without a value", name)
		}
	}

	// Compose prefers the shell to .env, so a name the server itself reads
	// could silently replace the saved secret or widen what it may run.
	for _, match := range regexp.MustCompile(`(?:\$\{|\n    environment: )([A-Z_]+)`).FindAllStringSubmatch(compose+first, -1) {
		if name := match[1]; !strings.HasPrefix(name, "INSTALL_") {
			t.Errorf("%s comes from the shell or .env; its name must start with INSTALL_", name)
		} else if !strings.HasPrefix(name, "INSTALL_OWNER_") && !regexp.MustCompile(`(?m)^(# )?`+name+`=`).MatchString(example) {
			t.Errorf(".env.example does not explain %s", name)
		}
	}

	// server.env is visible in `docker inspect`, and a beginner's server does
	// not run just anything.
	if found := regexp.MustCompile(`(?m)^\w*(SECRET|PASSWORD|TOKEN|KEY)\w*=`).FindString(settings); found != "" {
		t.Errorf("server.env holds a secret: %s", found)
	}
	if !strings.Contains(settings, "\nMACHINARCHY_EXECUTION_ALLOWED_PROGRAMS=uptime,df -h,free -m,uname -a\n") {
		t.Error("server.env allows other commands than the four of ADR-120")
	}

	// Only Caddy may say who the client is.
	proxy := regexp.MustCompile(`MACHINARCHY_TRUSTED_PROXIES: (\S+)`).FindStringSubmatch(compose)
	_, caddy, found := strings.Cut(compose, "\n  caddy:\n")
	if proxy == nil || !found || !strings.Contains(caddy, "ipv4_address: "+proxy[1]+"\n") {
		t.Errorf("the trusted proxy %v is not Caddy's address", proxy)
	}

	// Caddy hands out its authority's certificate with a fixed answer that names
	// this one file (ADR-136 §1). The private key lies beside it, so nothing may
	// serve files from disk. test/e2e tries it with the real Caddy.
	route := `handle /install/ca.crt { header Content-Type application/x-pem-file respond "{file./data/caddy/pki/authorities/local/root.crt}" }`
	if !strings.Contains(strings.Join(strings.Fields(compose), " "), route) {
		t.Error("Caddy does not answer /install/ca.crt with the root certificate alone")
	}
	// With this option Caddy makes an authority even when nothing uses it, and
	// a server with a certificate from elsewhere would hand it out.
	if strings.Contains(compose, "skip_install_trust") {
		t.Error("the Caddyfile has skip_install_trust, which creates an authority that is not used")
	}
	// Nothing else reads a file into an answer or a header.
	if n := strings.Count(compose, "{file."); n != 1 {
		t.Errorf("the Compose file has %d {file.} placeholders, want the one of /install/ca.crt", n)
	}
	for _, directive := range []string{"file_server", "root *", "try_files", "templates"} {
		if strings.Contains(compose, directive) {
			t.Errorf("the Caddyfile has %q, which can read other files of the authority's folder", directive)
		}
	}
}
