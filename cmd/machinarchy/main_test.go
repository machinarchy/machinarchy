package main

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const asCLI = "MACHINARCHY_TEST_AS_CLI"

// TestMain lets the test program stand in for the CLI.
func TestMain(m *testing.M) {
	if os.Getenv(asCLI) != "" {
		os.Exit(run())
	}
	os.Exit(m.Run())
}

// Ctrl+C ends a command that waits for the server, with the exit code for it.
func TestInterruptEndsWaiting(t *testing.T) {
	// A server that takes the connection and never answers.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	reached := make(chan net.Conn, 16)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			reached <- connection
		}
	}()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(self, "login", "http://"+listener.Addr().String(), "--request-timeout", "50s", "--with-token")
	command.Env = append(os.Environ(), asCLI+"=1", "MACHINARCHY_CONFIG="+filepath.Join(t.TempDir(), "config.yaml"))
	command.Stdin = strings.NewReader("token\n")
	var output strings.Builder
	command.Stdout, command.Stderr = &output, &output
	command.SysProcAttr = ownGroup()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = command.Process.Kill() }()
	select {
	case connection := <-reached:
		defer func() { _ = connection.Close() }()
	case <-time.After(20 * time.Second):
		t.Fatal("the CLI did not reach the server")
	}
	if err := interrupt(command.Process); err != nil {
		t.Fatal(err)
	}

	ended := make(chan error, 1)
	go func() { ended <- command.Wait() }()
	select {
	case err = <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the CLI still waits")
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != clierr.ExitInterrupted || !strings.Contains(output.String(), "Interrupted.") {
		t.Fatalf("err = %v, output:\n%s", err, output.String())
	}
}
