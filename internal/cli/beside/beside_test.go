package beside_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/beside"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// item is an import with one file whose text stands in name.
func item(name string) string {
	return "name: shop\nconfigs:\n  - name: nginx\n    items:\n      - id: conf\n        type: file\n        spec:\n          path: /etc/x\n          contentFile: " + name + "\n"
}

func collect(t *testing.T, dir, text string) ([]beside.File, []beside.Problem) {
	t.Helper()
	folder, err := beside.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = folder.Close() }()

	return beside.Import(beside.File{Name: "shop.yaml", Text: text}, folder)
}

func TestReadsWhatTheImportNamesAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "nginx.conf", "one\r\ntwo") // taken as it is, without a line end added or changed
	write(t, dir, "conf/web.yaml", "apiVersion: x\nitems:\n  - {id: a, type: file, spec: {path: /a, contentFile: ../nginx.conf}}\n  - {id: b, type: file, spec: {path: /b, contentFile: b.txt}}\n")
	write(t, dir, "conf/b.txt", "b")
	write(t, dir, "secret.txt", "not named")
	files, problems := collect(t, dir, item("nginx.conf")+"  - name: web\n    file: conf/web.yaml\n")
	if len(problems) > 0 {
		t.Fatalf("problems = %+v", problems)
	}
	var names []string
	for _, file := range files {
		names = append(names, file.Name)
		if file.Name == "nginx.conf" && file.Text != "one\r\ntwo" {
			t.Fatalf("the text changed: %q", file.Text)
		}
	}
	slices.Sort(names)
	if strings.Join(names, " ") != "conf/b.txt conf/web.yaml nginx.conf" {
		t.Fatalf("sent %v", names)
	}
}

// What is wrong in the file itself is for the server to say, with everything
// else that is wrong.
func TestLeavesAFileItCannotReadToTheServer(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "x", "x")
	for _, text := range []string{"", "name: [", "- a", "configs: 3", "configs: [{file: [x]}]", "configs: [{items: {contentFile: x}}]", "other: {file: x}"} {
		if files, problems := collect(t, dir, text); len(files)+len(problems) > 0 {
			t.Fatalf("%q: files %v, problems %v", text, files, problems)
		}
	}
}

func TestRefusesWhatIsNoTextInTheFolder(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, "id_ed25519", "the key")
	dir := filepath.Join(outside, "shop")
	write(t, dir, "big.ini", strings.Repeat("x", 72<<10))
	write(t, dir, "fits.ini", strings.Repeat("x", 32<<10))
	write(t, dir, "logo.png", "\x89PNG\x00")
	write(t, dir, "latin1.txt", "caf\xe9")
	write(t, dir, "conf/a", "a")
	const out = "the file must be in the folder of the file you gave, or below it"
	cases := map[string]string{
		"/etc/passwd": out, "../id_ed25519": out, "conf/../../id_ed25519": out, "missing.conf": `there is no file "missing.conf"`,
		"conf": "is a folder", "logo.png": "this is not a text file", "latin1.txt": "this is not a text file",
		"big.ini": "big.ini has 72 KiB, at most 32 KiB fit. Put only your own lines into a file of their own, such as /etc/php/8.3/fpm/conf.d/90-shop.ini",
	}
	if runtime.GOOS != "windows" {
		for link, target := range map[string]string{"link-out": "../id_ed25519", "link-abs": filepath.Join(outside, "id_ed25519"), "link-dir": ".."} {
			if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
				t.Fatal(err)
			}
		}
		cases["link-out"], cases["link-abs"], cases["link-dir/id_ed25519"] = out, out, out
	}
	for name, want := range cases {
		files, problems := collect(t, dir, item(name))
		if len(files) > 0 || len(problems) != 1 || !strings.Contains(problems[0].Message, want) {
			t.Errorf("%s: files %d, problems %+v, want %q", name, len(files), problems, want)
			continue
		}
		if got := problems[0]; got.File != "shop.yaml" || got.Line != 9 || got.Thing != "configs, nginx, item conf" {
			t.Errorf("%s: at %+v", name, got)
		}
	}
	for _, name := range []string{"fits.ini", "conf/../conf/a"} {
		if files, problems := collect(t, dir, item(name)); len(files) != 1 || len(problems) > 0 {
			t.Errorf("%s: files %d, problems %+v", name, len(files), problems)
		}
	}
}

func TestStandardInputHasNoFolder(t *testing.T) {
	files, problems := beside.Import(beside.File{Name: "standard input", Text: item("nginx.conf") + "  - name: web\n    file: web.yaml\n"}, nil)
	if len(files) > 0 || len(problems) != 2 || !strings.Contains(problems[0].Message, "standard input has no folder") {
		t.Fatalf("files %v, problems %+v", files, problems)
	}
}
