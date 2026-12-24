package hosts

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// summary writes a record on one line: name address user tags.
func summary(records []importRecord) string {
	var all []string
	for _, r := range records {
		text := r.Name + " " + r.Address
		if r.User != "" {
			text += " " + r.User + "@"
		}
		for _, tag := range slices.Sorted(maps.Keys(r.Tags)) {
			text += " " + tag + "=" + r.Tags[tag]
		}
		all = append(all, text)
	}

	return strings.Join(all, "\n")
}

func wantSource(t *testing.T, s source, records []string, notes ...string) {
	t.Helper()
	if got, want := summary(s.records), strings.Join(records, "\n"); got != want {
		t.Errorf("hosts:\n%s\nwant:\n%s", got, want)
	}
	if len(s.notes) != len(notes) {
		t.Errorf("%d notes, want %d:\n%s", len(s.notes), len(notes), strings.Join(s.notes, "\n"))

		return
	}
	for i, want := range notes {
		if !strings.Contains(s.notes[i], want) {
			t.Errorf("note %d = %q, want %q", i, s.notes[i], want)
		}
	}
}

func TestSSHConfig(t *testing.T) {
	s, err := parseForeignImport([]byte("\ufeff# my hosts\r\n"+`ServerAliveInterval 60
Host web1
    HostName 10.0.0.5
    User deploy
    Port 2222
    IdentityFile ~/.ssh/deploy

host "db one" db1 # two names
    HOSTNAME = db.example.com
Host web2 web3
    IdentityFile ~/.ssh/deploy
Host six
    HostName fe80::5
Host short*
    User never
Host inner
    HostName %h.corp.example.com
Host far
    HostName 10.9.9.9
    ProxyJump bastion
Host near
    ProxyCommand none
Host git
    HostName github.com
    User git
Host odd
    Port many
Host web1
    HostName 1.1.1.1
    User other
Match host inner
    User matched
Host *
    User admin
`), formatSSH, "")
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{
		"web1 10.0.0.5:2222 deploy@", "db1 db.example.com:22 admin@", "web2 web2:22 admin@", "web3 web3:22 admin@", "six [fe80::5]:22 admin@",
		"inner inner.corp.example.com:22 admin@", "near near:22 admin@",
	},
		"line 15: short* is a pattern", "line 32: a Match block", "line 34: * is a pattern",
		"line 9: db one is left out: the host name must be", "line 19: far is left out: it is reached through another host",
		"line 24: git is left out: it is a Git service", "line 27: odd is left out: the port must be a number from 1 to 65535 (line 28)")
	if got := fmt.Sprint(s.keys.paths, s.keys.hosts); got != "[~/.ssh/deploy] map[~/.ssh/deploy:[web1 web2 web3]]" {
		t.Errorf("keys = %s", got)
	}
}

// Settings of a pattern count for the hosts that match, as with ssh.
func TestSSHConfigPatterns(t *testing.T) {
	s, err := parseSSHConfig([]byte(`Host a.prod b.prod c.prod
Host *.prod !b.prod
  ProxyJump bastion
Host ?.prod
  Port 2200
`), "")
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{"b.prod b.prod:2200"}, "*.prod !b.prod is a pattern", "?.prod is a pattern", "a.prod is left out", "c.prod is left out")
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"*", "", true}, {"a*c", "abbc", true}, {"a*c", "abcd", false}, {"?", "", false}, {"*a*b*", "xaxbx", true}, {"web?", "web10", false}, {"", "a", false}, {"a**", "a", true},
	} {
		if glob(c.pattern, c.name) != c.want {
			t.Errorf("glob(%q, %q) != %v", c.pattern, c.name, c.want)
		}
	}
}

// Two names of one block that lead to one HostName are one host.
func TestSSHConfigAliases(t *testing.T) {
	s, err := parseSSHConfig([]byte("Host web w\n  HostName 10.0.0.5\nHost x y\n  HostName %h.example.com\n"), "")
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{"web 10.0.0.5:22", "x x.example.com:22", "y y.example.com:22"}, "w is left out: it is another name for web")
}

