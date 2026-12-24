package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWriteAtomicCreatesPrivateFileAndDirectory(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "dir", "secret.yaml")
	if err := WriteAtomic(path, []byte("one"), 0o700, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(path, []byte("two"), 0o700, 0o600); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path) // #nosec G304 -- test path
	if err != nil || string(data) != "two" {
		t.Fatalf("content = %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, %v", info.Mode().Perm(), err)
		}
		dir, err := os.Stat(filepath.Dir(path))
		if err != nil || dir.Mode().Perm() != 0o700 {
			t.Fatalf("directory mode = %v, %v", dir.Mode().Perm(), err)
		}
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("a temporary file was left behind: %v, %v", entries, err)
	}
}

func TestWriteAtomicFailsWhenTheDirectoryCannotBeCreated(t *testing.T) {
	t.Parallel()

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(filepath.Join(blocker, "sub", "x"), []byte("x"), 0o700, 0o600); err == nil {
		t.Fatal("writing below a regular file must fail")
	}
}

func TestCreatePrivateNeverReplaces(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "with space", "token")
	if _, err := CreatePrivate(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("in a missing folder: %v", err)
	}
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := CreatePrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString("secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := CreatePrivate(path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("over an existing file: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "secret" { // #nosec G304 -- test path
		t.Fatalf("content = %q, %v", data, err)
	}
}

func TestReplaceTriesAgainWhileTheFileIsHeld(t *testing.T) {
	t.Parallel()

	held, broken := errors.New("held"), errors.New("broken")
	for name, tc := range map[string]struct {
		errs      []error // one for each try; the last one repeats
		tries     int
		want      error
		explained bool
	}{
		"at once":        {[]error{nil}, 1, nil, false},
		"after a moment": {[]error{held, held, nil}, 3, nil, false},
		"never":          {[]error{held}, 1 + len(replaceWaits), held, true},
		"another error":  {[]error{broken}, 1, broken, false},
		"held, broken":   {[]error{held, broken}, 2, broken, false},
	} {
		tries, waited := 0, time.Duration(0)
		err := replace("new", "old", func(from, to string) error {
			if from != "new" || to != "old" {
				t.Errorf("%s: rename(%s, %s)", name, from, to)
			}
			tries++

			return tc.errs[min(tries, len(tc.errs))-1]
		}, func(err error) bool { return errors.Is(err, held) }, func(d time.Duration) { waited += d })
		if tries != tc.tries || !errors.Is(err, tc.want) || waited > 3*time.Second {
			t.Errorf("%s: %d tries, %v waited, err = %v", name, tries, waited, err)
		}
		if explained := err != nil && strings.Contains(err.Error(), "another program may hold old open"); explained != tc.explained {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	for path, want := range map[string]string{
		"~": home, "~/.ssh/key": filepath.Join(home, ".ssh", "key"),
		"~ann/key": "~ann/key", "a/~/b": "a/~/b", "": "", "key": "key",
	} {
		if got := ExpandHome(path); got != want {
			t.Errorf("ExpandHome(%q) = %q, want %q", path, got, want)
		}
	}
	// A POSIX shell has replaced "~"; one that is left is the name of a file.
	want := "~/key"
	if runtime.GOOS == "windows" {
		want = filepath.Join(home, "key")
		if got := ExpandHome(`~\key`); got != want {
			t.Errorf(`ExpandHome(~\key) = %q, want %q`, got, want)
		}
	}
	if got := ArgPath("~/key"); got != want {
		t.Errorf("ArgPath = %q, want %q", got, want)
	}
}
