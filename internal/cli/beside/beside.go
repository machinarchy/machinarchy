// Package beside reads the files that an import or a configuration names, from
// the folder that it stands in (ADR-132 §1). It reads what is named and nothing
// else, and nothing outside that folder: otherwise a pull request could make a
// CI job send its own SSH key. What the names mean is for the server to say.
package beside

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	// MaxText is the most that fits into one file on a server.
	MaxText = 32 << 10
	// maxDocument is the most that is read of a file with items. The server
	// takes less and says how much.
	maxDocument = 256 << 10
	maxFiles    = 100
)

const outside = "the file must be in the folder of the file you gave, or below it"

// File is a text with the name it has beside the import, written with "/".
type File struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Problem is a named file that cannot be sent, and where the name stands.
type Problem struct {
	File    string
	Line    int
	Thing   string
	Message string
}

// Folder is where names are looked up: a folder of this computer, or one of a
// Git commit.
type Folder interface {
	// Read returns the text of a file, at most limit bytes of it. Its errors
	// are messages for people.
	Read(name string, limit int) (string, error)
	Close() error
}

// Open is the folder dir with everything below it. A name or a link that leads
// out of it opens nothing.
func Open(dir string) (Folder, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}

	return folder{root}, nil
}

type folder struct{ root *os.Root }

func (f folder) Close() error { return f.root.Close() }

func (f folder) Read(name string, limit int) (string, error) {
	local := filepath.FromSlash(name)
	// Look before opening: opening a pipe waits for somebody to write to it.
	info, err := f.root.Stat(local)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("there is no file %q beside the one you gave", name)
	case errors.Is(err, fs.ErrPermission):
		return "", fmt.Errorf("%s cannot be read: permission denied", name)
	case err != nil:
		return "", errors.New(outside)
	case info.IsDir():
		return "", fmt.Errorf("%s is a folder; name a file in it", name)
	case !info.Mode().IsRegular():
		return "", fmt.Errorf("%s is not a normal file", name)
	case info.Size() > int64(limit):
		return "", TooLarge(name, info.Size(), limit)
	}
	file, err := f.root.Open(local)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read", name)
	}
	defer func() { _ = file.Close() }() // read-only: a close error cannot lose data
	text, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return "", fmt.Errorf("%s cannot be read", name)
	}
	if len(text) > limit {
		return "", TooLarge(name, int64(len(text)), limit)
	}

	return string(text), nil
}

// TooLarge says how large a file is and what to do.
func TooLarge(name string, size int64, limit int) error {
	return &SizeError{Name: path.Base(name), Size: size, Limit: limit}
}

// SizeError is a file that is larger than it may be.
type SizeError struct {
	Name  string
	Size  int64
	Limit int
}

func (e *SizeError) Error() string {
	return fmt.Sprintf("%s has %d KiB, at most %d KiB fit. Put only your own lines into a file of their own, such as /etc/php/8.3/fpm/conf.d/90-shop.ini",
		e.Name, (e.Size+1023)/1024, e.Limit/1024)
}

type reader struct {
	folder   Folder
	read     map[string]bool
	files    []File
	problems []Problem
}

// Import reads the files that an import names with  file:  and  contentFile: .
// A nil folder is standard input, which has none. A mistake in the import
// itself is left to the server, which says everything that is wrong at once.
func Import(main File, folder Folder) ([]File, []Problem) {
	r := &reader{folder: folder, read: map[string]bool{}}
	for i, config := range list(child(parse(main.Text), "configs")) {
		thing := "configs, " + label(config, "name", "entry", i)
		r.items(child(config, "items"), main.Name, thing)
		if node := child(config, "file"); text(node) {
			if document, ok := r.take(node, main.Name, thing, maxDocument); ok {
				r.items(child(parse(document.Text), "items"), document.Name, thing)
			}
		}
	}

	return r.files, r.problems
}

// Configuration is Import for a document with items.
func Configuration(main File, folder Folder) ([]File, []Problem) {
	r := &reader{folder: folder, read: map[string]bool{}}
	r.items(child(parse(main.Text), "items"), main.Name, "")

	return r.files, r.problems
}

func (r *reader) items(items *yaml.Node, from, thing string) {
	for i, item := range list(items) {
		at := label(item, "id", "item", i)
		if id := child(item, "id"); text(id) {
			at = "item " + at
		}
		if thing != "" {
			at = thing + ", " + at
		}
		if node := child(child(item, "spec"), "contentFile"); text(node) {
			r.take(node, from, at, MaxText)
		}
	}
}

// take reads the file that node names, seen from the file from.
func (r *reader) take(node *yaml.Node, from, thing string, limit int) (File, bool) {
	refuse := func(message string) (File, bool) {
		r.problems = append(r.problems, Problem{File: from, Line: node.Line, Thing: thing, Message: message})

		return File{}, false
	}
	switch written := node.Value; {
	case r.folder == nil:
		return refuse("standard input has no folder, so it cannot name other files. Give the file itself instead of -")
	// Windows takes "\" for a folder and "C:" for a disk.
	case path.IsAbs(written), strings.ContainsAny(written, "\\:"):
		return refuse(outside + "; write its name with /, such as conf/nginx.conf")
	}
	name := path.Join(path.Dir(from), node.Value)
	if name == ".." || strings.HasPrefix(name, "../") {
		return refuse(outside)
	}
	if r.read[name] {
		return File{}, false // sent already
	}
	r.read[name] = true
	if len(r.read) > maxFiles {
		if len(r.read) == maxFiles+1 {
			return refuse(fmt.Sprintf("more than %d files are named", maxFiles))
		}

		return File{}, false
	}
	content, err := r.folder.Read(name, limit)
	if err != nil {
		return refuse(err.Error())
	}
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return refuse(path.Base(name) + ": this is not a text file")
	}
	file := File{Name: name, Text: content}
	r.files = append(r.files, file)

	return file, true
}

func parse(text string) *yaml.Node {
	var document yaml.Node
	if yaml.Unmarshal([]byte(text), &document) != nil || len(document.Content) == 0 {
		return nil
	}

	return document.Content[0]
}

func child(node *yaml.Node, field string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == field {
			return node.Content[i+1]
		}
	}

	return nil
}

func list(node *yaml.Node) []*yaml.Node {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}

	return node.Content
}

func text(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && node.Value != ""
}

func label(node *yaml.Node, field, kind string, index int) string {
	if name := child(node, field); text(name) {
		return name.Value
	}

	return fmt.Sprintf("%s %d", kind, index+1)
}
