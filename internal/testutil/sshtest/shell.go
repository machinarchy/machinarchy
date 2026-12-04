package sshtest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
)

// ShellExec returns an Options.ExecStreams that runs each command with a real
// shell, the way sshd runs it: `shell -c COMMAND`, with HOME set to home.
// Processes the command leaves running in the background (a detached runner)
// keep running after the session ends, as on a real host. An empty shell
// means /bin/sh.
func ShellExec(shell, home string) func(ctx context.Context, command string, stdout, stderr io.Writer) int {
	if shell == "" {
		shell = "/bin/sh"
	}
	return func(ctx context.Context, command string, stdout, stderr io.Writer) int {
		cmd := exec.CommandContext(ctx, shell, "-c", command) // #nosec G204 -- test server executing the test's own command
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		cmd.Dir = home
		cmd.Stdout, cmd.Stderr = stdout, stderr
		// The session channel is the command's standard input. A pipe keeps Run
		// from waiting for a client that never closes it.
		if input, ok := stdout.(io.Reader); ok {
			pipe, err := cmd.StdinPipe()
			if err != nil {
				return 255
			}
			go func() {
				// The command may exit without reading everything.
				if _, err := io.Copy(pipe, input); err != nil {
					slog.Debug("copy SSH standard input", "error", err)
				}
				if err := pipe.Close(); err != nil {
					slog.Debug("close command standard input", "error", err)
				}
			}()
		}
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return 0
		case errors.As(err, &exit) && exit.ExitCode() >= 0:
			return exit.ExitCode()
		default:
			return 255
		}
	}
}
