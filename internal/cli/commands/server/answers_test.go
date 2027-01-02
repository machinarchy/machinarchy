package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/deployments/production"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func save(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name) // #nosec G304 -- a file of the test
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// certificate writes a self-signed pair for a name or address.
func certificate(t *testing.T, host, certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{host},
	}
	if ip := net.ParseIP(host); ip != nil {
		template.DNSNames, template.IPAddresses = nil, []net.IP{ip}
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	save(t, certFile, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})))
	save(t, keyFile, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
}

// serverFiles returns the files of a server that was written and not started.
func serverFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		files[entry.Name()] = load(t, filepath.Join(dir, entry.Name()))
	}

	return files
}

func sameFiles(t *testing.T, got, want map[string]string) {
	t.Helper()
	for _, name := range sortedKeys(want) {
		if got[name] != want[name] {
			t.Errorf("%s =\n%s\nwant\n%s", name, got[name], want[name])
		}
	}
	if g, w := strings.Join(sortedKeys(got), " "), strings.Join(sortedKeys(want), " "); g != w {
		t.Errorf("files = %s, want %s", g, w)
	}
}

// The list must follow the server, or --file would refuse a real setting, or
// accept one that does nothing.
func TestKnownSettings(t *testing.T) {
	const root = "../../../../"
	names := map[string]bool{}
	quoted := regexp.MustCompile(`"(MACHINARCHY_[A-Z0-9_]*[A-Z0-9])"`)
	sources, err := filepath.Glob(root + "internal/platform/bootconfig/*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	for _, path := range sources {
		if !strings.HasSuffix(path, "_test.go") {
			for _, match := range quoted.FindAllStringSubmatch(load(t, path), -1) {
				names[match[1]] = true
			}
		}
	}
	// Names that the server only refuses or keeps for old installations.
	old := regexp.MustCompile(`_OPERATOR_TOKEN$|_AGENT_GATEWAY_NATS_|_NATS_ACCOUNT|_AGENT_JWT_TTL$|_BROKER_NATS_ACCOUNT`)
	for name := range names {
		if old.MatchString(name) {
			if isKnown(name) {
				t.Errorf("%s is an old name and must be refused", name)
			}
			delete(names, name)
		}
	}
	for _, match := range regexp.MustCompile(`(?m)^(?:# ?)?((?:MACHINARCHY|OTEL)_[A-Z0-9_]+)=`).FindAllStringSubmatch(load(t, root+".env.example"), -1) {
		names[match[1]] = true
	}
	if len(names) < 90 {
		t.Fatalf("found only %d settings", len(names))
	}
	for name := range names {
		if !isKnown(name) {
			t.Errorf("%s is a setting of the server and --file refuses it", name)
		}
	}
	// secretSetting and similar helpers add _FILE to a name.
	for _, short := range strings.Fields(knownSettings) {
		if name := prefix + short; !names[name] && !names[strings.TrimSuffix(name, "_FILE")] {
			t.Errorf("%s is not a setting of the server", name)
		}
	}
}

// The questions show what server.env says.
func TestAdvancedKnowsTheFiles(t *testing.T) {
	settings, err := production.Files.ReadFile(settingsFile)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	readEnv(settings, values)
	for name, want := range map[string]string{
		"SSH_ALLOWED_CIDRS": usualNetworks, "SSH_ALLOWED_PORTS": usualPorts, "EXECUTION_ALLOWED_PROGRAMS": usualPrograms, "EXECUTION_ENABLED": "true",
	} {
		if values[prefix+name] != want {
			t.Errorf("%s = %q, the questions say %q", name, values[prefix+name], want)
		}
	}
	compose, err := production.Files.ReadFile(composeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "subnet: "+strings.TrimSuffix(gateway, "1")+"0/29") || !strings.Contains(string(compose), `METRICS_LISTEN_ADDR: ":`+metricsPort+`"`) {
		t.Error("the network or the metrics port of the compose file changed")
	}
}

