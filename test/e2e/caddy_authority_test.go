package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// An address of the documentation range: Caddy makes its own authority for it,
// and nothing is sent there, because every request is dialled to the container.
const caddyAddress = "192.0.2.10"

const caddyRoot = "/data/caddy/pki/authorities/local/root.crt"

// ADR-136 §1, with the Caddy and the Caddyfile of the production Compose file:
// a connection does not bring the authority's certificate, Caddy hands it out
// at /install/ca.crt, and no path gives out another file of its folder.
func TestProductionCaddyHandsOutItsAuthority(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	if os.Getenv("MACHINARCHY_E2E_CADDY") != "1" {
		t.Skip("set MACHINARCHY_E2E_CADDY=1 to run the Caddy containers")
	}
	image, caddyfile := productionCaddy(t)
	network := "machinarchy-e2e-caddy-" + strings.ToLower(randomText(t, 6))
	docker(t, "network", "create", network)
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", network).Run() })
	// The server behind Caddy.
	startContainer(t, nil, "--network", network, "--network-alias", "machinarchy",
		image, "caddy", "respond", "--listen", ":8080", "the server")

	t.Run("own authority", func(t *testing.T) {
		name, address := startCaddy(t, image, network, "", map[string]string{"/etc/caddy/Caddyfile": caddyfile})
		client := caddyClient(address)
		status, answer, chain := get(t, client, "/install/ca.crt")

		file := []byte(docker(t, "exec", name, "cat", caddyRoot))
		block, _ := pem.Decode(file)
		if block == nil {
			t.Fatal("the root certificate is no PEM file")
		}
		root, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}

		// The server's certificate and the intermediate one, but not the root.
		if len(chain) != 2 {
			t.Fatalf("the connection brings %d certificates, want 2", len(chain))
		}
		intermediates := x509.NewCertPool()
		intermediates.AddCert(chain[1])
		for _, certificate := range chain {
			if certificate.Equal(root) || certificate.Subject.String() == root.Subject.String() {
				t.Fatal("the connection brings the root certificate")
			}
		}
		roots := x509.NewCertPool()
		roots.AddCert(root)
		if _, err := chain[0].Verify(x509.VerifyOptions{DNSName: caddyAddress, Roots: roots, Intermediates: intermediates}); err != nil {
			t.Errorf("the server's certificate does not lead to the root: %v", err)
		}

		// The answer is the file, without the newline at its end.
		if status != http.StatusOK || !bytes.Equal(bytes.TrimSpace(answer), bytes.TrimSpace(file)) {
			t.Errorf("answer %d:\n%s\nwant the file:\n%s", status, answer, file)
		}
		answered, rest := pem.Decode(answer)
		if answered == nil || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(answered.Bytes, root.Raw) {
			t.Error("the answer is not exactly the root certificate")
		}

		// Whatever the path, the answer is that one certificate or comes from
		// the server. The private key lies beside the file.
		for _, path := range []string{
			"/install/root.key", "/install/intermediate.key", "/install/intermediate.crt", "/root.key",
			"/install/", "/install/ca.crt/", "/install/ca.crt/root.key", "/install/ca.crt/..",
			"/install/ca.crt/../root.key", "/install/../data/caddy/pki/authorities/local/root.key",
			"/install/%2e%2e/root.key", "/install/ca.crt%2f..%2froot.key", "/install/ca%2ecrt",
			"/install/ca.crt?file=root.key", "//install//ca.crt", "/INSTALL/CA.CRT",
		} {
			status, body, _ := get(t, client, path)
			if bytes.Contains(body, []byte("PRIVATE KEY")) {
				t.Fatalf("%s gives out a private key", path)
			}
			fromServer := string(body) == "the server"
			certificate := bytes.Equal(body, answer)
			redirect := status >= 300 && status < 400
			if !fromServer && !certificate && !redirect {
				t.Errorf("%s: %d with %q", path, status, body)
			}
		}
		if _, body, _ := get(t, client, "/api/v1/hosts"); string(body) != "the server" {
			t.Errorf("another path does not reach the server: %q", body)
		}
	})

	t.Run("certificate from elsewhere", func(t *testing.T) {
		certificate, key := ownCertificate(t)
		_, address := startCaddy(t, image, network, "tls /etc/caddy/own.crt /etc/caddy/own.key", map[string]string{
			"/etc/caddy/Caddyfile": caddyfile, "/etc/caddy/own.crt": certificate, "/etc/caddy/own.key": key,
		})
		status, body, _ := get(t, caddyClient(address), "/install/ca.crt")
		if status != http.StatusOK || len(body) != 0 {
			t.Errorf("answer %d with %q, want an empty one", status, body)
		}
	})
}

