package fsutil

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/machinarchy/machinarchy/internal/cli/shell"
)

func createTemp(directory string) (*os.File, error) {
	return CreatePrivate(filepath.Join(directory, ".machinarchy-"+rand.Text()))
}

// CreatePrivate creates a new file that only its owner can read. It fails when
// path exists. The file gets its own access list, for the user and the system,
// and takes nothing from the folder it is in.
func CreatePrivate(path string) (*os.File, error) {
	fail := func(err error) (*os.File, error) { return nil, &os.PathError{Op: "create", Path: path, Err: err} }

	user, err := currentUser()
	if err != nil {
		return fail(err)
	}
	// The owner is named because an elevated process otherwise makes files that
	// belong to all administrators.
	descriptor, err := windows.SecurityDescriptorFromString("O:" + user + "D:P(A;;FA;;;" + user + ")(A;;FA;;;SY)")
	if err != nil {
		return fail(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	attributes := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(*attributes)) // #nosec G103 -- the size the call asks for
	// A link with this name is not followed.
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, attributes,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(err)
	}

	return os.NewFile(uintptr(handle), path), nil
}

// CheckPrivate reports whether other users can read or change an open file.
func CheckPrivate(file *os.File) (Exposure, error) {
	user, err := currentUser()
	if err != nil {
		return Exposure{}, err
	}
	descriptor, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return Exposure{}, fmt.Errorf("read who can open the file: %w", err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil {
		return Exposure{}, errors.Join(errors.New("read the owner of the file"), err)
	}
	account := sidEveryone // a file without a list, such as one on a FAT disk
	if list, _, err := descriptor.DACL(); err == nil && list != nil {
		entries, err := entriesOf(list)
		if err != nil {
			return Exposure{}, fmt.Errorf("read who can open the file: %w", err)
		}
		account = openTo(user, owner.String(), entries)
	} else if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return Exposure{}, fmt.Errorf("read who can open the file: %w", err)
	}
	if account == "" {
		return Exposure{}, nil
	}

	// First back to what the folder gives, then only the user.
	path := shell.QuotePowerShell(file.Name())
	exposure := Exposure{How: "open to " + accountName(account),
		Fix: "icacls " + path + " /reset\nicacls " + path + " /inheritance:r /grant:r " + shell.QuotePowerShell("*"+user+":F")}
	if account == owner.String() {
		exposure.How = "it belongs to " + accountName(account)
		exposure.Fix = "Move the file aside and log in again."
	}

	return exposure, nil
}

func entriesOf(list *windows.ACL) ([]aclEntry, error) {
	entries := make([]aclEntry, 0, list.AceCount)
	for i := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &ace); err != nil {
			return nil, err
		}
		entry := aclEntry{kind: ace.Header.AceType, flags: ace.Header.AceFlags, mask: uint32(ace.Mask)}
		if entry.kind == aceAllowed || entry.kind == aceAllowedCallback { // the kinds that hold the account here
			entry.sid = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String() // #nosec G103 -- where the account starts in this kind of entry
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

func currentUser() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read the current user: %w", err)
	}

	return user.User.Sid.String(), nil
}

func accountName(sid string) string {
	parsed, err := windows.StringToSid(sid)
	if err != nil {
		return sid
	}
	name, domain, _, err := parsed.LookupAccount("")
	switch {
	case err != nil:
		return sid
	case domain == "":
		return name
	}

	return domain + `\` + name
}

// heldOpen reports the errors of a rename over a file that another program has
// open. Windows says "access denied" for some of them.
func heldOpen(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