func TestQuoteEnv(t *testing.T) {
	for value, want := range map[string]string{
		"":                    "",
		"10.0.0.0/8,df -h":    "10.0.0.0/8,df -h",
		"a#b":                 "'a#b'",
		"$HOME ${X}":          "'$HOME ${X}'",
		" space ":             "' space '",
		`it's`:                `"it's"`,
		`a\"$b'`:              `"a\\\"\$b'"`,
		"one\ntwo\r\n\tthree": `"one\ntwo\r\n\tthree"`,
	} {
		got := quoteEnv(value)
		if got != want {
			t.Errorf("quoteEnv(%q) = %s, want %s", value, got, want)
		}
		if back := unquoteEnv(got); back != value || strings.Contains(got, "\n") {
			t.Errorf("%q came back as %q", value, back)
		}
	}
}

// With every group skipped, --advanced is the easy way.
func TestAdvancedWithoutChangesIsEasy(t *testing.T) {
	for address, answer := range map[string]string{"localhost": "\n", "192.168.1.20": "2\n\n"} {
		t.Run(address, func(t *testing.T) {
			easy := newLab(t)
			if got := easy.init("--address", address, "--no-start"); got.code != 0 {
				t.Fatalf("easy = %+v", got)
			}
			want := serverFiles(t, defaultDir)

			l := newLab(t)
			l.tty, l.stdin = true, answer+strings.Repeat("\n", 11)
			got := l.init("--advanced", "--no-start")
			if got.code != 0 {
				t.Fatalf("advanced = %+v", got)
			}
			sameFiles(t, serverFiles(t, defaultDir), want)
		})
	}
}

// Every group changed: the answers reach the files, and the saved answers give
// the same files again.
func TestAdvancedAnswers(t *testing.T) {
	l := newLab(t)
	certificate(t, "machinarchy.example.com", "web.pem", "web.key")
	save(t, "db.txt", "postgres://m:p%24s@db.example.com/machinarchy?sslmode=verify-full\n")
	save(t, "ca.pem", "the authority\n")
	save(t, "mail.txt", "it's $ecret\n")
	save(t, "owner.txt", "correct horse battery\n")
	l.tty = true
	l.stdin = strings.Join([]string{
		"2", "machinarchy.example.com",
		"y", "4", "missing.pem", "web.key", // refused, so the group is asked again
		"y", "4", "web.pem", "web.key",
		"y", "Root", "me@example.com", "y", "owner.txt",
		"y", "10.1.0.0/16", "10.1.2.0/24", "22,2222",
		"y", "back", "y", "y", "uptime,systemctl is-active {unit}",
		"y", "5", "reboot", "30m", "y",
		"y", "2", "db.txt", "y", "ca.pem",
		"y", "y", "9444", // no word about a certificate
		"y", "mail.example.com", "tls", "", "robot", "mail.txt", "robot@example.com", "",
		"y", "warn", "9100", "0",
		"n",
		"y", // save the answers
	}, "\n") + "\n"
	got := l.init("--advanced", "--no-start")
	if got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	if !strings.Contains(got.stderr, "missing.pem does not exist") {
		t.Errorf("stderr = %s", got.stderr)
	}
	files := serverFiles(t, defaultDir)
	for name, wanted := range map[string][]string{
		settingsFile: {
			"\nMACHINARCHY_SSH_ALLOWED_CIDRS=10.1.0.0/16\n", "\nMACHINARCHY_SSH_ALLOWED_PORTS=22,2222\n", "\nMACHINARCHY_SSH_DENIED_CIDRS=10.1.2.0/24\n",
			"\nMACHINARCHY_EXECUTION_ALLOWED_PROGRAMS=uptime,systemctl is-active {unit}\n", "\nMACHINARCHY_RUN_APPROVAL_MIN_TARGETS=5\n", "\nMACHINARCHY_RUN_REQUESTS_ENABLED=true\n",
			"\nMACHINARCHY_DATABASE_ENGINE=postgres\n", "\nMACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=:9444\n", "\nMACHINARCHY_AGENT_GATEWAY_ENABLED=true\n", "\nMACHINARCHY_SMTP_TLS=tls\n",
			"\nMACHINARCHY_PUBLIC_URL=https://machinarchy.example.com\n", "\nMACHINARCHY_LOG_LEVEL=warn\n", "\nMACHINARCHY_RUN_OUTPUT_RETENTION=0\n",
		},
		overrideFile: {
			"- 127.0.0.1:9100:9090\n", "- 9444:9444\n", "MACHINARCHY_DATABASE_URL_FILE: /run/secrets/database_url\n",
			"MACHINARCHY_SMTP_PASSWORD_FILE: /run/secrets/smtp_password\n", "environment: INSTALL_TLS_KEY\n", " mode: 0400\n",
		},
		secretsFile: {
			"\nINSTALL_TLS=tls /run/secrets/tls_certificate /run/secrets/tls_key\n", "\nINSTALL_SMTP_PASSWORD=\"it's \\$ecret\"\n",
			"\nINSTALL_DATABASE_URL='postgres://m:p$s@db.example.com/machinarchy?sslmode=verify-full&sslrootcert=%2Frun%2Fsecrets%2Fdatabase_ca'\n",
			"\nINSTALL_DATABASE_CA=the authority\n",
		},
		ownerFile: {"\nINSTALL_OWNER_PASSWORD=correct horse battery\nINSTALL_OWNER_USERNAME=root\nINSTALL_OWNER_EMAIL=me@example.com\nINSTALL_OWNER_CHOSEN=yes\n"},
	} {
		for _, want := range wanted {
			if !strings.Contains(files[name], want) {
				t.Errorf("%s lacks %q:\n%s", name, want, files[name])
			}
		}
	}
	// Only .env and first-start.env hold secrets.
	for name, content := range files {
		for _, secret := range []string{"m:p", "ecret\"", "horse", "PRIVATE KEY"} {
			if strings.Contains(content, secret) && name != secretsFile && name != ownerFile {
				t.Errorf("%s holds the secret %q", name, secret)
			}
		}
	}
	if strings.Contains(files[ownerFile]+files[secretsFile], "MACHINARCHY_") {
		t.Error("the secrets have names that the shell could replace")
	}

	// The same answers again, from a file and in another place.
	other := newLab(t)
	saved := filepath.Join(l.work, defaultDir, answersFile)
	if again := other.init("--file", saved, "--no-start"); again.code != 0 {
		t.Fatalf("--file = %+v", again)
	}
	delete(files, answersFile)
	sameFiles(t, serverFiles(t, defaultDir), files)
}

