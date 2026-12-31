package agentinstall_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
)

const script = `#!/usr/bin/env bash
readonly SERVER_BASE="@SERVER_BASE@"
readonly SERVER_SUMS="@SERVER_SUMS@"
readonly SERVER_AGENT_URL="@SERVER_AGENT_URL@"
readonly SERVER_KEYS="@SERVER_KEYS@"
main "$@"
`

func key(b byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(b), ed25519.PublicKeySize)))
}

func release() agentinstall.Release {
	release := agentinstall.Release{Script: []byte(script)}
	for _, arch := range []string{"amd64", "arm64"} {
		data := []byte("packed " + arch)
		release.Archives = append(release.Archives, agentinstall.Archive{Name: "machinarchy-agent_v0.16.0_linux_" + arch + ".tar.gz",
			SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data})
	}
	return release
}

func config() agentinstall.Config {
	return agentinstall.Config{PublicURL: "https://ops.example.com",
		AgentURL: func(string) string { return "https://ops.example.com:9443" }, Keys: func() []string { return []string{key('a')} }}
}

func request(host string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/install/agent.sh", nil)
	r.Host = host
	return r
}

func TestTheScriptKnowsItsServer(t *testing.T) {
	c := config()
	c.Keys = func() []string { return []string{key('a'), key('b')} }
	installer, err := agentinstall.New(release(), c)
	if err != nil {
		t.Fatal(err)
	}
	offer, ok := installer.Offer(request("ops.example.com"))
	if !ok {
		t.Fatal("nothing offered")
	}
	sums := ""
	for _, archive := range release().Archives {
		sums += "\n" + archive.SHA256 + "  " + archive.Name
	}
	want := strings.NewReplacer("@SERVER_BASE@", "https://ops.example.com", "@SERVER_SUMS@", strings.TrimPrefix(sums, "\n"),
		"@SERVER_AGENT_URL@", "https://ops.example.com:9443", "@SERVER_KEYS@", key('a')+","+key('b')).Replace(script)
	if string(offer.Script) != want {
		t.Errorf("script:\n%s\nwant:\n%s", offer.Script, want)
	}
	if offer.URL != "https://ops.example.com/install/agent.sh" || offer.SHA256 != fmt.Sprintf("%x", sha256.Sum256(offer.Script)) {
		t.Errorf("offer %s %s", offer.URL, offer.SHA256)
	}
	// ADR-137 §1: the same bytes for every host, or the checksum of §2 is wrong.
	again, _ := installer.Offer(request("ops.example.com"))
	if string(again.Script) != string(offer.Script) {
		t.Error("the script changes from one request to the next")
	}
}

