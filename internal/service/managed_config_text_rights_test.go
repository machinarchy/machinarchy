package service

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Who may run commands somewhere reads the text of a Configuration, and nobody
// else, in every answer that holds it (ADR-132 §4).
func TestWhoReadsConfigurationTexts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	document := []byte(`{"apiVersion":"machinarchy.io/config/v1","items":[
		{"id":"conf","type":"file","spec":{"path":"/etc/app.conf","content":"` + planContent + `"}},
		{"id":"dir","type":"directory","spec":{"path":"/srv/app","mode":"0750"}},
		{"id":"pkg","type":"package","spec":{"name":"nginx"}},
		{"id":"svc","type":"service","spec":{"name":"nginx.service","state":"running"}}]}`)
	configuration, err := s.CreateConfiguration(ctx, f.operator, "app", document, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 5)
	if _, err := s.CreateConfigAssignment(ctx, f.owner, "app", spec, ""); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetConfigurationRevision(ctx, f.owner, "app", 1)
	if err != nil {
		t.Fatal(err)
	}
	names := []resource.ConfigItemName{{ID: "conf", Type: "file", Target: "/etc/app.conf"}, {ID: "dir", Type: "directory", Target: "/srv/app"},
		{ID: "pkg", Type: "package", Target: "nginx"}, {ID: "svc", Type: "service", Target: "nginx.service"}}

	readerInStaging := f.reader
	readerInStaging.EnvironmentRoles = map[int]domain.Role{f.staging.ID: domain.RoleReader}
	memberToken := f.member // a token never takes environment roles
	memberToken.APITokenID = 7
	readerToken := tokenOf(f.owner)
	readerToken.Role = domain.RoleReader
	for name, tc := range map[string]struct {
		principal domain.Principal
		reads     bool
	}{
		"owner": {f.owner, true}, "operator": {f.operator, true}, "operator token": {tokenOf(f.operator), true},
		"operator of staging only": {f.member, true},
		"reader":                   {f.reader, false}, "reader of staging": {readerInStaging, false},
		"reader token of an owner": {readerToken, false}, "token of an operator of staging": {memberToken, false},
	} {
		byNumber, err := s.GetConfigurationRevision(ctx, tc.principal, "app", 1)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		byDigest, err := s.GetConfigurationRevisionByDigest(ctx, tc.principal, "app", "sha256:"+stored.SHA256)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		host, err := s.ExplainHost(ctx, tc.principal, f.stagingHost)
		if err != nil || len(host.Entries) != 1 {
			t.Fatalf("%s: %+v, %v", name, host, err)
		}
		item, err := s.ExplainConfigItem(ctx, tc.principal, "app", "conf")
		if err != nil || len(item.Entries) == 0 {
			t.Fatalf("%s: %+v, %v", name, item, err)
		}
		for answer, got := range map[string]any{"revision": byNumber, "digest": byDigest, "host": host, "item": item} {
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), planContent) != tc.reads || strings.Contains(string(raw), `"textHidden":true`) == tc.reads {
				t.Errorf("%s, %s: %s", name, answer, raw)
			}
			if !tc.reads && strings.Contains(string(raw), "0750") {
				t.Errorf("%s, %s shows more than what an item is about: %s", name, answer, raw)
			}
		}
		if tc.reads {
			continue
		}
		if !reflect.DeepEqual(byNumber.Items, names) || !reflect.DeepEqual(host.Entries[0].Items, names) || !reflect.DeepEqual(item.Entries[0].Items, names[:1]) {
			t.Errorf("%s: items %+v, %+v, %+v", name, byNumber.Items, host.Entries[0].Items, item.Entries[0].Items)
		}
	}
	list, err := s.ListConfigurationRevisions(ctx, f.reader, "app", 0, 10)
	if err != nil || len(list.Items) != 1 || list.Items[0].Document != nil {
		t.Fatalf("list = %+v, %v", list, err)
	}
}