// A typed secret is nowhere but in .env, and server.yaml asks for it.
func TestTypedSecretIsNotSaved(t *testing.T) {
	l := newLab(t)
	a := answers{Address: "localhost", base: l.work}
	a.setTyped(setDatabaseURL+"_FILE", "postgres://m:typed@db.example.com/m")
	a.set(setDatabaseEngine, "postgres", "")
	p, err := build("1.2.3", a)
	if err != nil || !strings.Contains(p.secrets["database_url"], "typed") {
		t.Fatalf("build = %v %v", p.secrets, err)
	}
	text, err := a.text()
	if err != nil || strings.Contains(text, "typed@") || !strings.Contains(text, "MACHINARCHY_DATABASE_URL_FILE: \"\"\n") {
		t.Fatalf("server.yaml = %s (%v)", text, err)
	}
	save(t, "server.yaml", text)
	if got := l.init("--file", "server.yaml"); got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "MACHINARCHY_DATABASE_URL_FILE has no path") {
		t.Errorf("init = %+v", got)
	}
}

func TestAdvancedNeedsATerminal(t *testing.T) {
	l := newLab(t)
	if got := l.init("--advanced", "--address", "localhost"); got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "--file") {
		t.Errorf("init = %+v", got)
	}
}

// Wrong answers are refused before docker starts anything, with the name of
// what is wrong and without a secret.
func TestFileRefuses(t *testing.T) {
	const db = "address: localhost\nsettings:\n  MACHINARCHY_DATABASE_ENGINE: postgres\n  MACHINARCHY_DATABASE_URL_FILE: secret.txt\n"
	for name, tc := range map[string]struct {
		text   string
		secret string
		want   string
	}{
		"empty":             {"", "", "it is empty"},
		"no address":        {"port: 8080\n", "", "address is missing"},
		"unknown answer":    {"address: localhost\ncolour: x\n", "", "line 2: field colour not found"},
		"two documents":     {"address: localhost\n---\naddress: other\n", "", "more than one document"},
		"unknown setting":   {"address: localhost\nsettings: {MACHINARCHY_LOG_LEVL: warn}\n", "", `"MACHINARCHY_LOG_LEVL" is not a setting`},
		"old setting":       {"address: localhost\nsettings: {MACHINARCHY_OPERATOR_TOKEN: x}\n", "", "is not a setting"},
		"secret":            {"address: localhost\nsettings: {MACHINARCHY_SMTP_PASSWORD: hunter22}\n", "", "give the path as MACHINARCHY_SMTP_PASSWORD_FILE"},
		"decided":           {"address: localhost\nsettings: {MACHINARCHY_TRUSTED_PROXIES: 0.0.0.0/0}\n", "", "cannot be set here"},
		"line break":        {"address: localhost\nsettings: {MACHINARCHY_LOG_LEVEL: \"warn\\nX=1\"}\n", "", "line break"},
		"no file":           {"address: localhost\nsettings: {MACHINARCHY_SMTP_PASSWORD_FILE: nothing.txt}\n", "", "nothing.txt does not exist"},
		"folder":            {"address: localhost\nsettings: {MACHINARCHY_SMTP_PASSWORD_FILE: .}\n", "", "is not a file"},
		"empty secret":      {"address: localhost\nsettings: {MACHINARCHY_SMTP_PASSWORD_FILE: secret.txt}\n", "\n", "is empty"},
		"large secret":      {"address: localhost\nsettings: {MACHINARCHY_SMTP_PASSWORD_FILE: secret.txt}\n", strings.Repeat("x", 70000), "larger than 64 KiB"},
		"wrong https":       {"address: a.example.com\nhttps: none\n", "", "https must be"},
		"https here":        {"address: localhost\nhttps: own\n", "", "https is only for"},
		"public address":    {"address: 10.0.0.5\nhttps: public\n", "", "not possible for 10.0.0.5"},
		"port for others":   {"address: a.example.com\nport: 8080\n", "", "port is only for"},
		"wrong port":        {"address: localhost\nport: 70000\n", "", "port must be"},
		"no certificate":    {"address: a.example.com\nhttps: certificate\n", "", "needs certificateFile"},
		"another name":      {"address: a.example.com\nhttps: certificate\ncertificateFile: b.pem\ncertificateKeyFile: b.key\n", "", "not for a.example.com"},
		"another key":       {"address: b.example.com\nhttps: certificate\ncertificateFile: b.pem\ncertificateKeyFile: c.key\n", "", "does not match"},
		"key in the file":   {"address: b.example.com\nhttps: certificate\ncertificateFile: b.key\ncertificateKeyFile: b.key\n", "", "certificates only"},
		"no proxy":          {"address: a.example.com\nproxyPort: 9000\n", "", "only for https: proxy"},
		"wrong proxy":       {"address: a.example.com\nhttps: proxy\nproxyAddress: 0.0.0.0\n", "", "proxyAddress must be"},
		"same port":         {"address: localhost\nmetricsPort: 8080\n", "", "port 8080 is chosen for two"},
		"agent address":     {"address: localhost\nsettings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: true, MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR: \"10.0.0.5:9443\"}\n", "", "for example :9443"},
		"port of agents":    {"address: 10.0.0.5\nmetricsPort: 9443\n", "", "MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"},
		"agent port":        {"address: localhost\nsettings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: true, MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR: \":8080\"}\n", "", "itself uses"},
		"mail here":         {"address: localhost\nsettings: {MACHINARCHY_SMTP_HOST: localhost}\n", "", "SMTP_HOST: the server runs in a container"},
		"no engine":         {"address: localhost\nsettings: {MACHINARCHY_DATABASE_URL_FILE: secret.txt}\n", "postgres://m:hunter22@db/m", "MACHINARCHY_DATABASE_ENGINE: postgres"},
		"database here":     {db, "postgres://m:hunter22@127.0.0.1/m", "127.0.0.1 is the container itself"},
		"not a URL":         {db, "postgres://m:hunter22%@db/m", "does not hold a URL"},
		"certificate path":  {db, "postgres://m:hunter22@db/m?sslrootcert=/etc/ca.pem", "databaseCAFile"},
		"CA without a URL":  {"address: localhost\ndatabaseCAFile: secret.txt\n", "x", "databaseCAFile needs"},
		"no such file":      {"-", "", "cannot be used"},
		"not even an array": {"[1, 2]", "", "cannot be used"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			certificate(t, "b.example.com", "b.pem", "b.key")
			certificate(t, "b.example.com", "c.pem", "c.key")
			save(t, "secret.txt", tc.secret)
			if tc.text != "-" {
				save(t, "server.yaml", tc.text)
			}
			got := l.init("--file", "server.yaml")
			if got.code != clierr.ExitUsage || !strings.Contains(got.stderr, tc.want) || strings.Contains(got.stderr, "hunter22") {
				t.Errorf("init = %+v, want %q", got, tc.want)
			}
			if _, err := os.Stat(defaultDir); !errors.Is(err, fs.ErrNotExist) || strings.Contains(strings.Join(l.calls(), "\n"), "--project-name") {
				t.Error("something was written or started")
			}
		})
	}
}

