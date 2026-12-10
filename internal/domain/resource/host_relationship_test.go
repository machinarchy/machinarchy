package resource

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNewHostRelationship(t *testing.T) {
	web, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	db, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	end := func(host ID, service string) HostRelationshipEnd {
		return HostRelationshipEnd{HostID: host, Service: service}
	}
	for name, tc := range map[string]struct {
		from, to HostRelationshipEnd
		valid    bool
	}{
		"two Hosts":                 {end(web, ""), end(db, ""), true},
		"two services":              {end(web, "shop.service"), end(db, "postgresql@16.service"), true},
		"two services of one Host":  {end(web, "shop.service"), end(web, "cache.service"), true},
		"a Host and its service":    {end(web, ""), end(web, "cache.service"), true},
		"longest service":           {end(web, strings.Repeat("a", 256)), end(db, ""), true},
		"the same Host":             {end(web, ""), end(web, ""), false},
		"the same service":          {end(web, "shop.service"), end(web, "shop.service"), false},
		"no from Host":              {end("", ""), end(db, ""), false},
		"to is not an ID":           {end(web, ""), end("db-1", ""), false},
		"service with a space":      {end(web, "shop service"), end(db, ""), false},
		"service with a slash":      {end(web, ""), end(db, "../etc"), false},
		"service with a line break": {end(web, ""), end(db, "a\nb"), false},
		"service too long":          {end(web, strings.Repeat("a", 257)), end(db, ""), false},
	} {
		_, err := NewHostRelationship(1, tc.from, tc.to, 1, time.Now())
		if tc.valid && err != nil || !tc.valid && !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: error = %v, want valid %v", name, err, tc.valid)
		}
	}
	if _, err := NewHostRelationship(0, end(web, ""), end(db, ""), 1, time.Now()); !errors.Is(err, ErrInvalidResource) {
		t.Errorf("no workspace: error = %v", err)
	}
}