// productionCaddy reads the image and the Caddyfile from the Compose file.
func productionCaddy(t *testing.T) (image, caddyfile string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "deployments", "production", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var compose struct {
		Services map[string]struct{ Image string }
		Configs  map[string]struct{ Content string }
	}
	if err := yaml.Unmarshal(content, &compose); err != nil {
		t.Fatal(err)
	}
	image, caddyfile = compose.Services["caddy"].Image, compose.Configs["caddyfile"].Content
	if image == "" || caddyfile == "" {
		t.Fatal("the Compose file has no Caddy image or no Caddyfile")
	}
	return image, strings.ReplaceAll(caddyfile, "$$", "$")
}

// startContainer creates a container, copies the files into it and starts it.
func startContainer(t *testing.T, files map[string]string, args ...string) string {
	t.Helper()
	name := "machinarchy-e2e-caddy-" + strings.ToLower(randomText(t, 6))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }) // #nosec G204 -- the name above
	docker(t, append([]string{"create", "--name", name}, args...)...)
	for target, content := range files {
		source := filepath.Join(t.TempDir(), filepath.Base(target))
		// Readable by the container's root, which has no right to read past modes.
		if err := os.WriteFile(source, []byte(content), 0o644); err != nil { // #nosec G306 -- made for this test
			t.Fatal(err)
		}
		docker(t, "cp", source, name+":"+target)
	}
	docker(t, "start", name)
	return name
}

// startCaddy starts Caddy as the Compose file does, and returns its container
// name and the local address of its HTTPS port.
func startCaddy(t *testing.T, image, network, tlsLine string, files map[string]string) (name, address string) {
	t.Helper()
	name = startContainer(t, files, "--network", network, "-e", "ADDRESS="+caddyAddress, "-e", "TLS="+tlsLine,
		"--cap-drop", "ALL", "--cap-add", "NET_BIND_SERVICE", "--security-opt", "no-new-privileges:true",
		"-p", "127.0.0.1::443", image)
	address, _, _ = strings.Cut(docker(t, "port", name, "443/tcp"), "\n")
	client := caddyClient(address)
	deadline := time.Now().Add(60 * time.Second)
	for {
		response, err := client.Get("https://" + caddyAddress + "/")
		if err == nil {
			body, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if err == nil && string(body) == "the server" {
				return name, address
			}
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command("docker", "logs", name).CombinedOutput() // #nosec G204 -- the name above
			t.Fatalf("Caddy did not answer: %v\n%s", err, logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// caddyClient asks for caddyAddress, so it sends no server name, and reaches
// the container instead. It checks nothing: the test reads the chain itself.
func caddyClient(address string) *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, address)
			},
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // #nosec G402 -- the certificates are what is tested
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// get sends the path as it is written, dots and escapes included.
func get(t *testing.T, client *http.Client, path string) (int, []byte, []*x509.Certificate) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, "https://"+caddyAddress+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.URL.Opaque, request.URL.RawQuery, _ = strings.Cut(path, "?")
	if strings.HasPrefix(path, "//") {
		request.URL.Opaque = "//" + caddyAddress + request.URL.Opaque
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range response.Header {
		if strings.Contains(strings.Join(values, "\n"), "PRIVATE KEY") {
			t.Fatalf("%s: the header %s gives out a private key", path, name)
		}
	}
	return response.StatusCode, body, response.TLS.PeerCertificates
}

// ownCertificate is a certificate for caddyAddress that Caddy did not make.
func ownCertificate(t *testing.T) (certificate, key string) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "own"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP(caddyAddress)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}))
}