// --file asks nothing and starts; after a wrong value the corrected file goes
// on in the same folder with the same random secrets.
func TestFileGoesOnAfterACorrection(t *testing.T) {
	l := newLab(t)
	l.write("fail-run", "The settings are not valid: MACHINARCHY_LOG_LEVEL must be debug, info, warn or error")
	save(t, "my server.yaml", "address: localhost\nmetricsPort: 9100\nsettings:\n  MACHINARCHY_LOG_LEVEL: loud\n")
	got := l.init("--file", "my server.yaml")
	if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "MACHINARCHY_LOG_LEVEL must be") || !strings.Contains(got.stderr, "machinarchy server init --file 'my server.yaml'\n") ||
		!strings.Contains(got.stderr, "Correct them in my server.yaml") {
		t.Fatalf("first try = %+v", got)
	}
	before := serverFiles(t, defaultDir)
	if !strings.Contains(before[overrideFile], "9100") {
		t.Errorf("override = %s", before[overrideFile])
	}
	l.remove("fail-run")
	l.write("answer-volume", "machinarchy_data\n")
	save(t, "encryption.txt", strings.Repeat("e", 40))
	// Nothing is stored yet, so even the encryption secret may change.
	save(t, "my server.yaml", "address: 192.168.1.20\nsettings:\n  MACHINARCHY_LOG_LEVEL: warn\n  MACHINARCHY_ENCRYPTION_SECRET_FILE: encryption.txt\n")
	got = l.init("--file", "my server.yaml")
	if got.code != 0 || !strings.Contains(got.stdout, "https://192.168.1.20\n") {
		t.Fatalf("second try = %+v", got)
	}
	after := serverFiles(t, defaultDir)
	if strings.Contains(after[overrideFile], "9100") || !strings.Contains(after[settingsFile], "\nMACHINARCHY_LOG_LEVEL=warn\n") ||
		!strings.Contains(after[secretsFile], keySession+"="+strings.Repeat("1", 64)+"\n") || !strings.Contains(after[secretsFile], keyEncryption+"="+strings.Repeat("e", 40)+"\n") {
		t.Errorf("files = %v", after)
	}
	if calls := strings.Join(l.calls(), "\n"); !strings.Contains(calls, laterLocal+"up --detach --wait") {
		t.Errorf("docker was started as\n%s", calls)
	}
}

