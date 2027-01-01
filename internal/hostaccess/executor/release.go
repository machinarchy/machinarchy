// Package executor puts the pinned machinarchy-agent build on SSH hosts and
// checks it there (ADR-075 §2).
package executor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// pins is checksums.txt of the pinned agent release, as it was published: the
// two packed files, the program in each of them, and the installer. The image
// build downloads exactly these files (Dockerfile).
//
//go:embed checksums.txt
var pins string

// The limits of one release file and of the program in it.
const (
	maxFileBytes  = 32 << 20
	maxBuildBytes = 64 << 20
)

var (
	pinLine   = regexp.MustCompile(`^([0-9a-f]{64})  ([A-Za-z0-9._-]+)$`)
	buildName = regexp.MustCompile(`^machinarchy-agent_v([0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4})_linux_(?:amd64|arm64)(?:\.tar\.gz)?$`)
)

const installerName = "install.sh"

// ErrBuildRefused means a file of the release is missing or is not the pinned one.
var ErrBuildRefused = errors.New("executor build refused")

// build is one platform's packed file and where the program lies in it: sum is
// the program's SHA-256, offset and size are bytes of the unpacked archive.
type build struct {
	sum          string
	archive      []byte
	offset, size int64
}

// from and length are the arguments takeProgram takes.
func (b build) from() string   { return strconv.FormatInt(b.offset+1, 10) }
func (b build) length() string { return strconv.FormatInt(b.size, 10) }

// Release is the verified files of one agent release.
type Release struct {
	Version string
	builds  map[string]build // by architecture
	// installer is install.sh of the release.
	installer []byte
	archives  []Archive
}

// Archive is a packed file of the release.
type Archive struct {
	Name, SHA256 string
	Data         []byte
}

// Installer and Archives are the files as they were released, for a server that
// hands them out (ADR-135 §3).
func (r *Release) Installer() []byte   { return r.installer }
func (r *Release) Archives() []Archive { return r.archives }

// PinnedVersion is the agent release this server is built to carry, without a
// "v"; "" if the checksum list is not readable.
func PinnedVersion() string {
	version, _, err := parsePins(pins)
	if err != nil {
		return ""
	}
	return version
}

// parsePins returns the version and the checksum of each file. A list with
// another set of files than a release has is refused.
func parsePins(checksums string) (version string, sums map[string]string, err error) {
	sums = map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(checksums), "\n") {
		match := pinLine.FindStringSubmatch(line)
		if match == nil {
			return "", nil, errors.New("invalid checksum line")
		}
		sum, name := match[1], match[2]
		if sums[name] != "" {
			return "", nil, fmt.Errorf("%s is listed twice", name)
		}
		sums[name] = sum
		if name == installerName {
			continue
		}
		named := buildName.FindStringSubmatch(name)
		if named == nil {
			return "", nil, fmt.Errorf("unexpected file %s", name)
		}
		if version != "" && version != named[1] {
			return "", nil, errors.New("checksums name more than one version")
		}
		version = named[1]
	}
	// Two packed files, two programs, one installer; no other name got here.
	if len(sums) != 5 || sums[installerName] == "" {
		return "", nil, errors.New("the checksums are not those of a whole release")
	}
	return version, sums, nil
}

// Load reads the pinned release from dir. Any file that is missing or whose
// checksum differs from the pinned one refuses the whole release.
func Load(dir string) (*Release, error) { return LoadPinned(dir, pins) }

// LoadPinned is Load with another checksum list, for tests.
func LoadPinned(dir, checksums string) (*Release, error) {
	version, sums, err := parsePins(checksums)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBuildRefused, err)
	}
	release := &Release{Version: version, builds: map[string]build{}}
	if release.installer, err = readPinned(dir, installerName, sums); err != nil {
		return nil, err
	}
	for _, arch := range []string{"amd64", "arm64"} {
		program := "machinarchy-agent_v" + version + "_linux_" + arch
		archive, err := readPinned(dir, program+".tar.gz", sums)
		if err != nil {
			return nil, err
		}
		found, err := findProgram(archive, program+"/machinarchy-agent")
		if err != nil {
			return nil, fmt.Errorf("%w: %s.tar.gz: %w", ErrBuildRefused, program, err)
		}
		if found.sum != sums[program] {
			return nil, fmt.Errorf("%w: %s.tar.gz: the program in it differs from the pinned release", ErrBuildRefused, program)
		}
		release.builds[arch] = found
		release.archives = append(release.archives, Archive{Name: program + ".tar.gz", SHA256: sums[program+".tar.gz"], Data: archive})
	}
	return release, nil
}

// readPinned returns a file of the release, only if its checksum is the pinned
// one. The bytes checked are the bytes later sent.
func readPinned(dir, name string, sums map[string]string) ([]byte, error) {
	refuse := func(err error) ([]byte, error) { return nil, fmt.Errorf("%w: %s: %w", ErrBuildRefused, name, err) }
	file, err := os.Open(filepath.Join(dir, name)) // #nosec G304 -- operator-configured directory and a pinned file name
	if err != nil {
		return refuse(err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return refuse(err)
	}
	if len(data) > maxFileBytes {
		return refuse(errors.New("larger than the limit of a release file"))
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != sums[name] {
		return refuse(errors.New("checksum differs from the pinned release"))
	}
	return data, nil
}

// counter counts what was read through it.
type counter struct {
	io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += int64(n)
	return n, err
}

// findProgram looks for the file name in archive and says where it lies.
func findProgram(archive []byte, name string) (build, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return build{}, err
	}
	// The tar reader takes whole blocks and nothing ahead, so after Next the
	// count is where the file starts.
	position := &counter{Reader: io.LimitReader(unzipped, maxBuildBytes)}
	files := tar.NewReader(position)
	for {
		header, err := files.Next()
		if err != nil {
			return build{}, fmt.Errorf("%s: %w", name, err)
		}
		if header.Name != name || header.Typeflag != tar.TypeReg {
			continue
		}
		found := build{archive: archive, offset: position.n, size: header.Size}
		hash := sha256.New()
		if _, err := io.Copy(hash, files); err != nil { // #nosec G110 -- limited above
			return build{}, err
		}
		found.sum = hex.EncodeToString(hash.Sum(nil))
		return found, nil
	}
}
