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
	settings, local := read("server.env"), read("this-computer.yml")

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
	for _, match := range regexp.MustCompile(`(?:\$\{|\n    environment: )([A-Z_]+)`).FindAllStringSubmatch(compose+first+local, -1) {
		if name := match[1]; !strings.HasPrefix(name, "INSTALL_") {
			t.Errorf("%s comes from the shell or .env; its name must start with INSTALL_", name)
		} else if name != "INSTALL_OWNER_PASSWORD" && !regexp.MustCompile(`(?m)^(# )?`+name+`=`).MatchString(example) {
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

	// this-computer.yml opens the server on loopback only, without the proxy.
	published := regexp.MustCompile(`(?m)^      - "(.+):8080"$`).FindAllStringSubmatch(local, -1)
	if len(published) != 1 || published[0][1] != "127.0.0.1:${INSTALL_PORT}" {
		t.Errorf("this-computer.yml publishes %v, want only 127.0.0.1", published)
	}
	if !strings.Contains(local, `MACHINARCHY_TRUSTED_PROXIES: ""`) || !strings.Contains(local, "caddy:\n    profiles: [") {
		t.Error("this-computer.yml keeps the proxy")
	}

	// Only Caddy may say who the client is.
	proxy := regexp.MustCompile(`MACHINARCHY_TRUSTED_PROXIES: (\S+)`).FindStringSubmatch(compose)
	_, caddy, found := strings.Cut(compose, "\n  caddy:\n")
	if proxy == nil || !found || !strings.Contains(caddy, "ipv4_address: "+proxy[1]+"\n") {
		t.Errorf("the trusted proxy %v is not Caddy's address", proxy)
	}
}