// Once the server ran, another encryption secret would lose what it stored.
func TestFileKeepsTheEncryptionSecretOfAServerThatRan(t *testing.T) {
	l := newLab(t)
	l.write("fail-up", "unhealthy")
	save(t, "server.yaml", "address: localhost\n")
	if got := l.init("--file", "server.yaml"); got.code != clierr.ExitFailure {
		t.Fatalf("first try = %+v", got)
	}
	before := serverFiles(t, defaultDir)
	save(t, "encryption.txt", strings.Repeat("e", 40))
	save(t, "server.yaml", "address: localhost\nsettings: {MACHINARCHY_ENCRYPTION_SECRET_FILE: encryption.txt}\n")
	got := l.init("--file", "server.yaml")
	if got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "another encryption secret") {
		t.Errorf("second try = %+v", got)
	}
	sameFiles(t, serverFiles(t, defaultDir), before)
}

func TestAdvancedDoesNotReplaceAnEarlierTry(t *testing.T) {
	l := newLab(t)
	if got := l.init("--address", "localhost", "--no-start"); got.code != 0 {
		t.Fatalf("init = %+v", got)
	}
	before := serverFiles(t, defaultDir)
	l.tty = true
	if got := l.init("--advanced"); got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "earlier try") {
		t.Errorf("init = %+v", got)
	}
	sameFiles(t, serverFiles(t, defaultDir), before)
}

