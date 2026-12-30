// Package executor puts the pinned machinarchy-agent build on SSH hosts and
// checks it there (ADR-075 §2).
package executor

import (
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
	"strings"
)

// pins are the release checksums.txt lines of the pinned agent release. The
// image build downloads exactly these files (Dockerfile).
//
//go:embed checksums.txt
var pins string

// maxBuildBytes bounds one executor binary.
const maxBuildBytes = 64 << 20

var pinLine = regexp.MustCompile(`^([0-9a-f]{64})  (machinarchy-agent_v([0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4})_linux_(amd64|arm64))$`)

// ErrBuildRefused means an executor build is missing or is not the pinned one.
var ErrBuildRefused = errors.New("executor build refused")

type build struct {
	sum        string
	compressed []byte
}

// Release is the verified builds of one executor version, one per platform.
type Release struct {
	Version string
	builds  map[string]build // by architecture
}

// PinnedVersion is the agent release this server is built to carry, without a
// "v"; "" if the checksum list is not readable.
func PinnedVersion() string {
	first, _, _ := strings.Cut(strings.TrimSpace(pins), "\n")
	if match := pinLine.FindStringSubmatch(first); match != nil {
		return match[3]
	}
	return ""
}

// Load reads the pinned builds from dir. Any build that is missing or whose
// checksum differs from the pinned one refuses the whole release.
func Load(dir string) (*Release, error) { return LoadPinned(dir, pins) }

// LoadPinned is Load with another checksum list, for tests.
func LoadPinned(dir, checksums string) (*Release, error) {
	release := &Release{builds: map[string]build{}}
	for _, line := range strings.Split(strings.TrimSpace(checksums), "\n") {
		match := pinLine.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("%w: invalid checksum line", ErrBuildRefused)
		}
		sum, name, version, arch := match[1], match[2], match[3], match[4]
		if release.Version != "" && release.Version != version {
			return nil, fmt.Errorf("%w: checksums name more than one version", ErrBuildRefused)
		}
		release.Version = version
		compressed, err := readBuild(filepath.Join(dir, name), sum)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrBuildRefused, name, err)
		}
		release.builds[arch] = build{sum: sum, compressed: compressed}
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if _, ok := release.builds[arch]; !ok {
			return nil, fmt.Errorf("%w: no pinned linux %s build", ErrBuildRefused, arch)
		}
	}
	return release, nil
}

// readBuild returns the file gzipped, only if its checksum is sum. The bytes
// checked are the bytes later uploaded.
func readBuild(path, sum string) ([]byte, error) {
	file, err := os.Open(path) // #nosec G304 -- operator-configured directory and a pinned file name
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(writer, hash), io.LimitReader(file, maxBuildBytes+1))
	if err != nil {
		return nil, err
	}
	if n > maxBuildBytes {
		return nil, errors.New("larger than the build limit")
	}
	if hex.EncodeToString(hash.Sum(nil)) != sum {
		return nil, errors.New("checksum differs from the pinned release")
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