func TestSSHConfigInclude(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write := func(path, content string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		return path
	}
	config := write(filepath.Join(dir, "config"), "Include parts/*\nInclude "+filepath.ToSlash(filepath.Join(outside, "more"))+"\nInclude ../up\nInclude work id_ed25519 absent\nHost web\n  Include inner\nHost *\n  User last\n")
	write(filepath.Join(dir, "parts", "a"), "Host part\n  User first\n")
	write(filepath.Join(dir, "parts", "secret"), "-----BEGIN OPENSSH PRIVATE KEY-----\nHost stolen\n")
	write(filepath.Join(dir, "work"), "Host broken\nHost job\n  HostName 10.0.0.9\n")
	write(filepath.Join(dir, "id_ed25519"), "Host key\n")
	write(filepath.Join(outside, "more"), "Host outside\n")
	if err := os.Symlink(filepath.Join(outside, "more"), filepath.Join(dir, "parts", "z-link")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(config) // #nosec G304 -- a file of the test
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseForeignImport(data, formatSSH, config)
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{"part part:22 first@", "broken broken:22 last@", "job 10.0.0.9:22 last@", "web web:22 last@"},
		"parts/secret is not read: it is a key", "parts/z-link is not read", "outside the folder of this file", "Include ../up is not read",
		"id_ed25519 is not read", "line 6: an Include inside a Host block", "* is a pattern")
	if s.records[1].Where != "work line 1" {
		t.Errorf("where = %q", s.records[1].Where)
	}

	write(filepath.Join(dir, "work"), "Host a\n  User \"x\nInclude work\n")
	if _, err := parseForeignImport(data, formatSSH, config); err == nil || !strings.Contains(err.Error(), "work line 2: a quote has no end") {
		t.Errorf("err = %v", err)
	}
	write(filepath.Join(dir, "work"), "Include work\n")
	if _, err := parseForeignImport(data, formatSSH, config); err == nil || !strings.Contains(err.Error(), "deeper than") {
		t.Errorf("a circle: err = %v", err)
	}
}

const iniInventory = `# comment
; another
mail.example.com ansible_password="top secret" http_port=80
[web]
web[01:03].example.com
web9 ansible_host=10.0.0.9 ansible_port=2222 ansible_user=root   # the odd one
old:2200
[db]
db-[a:b] ansible_ssh_private_key_file=~/.ssh/db
here ansible_connection=local
far ansible_ssh_common_args='-o ProxyJump="bastion"'
templated ansible_host="{{ secret_host }}"
[prod:children]
web
db
[web:vars]
ansible_user=deploy
ansible_become_password=hunter22
[prod:vars]
ansible_user = operator
ansible_port=22
[all:vars]
ansible_user=everybody
[bad name]
spare
`

func TestAnsibleINI(t *testing.T) {
	s, err := parseForeignImport([]byte(iniInventory), formatAnsible, "")
	if err != nil {
		t.Fatal(err)
	}
	web, db := " deploy@ group-prod=true group-web=true", ":22 operator@ group-db=true group-prod=true"
	wantSource(t, s, []string{
		"mail.example.com mail.example.com:22 everybody@",
		"web01.example.com web01.example.com:22" + web, "web02.example.com web02.example.com:22" + web, "web03.example.com web03.example.com:22" + web,
		"web9 10.0.0.9:2222 root@ group-prod=true group-web=true", "old old:2200" + web, "db-a db-a" + db, "db-b db-b" + db,
		"spare spare:22 everybody@",
	}, "line 10: here is left out: it is not reached over SSH", "line 11: far is left out", "line 12: templated is left out",
		"The group bad name gives no tag", "Other variables are not read: ansible_become_password, ansible_password, http_port")
	text := strings.Join(s.notes, "\n")
	for _, secret := range []string{"top secret", "hunter22", "secret_host", "bastion"} {
		if strings.Contains(text, secret) {
			t.Errorf("the notes show %q:\n%s", secret, text)
		}
	}
	if got := fmt.Sprint(s.keys.hosts); got != "map[~/.ssh/db:[db-a db-b]]" {
		t.Errorf("keys = %s", got)
	}
}

func TestAnsibleYAML(t *testing.T) {
	s, err := parseForeignImport([]byte(`---
all:
  vars: {ansible_user: everybody, ntp: x}
  hosts:
    mail: {ansible_password: hunter22}
  children:
    web:
      hosts:
        web[1:2]:
          ansible_port: 2222
        vaulted:
          ansible_host: !vault |
            $ANSIBLE_VAULT;1.1;AES256
      vars: &shared
        ansible_user: "{{ lookup('env', 'USER') }}"
    db:
      vars:
        <<: *shared
      hosts: {web1: , winbox: {ansible_connection: winrm}}
      note: hello
`), formatAnsible, "")
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{"mail mail:22 everybody@", "web1 web1:2222 group-db=true group-web=true", "web2 web2:2222 group-web=true"},
		"line 18: a merge (<<) is not read", "line 20: note in the group db is not read", "line 11: vaulted is left out", "line 19: winbox is left out",
		"Other variables are not read: ansible_password, ntp")
}

