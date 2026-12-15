//go:build unix

// Command fakeexecutor stands in for `machinarchy-agent exec --stdio` on test
// hosts. It verifies requests with the real protocol package and supervises
// real processes, but is not the agent's implementation: the agent repository
// tests that, and test/systemd runs the real build on Linux.
//
//nolint:errcheck // a test stand-in: what fails here shows in the state a test asserts on
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

const version = "v0.4.0"

// fingerprint stands for the state of every observed item.
var fingerprint = "sha256:" + strings.Repeat("0", 64)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Printf("machinarchy-agent %s (commit test, built test, protocol v%d)\n", version, agentv1.ProtocolVersion)
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "exec" {
		os.Exit(2)
	}
	flags := flag.NewFlagSet("exec", flag.ExitOnError)
	flags.Bool("stdio", false, "")
	hostID := flags.String("host-id", "", "")
	root := flags.String("state-root", "", "")
	supervise := flags.String("supervise", "", "")
	_ = flags.Parse(os.Args[2:])
	syscall.Umask(0o077)
	if *supervise != "" {
		superviseRun(*supervise)
		return
	}
	if *root == "" {
		*root = filepath.Join(os.Getenv("HOME"), ".local", "state", "machinarchy")
	}
	reply := handle(*hostID, *root)
	reply.ProtocolVersion, reply.ExecutorVersion = agentv1.ProtocolVersion, version
	framed, err := agentv1.EncodeExecReply(reply)
	if err != nil {
		os.Exit(1)
	}
	_, _ = os.Stdout.Write(framed)
}

func refusal(commandID, code string) *agentv1.ExecReply {
	return &agentv1.ExecReply{CommandID: commandID, Refusal: &agentv1.ExecRefusal{Code: code}}
}