// The dry run of --file shows no secret, also not those of a file.
func TestFileDryRun(t *testing.T) {
	l := newLab(t)
	certificate(t, "a.example.com", "a.pem", "a.key")
	save(t, "mail.txt", "hunter22")
	save(t, "server.yaml", "address: a.example.com\nhttps: certificate\ncertificateFile: a.pem\ncertificateKeyFile: a.key\nsettings: {MACHINARCHY_SMTP_PASSWORD_FILE: mail.txt}\n")
	got := l.init("--file", "server.yaml", "--dry-run")
	if got.code != 0 || strings.Contains(got.stdout+got.stderr, "hunter22") || strings.Contains(got.stdout, "BEGIN") ||
		!strings.Contains(got.stdout, "INSTALL_SMTP_PASSWORD=***\n") || !strings.Contains(got.stdout, "INSTALL_TLS_KEY=***\n") {
		t.Errorf("dry run = %+v", got)
	}
	if _, err := os.Stat(defaultDir); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the dry run wrote the folder")
	}
}

// The three shapes of the override file.
func TestOverride(t *testing.T) {
	type service struct {
		Environment map[string]string
		Ports       []string
		Profiles    []string
	}
	for name, tc := range map[string]struct {
		text    string
		ports   string
		proxies any
		caddy   bool
	}{
		"this computer": {"address: localhost\n", "127.0.0.1:${INSTALL_PORT}:8080", "", false},
		"agents here": {"address: localhost\nsettings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: true, MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR: \":9443\"}\n",
			"127.0.0.1:${INSTALL_PORT}:8080 127.0.0.1:9443:9443", "", false},
		"proxy here":      {"address: a.example.com\nhttps: proxy\nproxyPort: 9000\n", "127.0.0.1:9000:8080 9443:9443", "172.31.250.1", false},
		"proxy elsewhere": {"address: a.example.com\nhttps: proxy\nproxyAddress: 10.0.0.9\n", "8080:8080 9443:9443", "10.0.0.9", false},
		"metrics":         {"address: a.example.com\nmetricsPort: 9100\n", "127.0.0.1:9100:9090 9443:9443", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			save(t, "server.yaml", tc.text)
			if got := l.init("--file", "server.yaml", "--no-start"); got.code != 0 {
				t.Fatalf("init = %+v", got)
			}
			var doc struct{ Services map[string]service }
			if err := yaml.Unmarshal([]byte(load(t, filepath.Join(defaultDir, overrideFile))), &doc); err != nil {
				t.Fatal(err)
			}
			server := doc.Services[serverService]
			if got := strings.Join(server.Ports, " "); got != tc.ports {
				t.Errorf("ports = %s, want %s", got, tc.ports)
			}
			proxies, set := server.Environment[prefix+"TRUSTED_PROXIES"]
			if want, wanted := tc.proxies.(string); set != wanted || proxies != want {
				t.Errorf("trusted proxies = %q %v, want %v", proxies, set, tc.proxies)
			}
			if runs := len(doc.Services[proxyService].Profiles) == 0; runs != tc.caddy {
				t.Errorf("Caddy runs = %v", runs)
			}
		})
	}
}

// With the person's own proxy the server itself is asked first.
func TestProxyThatDoesNotKnowTheServerYet(t *testing.T) {
	l := newLab(t)
	login := l.pc.login
	var asked []string
	l.pc.login = func(ctx context.Context, e api.Endpoint, name, password string) (*api.LoginResult, error) {
		asked = append(asked, e.URL)
		if strings.HasPrefix(e.URL, "https://") {
			return nil, clierr.Newf(clierr.ExitUnavailable, "", "bad gateway")
		}

		return login(ctx, e, name, password)
	}
	save(t, "server.yaml", "address: a.example.com\nhttps: proxy\n")
	got := l.init("--file", "server.yaml")
	if got.code != 0 || strings.Join(asked, " ") != "http://127.0.0.1:8080 https://a.example.com" ||
		!strings.Contains(got.stderr, "on to http://127.0.0.1:8080") || !strings.Contains(got.stderr, "does not lead to it from here yet") {
		t.Errorf("init = %+v, asked %v", got, asked)
	}
}