// The web address is one that the operator configured. In production a caller
// cannot put another one into the script by asking under another name.
func TestTheWebAddressIsAConfiguredOne(t *testing.T) {
	for name, tc := range map[string]struct {
		public     string
		origins    []string
		anyHost    bool
		host, want string
	}{
		"the public URL":           {public: "https://a.example.com", host: "a.example.com", want: "https://a.example.com"},
		"an origin asked for":      {public: "https://a.example.com", origins: []string{"https://b.example.com"}, host: "b.example.com", want: "https://b.example.com"},
		"with its port":            {public: "https://a.example.com", origins: []string{"http://10.0.0.5:8080"}, host: "10.0.0.5:8080", want: "http://10.0.0.5:8080"},
		"default port":             {origins: []string{"https://b.example.com"}, host: "b.example.com:443", want: "https://b.example.com"},
		"case":                     {origins: []string{"https://b.example.com"}, host: "B.example.com", want: "https://b.example.com"},
		"another name":             {public: "https://a.example.com", origins: []string{"https://b.example.com"}, host: "evil.example.net", want: "https://a.example.com"},
		"only another site":        {origins: []string{"https://portal.partner.example"}, host: "ops.example.com"},
		"a path":                   {public: "https://a.example.com/ops/", host: "a.example.com", want: "https://a.example.com/ops"},
		"an unusable one":          {public: `https://a.example.com/"$(id)`, origins: []string{"https://b.example.com"}, host: "a.example.com"},
		"development":              {origins: []string{"http://localhost:5173"}, anyHost: true, host: "192.168.1.7:8080", want: "http://192.168.1.7:8080"},
		"development, a bad name":  {origins: []string{"http://localhost:5173"}, anyHost: true, host: `x";id;"`},
		"development, IPv6":        {anyHost: true, host: "[::1]:8080", want: "http://[::1]:8080"},
		"nothing usable":           {public: "ftp://a.example.com", host: "a.example.com"},
		"development, nothing fit": {anyHost: true, host: "`id`"},
	} {
		t.Run(name, func(t *testing.T) {
			c := config()
			c.PublicURL, c.Origins, c.AnyHost = tc.public, tc.origins, tc.anyHost
			installer, err := agentinstall.New(release(), c)
			if err != nil {
				t.Fatal(err)
			}
			r := request("x")
			r.Host = tc.host
			offer, ok := installer.Offer(r)
			if ok != (tc.want != "") || ok && offer.URL != tc.want+"/install/agent.sh" {
				t.Errorf("offer %q, %v, want %q", offer.URL, ok, tc.want)
			}
			if ok && !strings.Contains(string(offer.Script), "\nreadonly SERVER_BASE=\""+tc.want+"\"\n") {
				t.Errorf("the script has another address:\n%s", offer.Script)
			}
		})
	}
}

// Nothing that is filled in can end the string it stands in.
func TestValuesThatCouldEndAStringAreNeverFilledIn(t *testing.T) {
	for _, bad := range []string{"", `"`, "$(id)", "`id`", `\`, "a b", "a\nb", "https://x\";id;\"", "https://x/$HOME", "https://user:pw@x", "https://x?y", "https://x#y",
		"https://x\n", "file:///etc/passwd"} {
		c := config()
		c.AgentURL = func(string) string { return bad }
		installer, err := agentinstall.New(release(), c)
		if err != nil {
			t.Fatal(err)
		}
		if offer, ok := installer.Offer(request("ops.example.com")); ok {
			t.Errorf("agent address %q was filled in:\n%s", bad, offer.Script)
		}
		for name, keys := range map[string][]string{"alone": {bad}, "second": {key('a'), bad}, "after a key": {key('a') + bad + "x"}} {
			c := config()
			c.Keys = func() []string { return keys }
			installer, err := agentinstall.New(release(), c)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := installer.Offer(request("ops.example.com")); ok {
				t.Errorf("key %s %q was filled in", name, bad)
			}
		}
	}
	c := config()
	c.Keys = func() []string { return nil }
	installer, err := agentinstall.New(release(), c)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := installer.Offer(request("ops.example.com")); ok {
		t.Error("a script without a key was offered")
	}
}

func TestAReleaseThatDoesNotFitIsRefused(t *testing.T) {
	for name, change := range map[string]func(*agentinstall.Release){
		"a placeholder is missing":   func(r *agentinstall.Release) { r.Script = []byte(strings.Replace(script, "@SERVER_KEYS@", "", 1)) },
		"a placeholder stands twice": func(r *agentinstall.Release) { r.Script = append(r.Script, "# @SERVER_BASE@\n"...) },
		"a placeholder elsewhere": func(r *agentinstall.Release) {
			r.Script = []byte(strings.Replace(script, `readonly SERVER_KEYS="@SERVER_KEYS@"`, `echo @SERVER_KEYS@`, 1))
		},
		"a bad name":  func(r *agentinstall.Release) { r.Archives[0].Name = `x".tar.gz` },
		"a bad sum":   func(r *agentinstall.Release) { r.Archives[0].SHA256 = `$(id)` },
		"no archives": func(r *agentinstall.Release) { r.Archives = nil },
	} {
		r := release()
		change(&r)
		if _, err := agentinstall.New(r, config()); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
