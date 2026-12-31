package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	project = "machinarchy"
	// service names of the Compose file.
	serverService = "machinarchy"
	proxyService  = "caddy"
)

// volumes are what a server leaves behind, with the names Compose gives them.
var volumes = []string{project + "_data", project + "_caddy"}

// minCompose is the oldest Compose that knows `content` in configs.
var minCompose = [3]int{2, 23, 1}

// docker starts the docker program with fixed arguments and no shell. ADR-120
// §2 lists what it may run; nothing here removes a container, volume or image.
type docker struct {
	path string
	// dir is the folder of the server.
	dir string
	// progress receives what docker says while it works.
	progress io.Writer
}

func findDocker(dir string, progress io.Writer) (docker, error) {
	path, err := exec.LookPath("docker")
	if err != nil {
		return docker{}, clierr.Detailed(clierr.ExitFailure, errors.New("docker is not installed on this computer"),
			"the server runs in containers, and this command does not install Docker",
			"Install it, then run the same command again: https://docs.docker.com/get-docker/")
	}

	return docker{path: path, dir: dir, progress: progress}, nil
}

func (d docker) command(ctx context.Context, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, d.path, args...) // #nosec G204 -- docker with fixed arguments, no shell
	command.Env = dockerEnvironment(os.Environ())
	// Let docker clean up after Ctrl-C.
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = 15 * time.Second

	return command
}

// dockerEnvironment leaves out what would change the server behind the back of
// its files: Compose prefers a variable to the same name in .env, and
// COMPOSE_* can name other files or another project. The CLI's own variables
// may hold a token, which docker does not need.
func dockerEnvironment(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		return strings.HasPrefix(entry, "INSTALL_") || strings.HasPrefix(entry, "COMPOSE_") || strings.HasPrefix(entry, "MACHINARCHY_")
	})
}

// dockerError is what docker said on stderr when it failed. As a message it is
// one line and only the end of it.
type dockerError struct{ said string }

func (e *dockerError) Error() string { return lastPart(sanitize.Line(e.said), 800) }

// output runs docker and returns what it printed. The error is a dockerError
// when docker said something on stderr.
func (d docker) output(ctx context.Context, command *exec.Cmd) (string, error) {
	var out, stderr bytes.Buffer
	command.Stdout, command.Stderr = &out, &stderr
	err := command.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return "", &dockerError{said: message}
		}

		return "", err
	}

	return strings.TrimSpace(out.String()), nil
}

// lastPart keeps the end of a long message: docker says what went wrong last.
func lastPart(message string, limit int) string {
	if runes := []rune(message); len(runes) > limit {
		return "..." + string(runes[len(runes)-limit:])
	}

	return message
}

// ready checks that Docker is on this computer, runs, and has a Compose that
// can read the files.
func (d docker) ready(ctx context.Context) error {
	// Before anything is asked of a server: this reads only the settings of
	// the docker program.
	endpoint, err := d.output(ctx, d.command(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}"))
	if err != nil {
		return dockerFailed(ctx, "docker does not say which Docker it uses", err, "Check that `docker version` works, then run the same command again.")
	}
	if !strings.HasPrefix(endpoint, "unix://") && !strings.HasPrefix(endpoint, "npipe://") {
		return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("docker is set to another computer (%s)", sanitize.Bounded(sanitize.Line(endpoint), 100)),
			"the server would start there and not here", "Run this command on that computer, or go back to the local Docker:\n  unset DOCKER_HOST DOCKER_CONTEXT\n  docker context use default")
	}
	if _, err := d.output(ctx, d.command(ctx, "version", "--format", "{{.Server.Version}}")); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "permission denied") {
			return dockerFailed(ctx, "you may not use Docker on this computer", err,
				"Add your user to the group docker and sign in again: https://docs.docker.com/engine/install/linux-postinstall/")
		}

		return dockerFailed(ctx, "Docker is installed but does not run", err, "Start Docker, then run the same command again.")
	}
	const update = "Install or update Docker Compose, then run the same command again: https://docs.docker.com/compose/install/"
	version, err := d.output(ctx, d.command(ctx, "compose", "version", "--short"))
	if err != nil {
		return dockerFailed(ctx, "Docker Compose is not installed", err, update)
	}
	if olderThan(version, minCompose) {
		return clierr.Newf(clierr.ExitFailure, update, "Docker Compose %s is too old; the server needs %d.%d.%d or later",
			sanitize.Bounded(sanitize.Line(version), 40), minCompose[0], minCompose[1], minCompose[2])
	}

	return nil
}

func dockerFailed(ctx context.Context, what string, err error, next string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	return clierr.Detailed(clierr.ExitFailure, errors.New(what), err.Error(), next)
}

var versionNumbers = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})(?:\.(\d{1,6}))?`)

// olderThan compares a version such as v2.23.1-desktop.1. One it cannot read is
// not older: Compose itself will say what is wrong.
func olderThan(version string, minimum [3]int) bool {
	match := versionNumbers.FindStringSubmatch(version)
	if match == nil {
		return false
	}
	for i, want := range minimum {
		have, err := strconv.Atoi(match[i+1])
		if err != nil {
			have = 0 // no patch number
		}
		if have != want {
			return have < want
		}
	}

	return false
}

// existingVolume returns the name of a volume that an earlier server left, or
// "".
func (d docker) existingVolume(ctx context.Context) (string, error) {
	list, err := d.output(ctx, d.command(ctx, "volume", "ls", "--quiet"))
	if err != nil {
		return "", dockerFailed(ctx, "docker does not list its volumes", err, "Check that `docker volume ls` works.")
	}
	for _, name := range strings.Fields(list) {
		if slices.Contains(volumes, name) {
			return name, nil
		}
	}

	return "", nil
}

// composeCommand is `docker compose` for the server in d.dir, with the files
// that a plain `docker compose` there would take. first adds the files of the
// first start.
func (d docker) composeCommand(ctx context.Context, first bool, args ...string) *exec.Cmd {
	base := []string{"compose", "--project-name", project, "--env-file", secretsFile}
	if first {
		base = append(base, "--env-file", ownerFile)
	}
	base = append(base, "--file", composeFile)
	if _, err := os.Stat(filepath.Join(d.dir, overrideFile)); err == nil {
		base = append(base, "--file", overrideFile)
	}
	if first {
		base = append(base, "--file", firstStartFile)
	}
	command := d.command(ctx, append(base, args...)...)
	command.Dir = d.dir

	return command
}

// show runs a command that takes long and lets the person watch it.
func (d docker) show(ctx context.Context, command *exec.Cmd) error {
	command.Stdout, command.Stderr = d.progress, d.progress
	err := command.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	return err
}
