package fsutil

import "testing"

func TestOpenTo(t *testing.T) {
	t.Parallel()

	const me, other, users = "S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002", "S-1-5-32-545"
	const full, read, attributes = 0x1f01ff, 0x120089, 0x80
	allow := func(sid string, mask uint32) aclEntry { return aclEntry{kind: aceAllowed, mask: mask, sid: sid} }

	for name, tc := range map[string]struct {
		owner   string
		entries []aclEntry
		want    string
	}{
		"only me":                      {me, []aclEntry{allow(me, full), allow(sidSystem, full)}, ""},
		"a file of the profile folder": {sidAdministrators, []aclEntry{allow(sidSystem, full), allow(sidAdministrators, full), allow(me, full)}, ""},
		"nobody":                       {me, nil, ""},
		"everyone reads":               {me, []aclEntry{allow(me, full), allow(sidEveryone, read)}, sidEveryone},
		"users read":                   {me, []aclEntry{allow(users, read)}, users},
		"another user writes":          {me, []aclEntry{allow(other, 0x2)}, other},
		"another user may take it":     {me, []aclEntry{allow(other, 0x80000)}, other},
		"generic read":                 {me, []aclEntry{allow(other, 0x80000000)}, other},
		"only attributes":              {me, []aclEntry{allow(users, attributes)}, ""},
		"another owner":                {other, []aclEntry{allow(me, full)}, other},
		"rights of the owner":          {me, []aclEntry{allow(sidOwnerRights, full)}, ""},
		"only for new files":           {me, []aclEntry{{kind: aceAllowed, flags: aceInheritOnly, mask: full, sid: users}}, ""},
		"inherited":                    {me, []aclEntry{{kind: aceAllowed, flags: 0x10, mask: read, sid: users}}, users},
		"refused, then allowed":        {me, []aclEntry{{kind: aceDenied, mask: full, sid: users}, allow(users, read)}, users},
		"with a condition":             {me, []aclEntry{{kind: aceAllowedCallback, mask: read, sid: users}}, users},
		"an unknown kind":              {me, []aclEntry{{kind: 5, mask: read}}, sidEveryone},
	} {
		if got := openTo(me, tc.owner, tc.entries); got != tc.want {
			t.Errorf("%s: openTo = %q, want %q", name, got, tc.want)
		}
	}
}
