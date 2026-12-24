package resource

import (
	"slices"
	"testing"
)

// The lines are what the root executor compares (one per task, type and exact
// key), so every item type has its own expectation. The end-to-end test runs a
// configuration with nothing but these lines on real hosts.
func TestConfigAllowList(t *testing.T) {
	for _, test := range []struct {
		name, items string
		lines       []string
		unknown     []string
	}{
		{"path items take the exact path", `
  - {id: conf, type: file, spec: {path: "/etc/my app/x.conf", content: x}}
  - {id: dir, type: directory, spec: {path: /srv/app}}`,
			[]string{
				"config.observe file /etc/my app/x.conf", "config.observe directory /srv/app",
				"config.apply file /etc/my app/x.conf", "config.apply directory /srv/app",
			}, nil},
		{"named items take the exact name", `
  - {id: pkg, type: package, spec: {name: nginx}}
  - {id: svc, type: service, spec: {name: nginx.service, state: running}}
  - {id: grp, type: group, spec: {name: web}}`,
			[]string{
				"config.observe package nginx", "config.observe service nginx.service", "config.observe group web",
				"config.apply package nginx", "config.apply service nginx.service", "config.apply group web",
			}, nil},
		{"a user needs its groups, once each", `
  - {id: grp, type: group, spec: {name: web}}
  - {id: usr, type: user, spec: {name: deploy, group: staff, groups: [docker, web]}}`,
			[]string{
				"config.observe group web", "config.observe user deploy",
				"config.apply group web", "config.apply user deploy", "config.apply group staff", "config.apply group docker",
			}, []string{"deploy"}},
		{"a user without groups needs no more", `
  - {id: usr, type: user, spec: {name: deploy, comment: Deploys}}`,
			[]string{"config.observe user deploy", "config.apply user deploy"}, nil},
		{"removing a user takes groups only the host knows", `
  - {id: usr, type: user, spec: {name: old, state: absent}}`,
			[]string{"config.observe user old", "config.apply user old"}, []string{"old"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			parsed, err := ParseConfigurationDocument([]byte("apiVersion: machinarchy.io/config/v1\nitems:" + test.items + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			got, err := parsed.AllowList()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Lines, test.lines) || !slices.Equal(got.UsersWithUnknownGroups, test.unknown) {
				t.Errorf("lines:\n%q\nwant:\n%q\nunknown groups: %q, want %q", got.Lines, test.lines, got.UsersWithUnknownGroups, test.unknown)
			}
		})
	}
}