// The person's certificate is trusted by this computer, or else handed out.
func TestOwnCertificate(t *testing.T) {
	for name, trusted := range map[string]bool{"trusted": true, "not trusted": false} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			certificate(t, "10.0.0.5", "a.pem", "a.key")
			login := l.pc.login
			l.pc.login = func(ctx context.Context, e api.Endpoint, name, password string) (*api.LoginResult, error) {
				if !trusted && e.CAFile == "" {
					return nil, clierr.Newf(clierr.ExitUnavailable, "", "unknown authority")
				}

				return login(ctx, e, name, password)
			}
			save(t, "owner.txt", "correct horse battery")
			save(t, "server.yaml", "address: 10.0.0.5\nhttps: certificate\ncertificateFile: a.pem\ncertificateKeyFile: a.key\nsettings: {MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD_FILE: owner.txt}\n")
			got := l.init("--file", "server.yaml")
			if got.code != 0 || strings.Contains(got.stdout, "--ca-file") == trusted || strings.Contains(got.stdout, "ingerprint") || strings.Contains(got.stdout, "Authority") || strings.Contains(got.stdout+got.stderr, "horse") || !strings.Contains(got.stdout, "the password you chose") {
				t.Fatalf("init = %+v", got)
			}
			files := serverFiles(t, defaultDir)
			if !trusted && files[authorityFile] != load(t, "a.pem") || trusted && files[authorityFile] != "" {
				t.Errorf("ca.crt = %q", files[authorityFile])
			}
			if _, found := files[ownerFile]; found {
				t.Error("the owner's password stayed")
			}
		})
	}
}

// agentFiles is what the files of a server say about agents.
func agentFiles(t *testing.T) (settings, override string) {
	t.Helper()
	files := serverFiles(t, defaultDir)
	for _, line := range strings.Split(files[settingsFile], "\n") {
		if strings.HasPrefix(line, prefix+"AGENT_") {
			settings += line + "\n"
		}
	}

	return settings, files[overrideFile]
}

const agentsOn = "MACHINARCHY_AGENT_GATEWAY_ENABLED=true\nMACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=:9443\n"

// Agents are on where other computers reach the server, without a question
// (ADR-135 §2), and off on a laptop.
func TestAgentsWithoutAnAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		text     string
		settings string
		url      string // what the override says, "" for nothing
		says     string // about the port, "" for nothing
	}{
		"own certificate":   {"address: 192.168.1.20\n", agentsOn, "https://${INSTALL_ADDRESS}:9443", "ports 80, 443 and 9443"},
		"public":            {"address: m.example.com\n", agentsOn, "https://${INSTALL_ADDRESS}:9443", "ports 80, 443 and 9443"},
		"proxy here":        {"address: m.example.com\nhttps: proxy\n", agentsOn, "https://${INSTALL_ADDRESS}:9443", "port 9443"},
		"proxy elsewhere":   {"address: m.example.com\nhttps: proxy\nproxyAddress: 10.0.0.9\n", agentsOn, "https://${INSTALL_ADDRESS}:9443", "ports 8080 and 9443"},
		"this computer":     {"address: localhost\n", "", "", ""},
		"on this computer":  {"address: localhost\nsettings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: \"true\"}\n", agentsOn, "https://${INSTALL_ADDRESS}:9443", ""},
		"turned off":        {"address: m.example.com\nsettings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: \"false\"}\n", "MACHINARCHY_AGENT_GATEWAY_ENABLED=false\n", "", ""},
		"another port":      {"address: m.example.com\nsettings: {MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR: \":7443\"}\n", strings.Replace(agentsOn, "9443", "7443", 1), "https://${INSTALL_ADDRESS}:7443", "ports 80, 443 and 7443"},
		"an address of its": {"address: m.example.com\nsettings: {MACHINARCHY_AGENT_GATEWAY_URL: \"https://agents.example.com\"}\n", agentsOn + "MACHINARCHY_AGENT_GATEWAY_URL=https://agents.example.com\n", "", "9443"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			save(t, "server.yaml", tc.text)
			got := l.init("--file", "server.yaml", "--no-start")
			if got.code != 0 {
				t.Fatalf("init = %+v", got)
			}
			settings, override := agentFiles(t)
			if settings != tc.settings {
				t.Errorf("server.env says\n%s\nwant\n%s", settings, tc.settings)
			}
			if want := "MACHINARCHY_AGENT_GATEWAY_URL: " + tc.url + "\n"; tc.url != "" && !strings.Contains(override, want) || tc.url == "" && strings.Contains(override, "AGENT_GATEWAY_URL") {
				t.Errorf("override lacks or has %q:\n%s", want, override)
			}
			if !strings.Contains(got.stderr, tc.says) || tc.says == "" && strings.Contains(got.stderr, "443 ") && strings.Contains(got.stderr, "9443") {
				t.Errorf("stderr lacks or has %q:\n%s", tc.says, got.stderr)
			}
		})
	}
}