// The folder that Ansible would read beside the file is named, not read.
func TestAnsibleSaysThatItSkipsGroupVars(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "group_vars"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := parseForeignImport([]byte("web1\n"), formatAnsible, filepath.Join(dir, "inventory"))
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{"web1 web1:22"}, "The folder group_vars is not read")
}

func TestExpandRange(t *testing.T) {
	for name, want := range map[string]string{
		"web":              "web",
		"w[8:10]":          "w8 w9 w10",
		"w[08:10].x":       "w08.x w09.x w10.x",
		"w[a:c]":           "wa wb wc",
		"w[1:9:4]":         "w1 w5 w9",
		"r[1:2]-w[a:b]":    "r1-wa r1-wb r2-wa r2-wb",
		"w[2:1]":           "!before it begins",
		"w[1:c]":           "!must look like",
		"w[1]":             "!must look like",
		"w[01:100]":        "!same length",
		"w[0:9999999]":     "!more than 1000",
		"a[1:900]b[1:900]": "!more than 1000",
		"w[1:2:0]":         "!must look like",
		"w[1:9223372036854775807:9223372036854775807]": "w1",
		"w[1:99999999999999999999]":                    "!must look like",
	} {
		names, err := expandRange(name)
		got := strings.Join(names, " ")
		if err != nil {
			got = "!" + err.Error()
		}
		if reason, bad := strings.CutPrefix(want, "!"); bad && (err == nil || !strings.Contains(got, reason)) || !bad && got != want {
			t.Errorf("expandRange(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestForeignImportRefuses(t *testing.T) {
	for name, c := range map[string]struct{ format, data, want string }{
		"ssh empty":           {formatSSH, "\n# nothing\n", "the file lists no hosts"},
		"ssh only patterns":   {formatSSH, "Host *\n  User x\nHost gw\n  ProxyJump b\n", "no host in the file can be imported:\n  line 1: * is a pattern"},
		"ssh open quote":      {formatSSH, "Host a\n\n  HostName \"hunter22\n", "line 3: a quote has no end"},
		"ssh no value":        {formatSSH, "Host\n", "line 1: host has no value"},
		"ssh key":             {formatSSH, "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n", "this is a private key"},
		"ssh stdin include":   {formatSSH, "Include x\n", "not read from standard input"},
		"ssh long name":       {formatSSH, "Host " + strings.Repeat("a", 2000) + "\n", "longer than"},
		"ssh many":            {formatSSH, "Host" + strings.Repeat(" a", 2000) + "\n", "names more than 1000 hosts"},
		"ssh many blocks":     {formatSSH, strings.Repeat("Host *\n", 6000), "more than 5000 Host lines"},
		"ansible many":        {formatAnsible, "w[1:101]\n", "the file lists 101 hosts; one import takes at most 100"},
		"ansible groups":      {formatAnsible, strings.Repeat("[a]\n", 5) + groupLines(1100), "more than 1000 groups"},
		"ansible script":      {formatAnsible, "#!/usr/bin/env python3\n", "it is not run"},
		"ansible vault":       {formatAnsible, "$ANSIBLE_VAULT;1.1;AES256\n6162\n", "encrypted with Ansible Vault"},
		"ansible section":     {formatAnsible, "[web\nx\n", "line 1: a section must look like"},
		"ansible kind":        {formatAnsible, "[web:hosts2]\n", "line 1: a section must look like"},
		"ansible quote":       {formatAnsible, "a\nweb ansible_password='hunter22\n", "line 2: a quote has no end"},
		"ansible word":        {formatAnsible, "web hunter22\n", "line 1: after the host"},
		"ansible var":         {formatAnsible, "[web:vars]\nhunter22\n", "line 2: a variable must look like"},
		"ansible range":       {formatAnsible, "web[1:\n", "line 1: a range must look like"},
		"ansible children":    {formatAnsible, "[a:children]\nb c\n", "line 2: a child is one name"},
		"yaml damaged":        {formatAnsible, "all:\n  hosts:\n    a: {x: hunter22\n  b: [\n", "the YAML is not valid"},
		"yaml playbook":       {formatAnsible, "---\n- hosts: all\n", "line 2: this is not an inventory"},
		"yaml list":           {formatAnsible, "all:\n  hosts: [hunter22]\n", "line 2: a map was expected"},
		"yaml value":          {formatAnsible, "all:\n  hosts: hunter22\n", "line 2: a map was expected"},
		"yaml circle":         {formatAnsible, "all: &a\n  children:\n    b: *a\n", "nested deeper"},
		"yaml circle of vars": {formatAnsible, "all: &a\n  children: {a: *a, b: *a, c: *a, d: *a, e: *a}\n", "nested deeper"},
		"too big":             {formatAnsible, strings.Repeat("#", maxImportFile+1), "larger than"},
	} {
		_, err := parseForeignImport([]byte(c.data), c.format, "")
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "hunter22") || clierr.ExitCode(err) != clierr.ExitUsage {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	// Groups that contain each other are read once each.
	s, err := parseForeignImport([]byte("[a]\nx\n[a:children]\nb\n[b:children]\na\n"), formatAnsible, "")
	if err != nil {
		t.Fatal(err)
	}
	wantSource(t, s, []string{"x x:22 group-a=true group-b=true"})
}

func groupLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "[g%d]\n", i)
	}

	return b.String()
}

// References that multiply end at a limit, not in the memory.
func TestAnsibleYAMLBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 {children: {x: }}\n")
	for i := 1; i < 18; i++ {
		fmt.Fprintf(&b, "a%d: &a%d {children: {p: *a%d, q: *a%d, r: *a%d, s: *a%d}}\n", i, i, i-1, i-1, i-1, i-1)
	}
	if _, err := parseForeignImport([]byte(b.String()), formatAnsible, ""); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("err = %v", err)
	}
}

