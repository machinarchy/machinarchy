package server

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// Addresses in the network of docker-compose.yml: programs on this computer
	// reach the server through the first one.
	gateway       = "172.31.250.1"
	containerPort = "8080"
	metricsPort   = "9090"
	tlsCert       = "tls_certificate"
	tlsKey        = "tls_key" // #nosec G101 -- a name, not a secret
	databaseCA    = "database_ca"
)

type override struct {
	Services struct {
		Server *overrideService `yaml:"machinarchy,omitempty"`
		Proxy  *overrideService `yaml:"caddy,omitempty"`
	} `yaml:"services"`
	Secrets map[string]secretSource `yaml:"secrets,omitempty"`
}

type overrideService struct {
	Environment map[string]string `yaml:"environment,omitempty"`
	Ports       []string          `yaml:"ports,omitempty"`
	Secrets     []mountedSecret   `yaml:"secrets,omitempty"`
	Profiles    []string          `yaml:"profiles,omitempty,flow"`
}

type mountedSecret struct {
	Source string `yaml:"source"`
	Target string `yaml:"target"`
	UID    string `yaml:"uid"`
	GID    string `yaml:"gid"`
	Mode   mode   `yaml:"mode"`
}

// mode is written in octal, as people write and read it.
type mode int

func (m mode) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprintf("0%o", int(m))}, nil
}

type secretSource struct {
	Environment string `yaml:"environment"`
}

func mounted(id, user string) mountedSecret {
	return mountedSecret{Source: id, Target: id, UID: user, GID: user, Mode: 0o400}
}

// override renders what differs from docker-compose.yml, or "" when nothing
// does. Compose adds the file by itself.
func (p plan) override() (string, error) {
	server := overrideService{Environment: map[string]string{}}
	var proxy overrideService
	switch {
	case p.site.local():
		// One line in .env changes the port.
		server.Environment[prefix+"CORS_ALLOWED_ORIGINS"] = "http://" + loopback + ":${" + keyPort + "},http://localhost:${" + keyPort + "}"
		// With a proxy, the session cookie would need HTTPS.
		server.Environment[prefix+"TRUSTED_PROXIES"] = ""
		server.Ports = append(server.Ports, loopback+":${"+keyPort+"}:"+containerPort)
	case p.site.https == httpsProxy:
		trusted, listen := gateway, loopback+":"
		if p.site.proxyAddress != "" {
			trusted, listen = p.site.proxyAddress, ""
		}
		server.Environment[prefix+"TRUSTED_PROXIES"] = trusted
		server.Ports = append(server.Ports, listen+strconv.Itoa(p.site.proxyPort)+":"+containerPort)
	}
	if p.site.local() || p.site.https == httpsProxy {
		proxy.Profiles = []string{"not-used"} // nothing turns it on
	}
	if p.metricsPort != 0 {
		server.Ports = append(server.Ports, loopback+":"+strconv.Itoa(p.metricsPort)+":"+metricsPort)
	}
	if p.agentPort != 0 {
		listen := ""
		if p.site.local() {
			listen = loopback + ":"
		}
		port := strconv.Itoa(p.agentPort)
		server.Ports = append(server.Ports, listen+port+":"+port)
		// Without either, hosts would be told the port of the web page. It
		// stands here so that a new address in .env counts for agents too.
		if p.settings[setAgentURL] == "" && p.settings[setPublicURL] == "" {
			server.Environment[setAgentURL] = "https://${" + keyAddress + "}:" + port
		}
	}

	sources := map[string]secretSource{}
	for _, id := range sortedKeys(p.secrets) {
		sources[id] = secretSource{Environment: secretKey(id)}
		if id == tlsCert || id == tlsKey {
			proxy.Secrets = append(proxy.Secrets, mounted(id, "0"))

			continue
		}
		server.Secrets = append(server.Secrets, mounted(id, "65532"))
		if id != databaseCA { // the URL names that one
			server.Environment[prefix+strings.ToUpper(id)+"_FILE"] = inContainer(id)
		}
	}

	doc := override{Secrets: sources}
	if len(server.Environment)+len(server.Ports)+len(server.Secrets) > 0 {
		doc.Services.Server = &server
	}
	if len(proxy.Profiles)+len(proxy.Secrets) > 0 {
		doc.Services.Proxy = &proxy
	}
	if doc.Services.Server == nil && doc.Services.Proxy == nil {
		return "", nil
	}
	text, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}

	return "# What differs from docker-compose.yml. Compose adds this file by itself.\n" + string(text), nil
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