// One answer turns agents off, and nothing is asked about certificates.
func TestAdvancedTurnsAgentsOff(t *testing.T) {
	l := newLab(t)
	l.tty = true
	l.stdin = "2\n\n" + strings.Repeat("\n", 6) + "y\nn\n" + strings.Repeat("\n", 4)
	got := l.init("--advanced", "--no-start")
	if got.code != 0 || !strings.Contains(got.stderr, "Agents: on, at port 9443") {
		t.Fatalf("init = %+v", got)
	}
	settings, override := agentFiles(t)
	if settings != "MACHINARCHY_AGENT_GATEWAY_ENABLED=false\n" || override != "" || strings.Contains(got.stderr, "80, 443 and 9443") {
		t.Errorf("agents are not off: %q %q %s", settings, override, got.stderr)
	}
}

// A folder that an older command wrote keeps its version of the server, which
// may not make the certificate of the agent port, so agents stay as they were.
func TestAnEarlierTryKeepsItsAgents(t *testing.T) {
	for name, tc := range map[string]struct {
		version string // of the second try
		off     bool   // in the first one
		text    string // of the second one
		want    string
	}{
		"same version":         {"1.2.3", true, "", agentsOn},
		"older, without":       {"1.3.0", true, "", "MACHINARCHY_AGENT_GATEWAY_ENABLED=false\n"},
		"older, with":          {"1.3.0", false, "", agentsOn},
		"older, and an answer": {"1.3.0", true, "settings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: \"true\"}\n", agentsOn},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			save(t, "server.yaml", "address: 10.0.0.5\n")
			if tc.off {
				save(t, "server.yaml", "address: 10.0.0.5\nsettings: {MACHINARCHY_AGENT_GATEWAY_ENABLED: \"false\"}\n")
			}
			if got := l.init("--file", "server.yaml", "--no-start"); got.code != 0 {
				t.Fatalf("first try = %+v", got)
			}
			l.pc.version = tc.version
			save(t, "server.yaml", "address: 10.0.0.5\n"+tc.text)
			if got := l.init("--file", "server.yaml", "--no-start"); got.code != 0 {
				t.Fatalf("second try = %+v", got)
			}
			if settings, _ := agentFiles(t); settings != tc.want {
				t.Errorf("server.env says\n%s\nwant\n%s", settings, tc.want)
			}
		})
	}
}

// Going on with the files looks at the port for agents too, and an earlier try
// without agents gets none.
func TestGoingOnKnowsThePortForAgents(t *testing.T) {
	for address, code := range map[string]int{"10.0.0.5": clierr.ExitConflict, "localhost": 0} {
		t.Run(address, func(t *testing.T) {
			l := newLab(t)
			if got := l.init("--address", address, "--no-start"); got.code != 0 {
				t.Fatalf("init = %+v", got)
			}
			before := serverFiles(t, defaultDir)
			l.pc.portTaken = func(_ context.Context, p int) bool { return p == 9443 }
			if got := l.init("--no-start"); got.code != code || code != 0 && !strings.Contains(got.stderr, "uses port 9443") {
				t.Errorf("second try = %+v", got)
			}
			sameFiles(t, serverFiles(t, defaultDir), before)
		})
	}
}
