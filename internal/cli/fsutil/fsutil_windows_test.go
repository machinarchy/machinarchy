package fsutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func exposureOf(t *testing.T, path string) Exposure {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	exposure, err := CheckPrivate(file)
	if err != nil {
		t.Fatal(err)
	}

	return exposure
}

// A file is private also in a folder that everybody can read, and stays so when
// it replaces one that was not.
func TestFilesArePrivateInAnOpenFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "open to all")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	icacls(t, dir, "/grant", "*S-1-1-0:(OI)(CI)R")
	path := filepath.Join(dir, "credentials.yaml")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := exposureOf(t, path)
	if open.How == "" {
		t.Fatal("a file that Everyone can read counts as private")
	}

	// The commands of the error make it private.
	for command := range strings.SplitSeq(open.Fix, "\n") {
		out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
	}
	if left := exposureOf(t, path); left.How != "" {
		t.Fatalf("after %s: %s", open.Fix, left.How)
	}

	icacls(t, path, "/grant", "*S-1-1-0:R")
	if err := WriteAtomic(path, []byte("new"), 0o700, 0o600); err != nil {
		t.Fatal(err)
	}
	if left := exposureOf(t, path); left.How != "" {
		t.Fatalf("a replaced file is %s", left.How)
	}
	created := filepath.Join(dir, "token")
	file, err := CreatePrivate(created)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if left := exposureOf(t, created); left.How != "" {
		t.Fatalf("a new file is %s", left.How)
	}
}

func icacls(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("icacls.exe", args...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %v: %v\n%s", args, err, out)
	}
}

func TestReplaceWaitsForAnotherProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := WriteAtomic(path, []byte("old"), 0o700, 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	holder, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = WriteAtomic(path, []byte("new"), 0o700, 0o600)
	_ = windows.CloseHandle(holder)
	if err == nil || !strings.Contains(err.Error(), "another program may hold") {
		t.Fatalf("err = %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
		t.Fatalf("the old file is %q, %v", data, err)
	}
	if err := WriteAtomic(path, []byte("new"), 0o700, 0o600); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Fatalf("a temporary file was left behind: %v, %v", entries, err)
	}
}
