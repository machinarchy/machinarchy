package fsutil

// This file decides who an access list of Windows lets in. It uses no Windows
// call, so its tests run everywhere.

// Well-known accounts. The first two can read every file of the computer
// anyway, as root can elsewhere.
const (
	sidSystem         = "S-1-5-18"
	sidAdministrators = "S-1-5-32-544"
	sidEveryone       = "S-1-1-0"
	sidOwnerRights    = "S-1-3-4"
)

// Kinds of an entry, and the flag of one that is only passed on to new files.
const (
	aceAllowed         = 0
	aceDenied          = 1
	aceDeniedObject    = 6
	aceAllowedCallback = 9
	aceDeniedCallback  = 10
	aceDeniedCallObj   = 12

	aceInheritOnly = 0x8
)

// aceReadOrChange are the rights that let an account read the content, change
// it, or give itself the right to: read, write and append data, write the
// access list or the owner, and the generic read, write and all.
const aceReadOrChange = 0x1 | 0x2 | 0x4 | 0x40000 | 0x80000 | 0x10000000 | 0x40000000 | 0x80000000

type aclEntry struct {
	kind  uint8
	flags uint8
	mask  uint32
	sid   string
}

// openTo returns the first account other than user that can read or change a
// file, or "". A refusal in the list is not counted: reading it wrong must not
// make a file look private.
func openTo(user, owner string, entries []aclEntry) string {
	trusted := func(sid string) bool { return sid == user || sid == sidSystem || sid == sidAdministrators }
	if !trusted(owner) { // an owner can change the list
		return owner
	}
	for _, entry := range entries {
		switch entry.kind {
		case aceDenied, aceDeniedObject, aceDeniedCallback, aceDeniedCallObj:
			continue
		case aceAllowed, aceAllowedCallback:
			if entry.flags&aceInheritOnly != 0 || entry.mask&aceReadOrChange == 0 ||
				entry.sid == sidOwnerRights || trusted(entry.sid) {
				continue
			}

			return entry.sid
		default: // a kind this does not know can let anybody in
			return sidEveryone
		}
	}

	return ""
}