func fuzzForeign(f *testing.F, format string) {
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := parseForeignImport(data, format, "")
		if err != nil {
			if clierr.ExitCode(err) != clierr.ExitUsage {
				t.Fatalf("unexpected kind of error: %v", err)
			}

			return
		}
		if len(s.records) == 0 || len(s.records) > api.MaxHostBatch {
			t.Fatalf("accepted %d hosts", len(s.records))
		}
		seen := map[string]bool{}
		for _, r := range s.records {
			if strings.ContainsAny(r.Name, " \t\r\n") || !strings.Contains(r.Address, ":") || !strings.Contains(r.Where, "line ") || seen[r.Name] {
				t.Fatalf("accepted bad record %+v", r)
			}
			seen[r.Name] = true
		}
		for _, note := range s.notes {
			if strings.ContainsAny(note, "\n\r\x1b") {
				t.Fatalf("a note can control the terminal: %q", note)
			}
		}
	})
}

func FuzzParseSSHConfig(f *testing.F) {
	f.Add([]byte("Host a b\n HostName=%h.x\n Port 22\nHost * !a\n ProxyJump none\nMatch all\nInclude x\n"))
	f.Add([]byte("host \"a\nUser 'x' # c\n"))
	f.Add([]byte("Host \" 0\" 0\n Port 22\n"))
	fuzzForeign(f, formatSSH)
}

func FuzzParseAnsible(f *testing.F) {
	f.Add([]byte(iniInventory))
	f.Add([]byte("all: &a\n  hosts: {w[1:3]: {ansible_port: 22}}\n  children: {b: *a}\n"))
	f.Add([]byte("---\nweb: {hosts: {a: }, vars: {<<: {x: !vault y}}}\n"))
	f.Add([]byte("all:\n  hosts: {\"0\": {ansible_host: a}, \"0 \": {ansible_host: b}}\n"))
	fuzzForeign(f, formatAnsible)
}

// A quoted name can hold spaces. Without them it could be the name of another
// host, so it is left out and does not replace or repeat one.
func TestForeignImportLeavesOutNamesWithOuterSpaces(t *testing.T) {
	for name, tc := range map[string]struct{ format, data string }{
		"ssh, before":       {formatSSH, "Host \" 0\" 0\n Port 22\n"},
		"ssh, after":        {formatSSH, "Host 0\n HostName a.example\nHost \"0 \"\n HostName b.example\n"},
		"ssh, vertical tab": {formatSSH, "Host 0\n HostName a.example\nHost \"0\v\"\n HostName b.example\n"},
		"ansible, after":    {formatAnsible, "all:\n  hosts:\n    \"0\": {ansible_host: a.example}\n    \"0 \": {ansible_host: b.example}\n"},
		"ansible, no-break": {formatAnsible, "all:\n  hosts:\n    \"0\": {ansible_host: a.example}\n    \"0\\u00a0\": {ansible_host: b.example}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := parseForeignImport([]byte(tc.data), tc.format, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(s.records) != 1 || s.records[0].Name != "0" {
				t.Errorf("records = %+v", s.records)
			}
			if !strings.Contains(strings.Join(s.notes, "\n"), "left out") {
				t.Errorf("notes = %q", s.notes)
			}
		})
	}
}