func handle(hostID, root string) *agentv1.ExecReply {
	input, err := io.ReadAll(io.LimitReader(os.Stdin, agentv1.MaxCommandMessageBytes+1))
	if err != nil {
		return refusal("", agentv1.RefusalInvalidRequest)
	}
	key, envelope, err := agentv1.SplitExecInput(input)
	if err != nil {
		return refusal("", agentv1.RefusalInvalidRequest)
	}
	var request agentv1.ExecRequest
	if err := agentv1.Open(key, agentv1.KindExecRequest, envelope, agentv1.MaxCommandMessageBytes, &request); err != nil {
		if errors.Is(err, agentv1.ErrInvalidSignature) {
			return refusal("", agentv1.RefusalBadSignature)
		}
		return refusal("", agentv1.RefusalInvalidRequest)
	}
	id := request.CommandID
	if err := request.ValidateAt(hostID, time.Now()); err != nil {
		switch {
		case errors.Is(err, agentv1.ErrExecWrongHost):
			return refusal(id, agentv1.RefusalWrongTarget)
		case errors.Is(err, agentv1.ErrExecIssuedInFuture):
			return refusal(id, agentv1.RefusalClockSkew)
		}
		return refusal(id, agentv1.RefusalExpired)
	}
	ledger := filepath.Join(root, "exec", "ledger")
	if err := os.MkdirAll(ledger, 0o700); err != nil {
		return refusal(id, agentv1.RefusalUnavailable)
	}
	entry, err := os.OpenFile(filepath.Join(ledger, id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- a validated identifier
	if err != nil {
		return refusal(id, agentv1.RefusalReplayed)
	}
	_ = entry.Close()
	dir := filepath.Join(root, "exec", "targets", request.OperationID, request.TargetID)
	var reply *agentv1.ExecReply
	switch request.Action {
	case agentv1.ExecActionStatus:
		reply = status(dir, request.Status)
	case agentv1.ExecActionCancel:
		reply = cancel(dir)
	case agentv1.ExecActionCleanup:
		reply = cleanup(dir)
	default:
		reply = launch(dir, request.Launch)
	}
	reply.CommandID = id
	return reply
}

type spec struct {
	Argv           []string `json:"argv"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type exit struct {
	Code      int  `json:"code"`
	TimedOut  bool `json:"timed_out"`
	Cancelled bool `json:"cancelled"`
}

func launch(dir string, l *agentv1.ExecLaunch) *agentv1.ExecReply {
	switch l.Task {
	case agentv1.CapabilitySystemFacts:
		return facts()
	case agentv1.TaskConfigObserve:
		return observe(l.Input)
	}
	var input agentv1.ExecRunInput
	if l.Task != agentv1.TaskExecRun || agentv1.DecodeStrict(l.Input, &input) != nil || input.Validate() != nil {
		return refusal("", agentv1.RefusalUnknownTask)
	}
	if !l.Detach {
		return attached(spec{Argv: input.Argv, TimeoutSeconds: l.TimeoutSeconds})
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	reply := &agentv1.ExecReply{State: agentv1.ExecStateRunning, Supervisor: agentv1.ExecSupervisorSetsid}
	if err := os.Mkdir(dir, 0o700); err != nil {
		reply.Existing = true
		return reply
	}
	encoded, err := json.Marshal(spec{Argv: input.Argv, TimeoutSeconds: l.TimeoutSeconds})
	if err != nil || os.WriteFile(filepath.Join(dir, "spec"), encoded, 0o600) != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	self, err := os.Executable()
	if err != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	supervisor := exec.Command(self, "exec", "--supervise", dir) // #nosec G204 -- this binary
	supervisor.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := supervisor.Start(); err != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "pgid")); err == nil {
			break
		}
		if _, err := os.Stat(filepath.Join(dir, "exit")); err == nil {
			break
		}
	}
	return reply
}

// command prepares argv the way the executor runs it: no shell, the home
// directory, no standard input and a process group of its own.
func command(argv []string) *exec.Cmd {
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- running the request's program is the point
	cmd.Dir = os.Getenv("HOME")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// wait waits for a started command, stopping its group at the timeout.
func wait(cmd *exec.Cmd, seconds int) exit {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var result exit
	select {
	case <-done:
	case <-time.After(time.Duration(seconds) * time.Second):
		result.TimedOut = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
	result.Code = cmd.ProcessState.ExitCode()
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		result.Code = 128 + int(status.Signal())
	}
	return result
}

func attached(s spec) *agentv1.ExecReply {
	var stdout, stderr bytes.Buffer
	cmd := command(s.Argv)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	result := exit{Code: 127}
	if err := cmd.Start(); err != nil {
		stderr.WriteString(s.Argv[0] + ": not found\n")
	} else {
		result = wait(cmd, s.TimeoutSeconds)
	}
	stream := func(data []byte) *agentv1.ExecStream {
		out := &agentv1.ExecStream{Size: int64(len(data)), Data: data}
		if len(data) > agentv1.MaxExecAttachedStreamBytes {
			tail := agentv1.MaxExecAttachedStreamBytes - agentv1.ExecHeadBytes
			out.Data, out.Tail = data[:agentv1.ExecHeadBytes], data[len(data)-tail:]
			out.Dropped = int64(len(data) - agentv1.MaxExecAttachedStreamBytes)
		}
		return out
	}
	return &agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &result.Code, TimedOut: result.TimedOut,
		Stdout: stream(stdout.Bytes()), Stderr: stream(stderr.Bytes())}
}

func superviseRun(dir string) {
	var s spec
	raw, err := os.ReadFile(filepath.Join(dir, "spec")) // #nosec G304 -- the directory given at launch
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return
	}
	open := func(name string) *os.File {
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- fixed names
		if err != nil {
			os.Exit(1)
		}
		return file
	}
	cmd := command(s.Argv)
	stderr := open("stderr")
	cmd.Stdout, cmd.Stderr = open("stdout"), stderr
	result := exit{Code: 127}
	_ = os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	if err := cmd.Start(); err != nil {
		_, _ = stderr.WriteString(s.Argv[0] + ": not found\n")
	} else {
		_ = os.WriteFile(filepath.Join(dir, "pgid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
		result = wait(cmd, s.TimeoutSeconds)
	}
	_, err = os.Stat(filepath.Join(dir, "cancel"))
	result.Cancelled = err == nil
	encoded, _ := json.Marshal(result)
	temporary := filepath.Join(dir, "exit.tmp")
	if os.WriteFile(temporary, encoded, 0o600) == nil {
		_ = os.Rename(temporary, filepath.Join(dir, "exit"))
	}
}

func number(dir, name string) int {
	raw, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- fixed names
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	return n
}

func finished(dir string) (exit, bool) {
	var result exit
	raw, err := os.ReadFile(filepath.Join(dir, "exit")) // #nosec G304 -- fixed name
	return result, err == nil && json.Unmarshal(raw, &result) == nil
}

func state(dir string) (agentv1.ExecState, exit) {
	if _, err := os.Stat(dir); err != nil {
		return agentv1.ExecStateMissing, exit{}
	}
	result, done := finished(dir)
	if done {
		return agentv1.ExecStateExited, result
	}
	pid := number(dir, "pid")
	if pid == 0 || syscall.Kill(pid, 0) == nil {
		return agentv1.ExecStateRunning, result
	}
	if result, done = finished(dir); done {
		return agentv1.ExecStateExited, result
	}
	return agentv1.ExecStateLost, result
}

func status(dir string, query *agentv1.ExecStatusQuery) *agentv1.ExecReply {
	if query == nil {
		query = &agentv1.ExecStatusQuery{}
	}
	current, result := state(dir)
	reply := &agentv1.ExecReply{State: current}
	if current == agentv1.ExecStateMissing {
		return reply
	}
	if current == agentv1.ExecStateExited {
		reply.ExitCode, reply.TimedOut, reply.Cancelled = &result.Code, result.TimedOut, result.Cancelled
	}
	chunk := func(name string, from int64) *agentv1.ExecStream {
		data, _ := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- fixed names
		size := int64(len(data))
		from = min(from, size)
		if from >= agentv1.ExecHeadBytes && size-from > agentv1.ExecChunkBytes {
			from = size - agentv1.ExecChunkBytes
		}
		return &agentv1.ExecStream{Size: size, From: from, Data: data[from:min(from+agentv1.ExecChunkBytes, size)]}
	}
	reply.Stdout, reply.Stderr = chunk("stdout", query.StdoutFrom), chunk("stderr", query.StderrFrom)
	return reply
}

func cancel(dir string) *agentv1.ExecReply {
	if _, err := os.Stat(dir); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "cancel"), nil, 0o600)
		if group := number(dir, "pgid"); group > 0 {
			if current, _ := state(dir); current != agentv1.ExecStateExited {
				_ = syscall.Kill(-group, syscall.SIGKILL)
			}
		}
	}
	return &agentv1.ExecReply{Ack: agentv1.ExecAckSent}
}

func cleanup(dir string) *agentv1.ExecReply {
	if current, _ := state(dir); current == agentv1.ExecStateRunning {
		return &agentv1.ExecReply{Ack: agentv1.ExecAckBusy}
	}
	_ = os.RemoveAll(dir)
	return &agentv1.ExecReply{Ack: agentv1.ExecAckDone}
}

// facts reports this machine, in the shape the agent's system.facts has.
// observe reports every item as compliant without looking at the host, so that
// drift checks complete on a test host.
func observe(raw []byte) *agentv1.ExecReply {
	var input configv1.TaskInput
	if json.Unmarshal(raw, &input) != nil {
		return refusal("", agentv1.RefusalInvalidRequest)
	}
	var results configv1.TaskOutput
	for _, item := range input.Items {
		results.Items = append(results.Items, configv1.ItemResult{ID: item.ID, Type: item.Type,
			Status: configv1.StatusCompliant, Fingerprint: fingerprint})
	}
	output, err := json.Marshal(results)
	if err != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	return &agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: new(int), Output: output}
}

func facts() *agentv1.ExecReply {
	hostname, _ := os.Hostname()
	kernel, err := exec.Command("/usr/bin/uname", "-r").Output()
	if err != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	output, err := json.Marshal(agentv1.SystemFacts{CollectedAt: time.Now().UTC(), Hostname: hostname,
		OS:           agentv1.OperatingSystem{Platform: runtime.GOOS, Kernel: strings.TrimSpace(string(kernel))},
		Architecture: runtime.GOARCH, LogicalCPUs: runtime.NumCPU()})
	if err != nil {
		return refusal("", agentv1.RefusalUnavailable)
	}
	return &agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: new(int), Output: output}
}
