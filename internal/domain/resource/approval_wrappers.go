package resource

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// A program such as sudo or timeout starts another one, so an approval program
// list has to look behind it. Where it cannot be told which program that is,
// the answer is "hidden" and the run waits. This reads only the options it
// knows: an unknown one might take a value, which would then pass for the
// program. It is not a sandbox: a script or a program that is not named here
// can still start anything. See ADR-066.
//
// The hint "Careful" of the CLI and the web UI (caution.json) looks behind
// wrappers too, but guesses where this may not.

// wrapperOptions are the options one wrapper takes before what it starts.
type wrapperOptions struct {
	flags, valued     string   // one-letter options without and with a value
	longFlags, longed []string // long options without and with a value
	shell             []string // options that hand the command to a shell
	assignments       bool     // NAME=value may stand before the program
	operands          int      // words of the wrapper's own before the program
}

var wrappers = map[string]wrapperOptions{
	"sudo": {flags: "AbBEHiklKnNPSsvV", valued: "CDgpRrtTUu", assignments: true,
		longFlags: []string{"askpass", "background", "bell", "preserve-env", "set-home", "login", "reset-timestamp", "remove-timestamp", "list", "non-interactive", "no-update", "preserve-groups", "stdin", "shell", "validate", "version"},
		longed:    []string{"close-from", "chdir", "group", "host", "prompt", "chroot", "role", "type", "command-timeout", "other-user", "user"},
		shell:     []string{"-i", "-s", "--login", "--shell"}},
	"doas": {flags: "Lns", valued: "aCu", shell: []string{"-s"}},
	"env": {flags: "0iv", valued: "uC", assignments: true,
		longFlags: []string{"ignore-environment", "null", "debug"},
		longed:    []string{"unset", "chdir"}},
	"nice": {valued: "n", longed: []string{"adjustment"}},
	"ionice": {flags: "t", valued: "cnpPu",
		longFlags: []string{"ignore"},
		longed:    []string{"class", "classdata", "pid", "pgid", "uid"}},
	"timeout": {flags: "fpv", valued: "ks", operands: 1,
		longFlags: []string{"foreground", "preserve-status", "verbose"},
		longed:    []string{"kill-after", "signal"}},
	"nohup":  {},
	"setsid": {flags: "cfw", longFlags: []string{"ctty", "fork", "wait"}},
	"time": {flags: "apqv", valued: "fo",
		longFlags: []string{"append", "portability", "quiet", "verbose"},
		longed:    []string{"format", "output"}},
	"xargs": {flags: "0oprtx", valued: "adEILnPs",
		longFlags: []string{"null", "open-tty", "interactive", "no-run-if-empty", "verbose", "exit"},
		// Not --max-lines: its value is optional and only ever attached, so the
		// next word is the program. Bare or attached it counts as unknown.
		longed: []string{"arg-file", "delimiter", "max-args", "max-procs", "max-chars", "process-slot-var"}},
	"systemd-run": {flags: "dGPqrStT", valued: "EHMpu",
		longFlags: []string{"scope", "user", "system", "wait", "pipe", "pty", "quiet", "collect", "no-block", "remain-after-exit", "same-dir", "send-sighup", "slice-inherit", "no-ask-password", "shell"},
		longed:    []string{"unit", "property", "uid", "gid", "setenv", "description", "slice", "working-directory", "service-type", "machine", "host", "nice", "on-active", "on-boot", "on-startup", "on-unit-active", "on-unit-inactive", "on-calendar", "timer-property", "path-property", "socket-property"},
		shell:     []string{"-S", "--shell"}},
	"busybox": {},
}

var (
	shellString = regexp.MustCompile(`^(-[A-Za-z]*c[A-Za-z]*|--command(=.*)?)$`)
	// fish takes the text attached to the option, and has a second one.
	fishString = regexp.MustCompile(`(?s)^(-[cC]|--(init-)?command)`)
	// execProperty is a unit property of systemd-run that starts a program.
	execProperty = regexp.MustCompile(`^(-[A-Za-z]*p|--[a-z-]*property=)?Exec[A-Za-z]*=`)
	niceStep     = regexp.MustCompile(`^-[-+]?\d+$`)
	shells       = []string{"sh", "bash", "rbash", "dash", "zsh", "ksh", "ash", "hush", "csh", "tcsh"}
)

// programsOf are the names a command line starts: its first word, then what
// stands behind each wrapper, each also as its base name. hidden says that
// something is started which cannot be named: the text of `sh -c`, or what
// follows an option nobody here knows.
func programsOf(argv []string) (names []string, hidden bool) {
	// fed says an xargs adds words from its input to what stands behind it, so
	// a wrapper or shell there can be given its program from that input.
	fed := false
	for len(argv) > 0 {
		name := path.Base(argv[0])
		names = append(names, argv[0], name)
		args := argv[1:]
		switch {
		case name == "fish":
			return names, fed || slices.ContainsFunc(args, func(arg string) bool { return fishString.MatchString(arg) || shellString.MatchString(arg) })
		case slices.Contains(shells, name):
			return names, fed || slices.ContainsFunc(args, shellString.MatchString)
		case name == "su" || name == "runuser":
			return names, fed || !onlyNamesAUser(args)
		}
		options, wraps := wrappers[name]
		if !wraps {
			return names, false
		}
		rest, hidden := options.behind(args)
		if hidden || (len(rest) == 0 && fed) {
			return names, true
		}
		// systemd puts variables into the command, and a property can name
		// a program of its own.
		if name == "systemd-run" && (slices.ContainsFunc(args, execProperty.MatchString) ||
			slices.ContainsFunc(rest, func(word string) bool { return strings.Contains(word, "$") })) {
			return names, true
		}
		fed = fed || (name == "xargs" && len(rest) > 0)
		argv = rest
	}
	return names, false
}

// onlyNamesAUser says su is given nothing but whom to become: anything else
// can be a command for a shell, or the shell to run.
func onlyNamesAUser(args []string) bool {
	users := 0
	for _, arg := range args {
		switch {
		case arg == "-" || arg == "-l" || arg == "--login":
		case strings.HasPrefix(arg, "-"):
			return false
		default:
			users++
		}
	}
	return users <= 1
}

// behind is what the wrapper starts with args, empty when it starts nothing.
func (w wrapperOptions) behind(args []string) (program []string, hidden bool) {
	at, shell, replaced := 0, false, ""
	for at < len(args) {
		arg := args[at]
		if arg == "--" {
			at++
			// env reads "-" and NAME=value also after it.
			if w.assignments && at < len(args) && args[at] == "-" {
				at++
			}
			for w.assignments && at < len(args) && strings.Contains(args[at], "=") {
				at++
			}
			break
		}
		if w.assignments && !strings.HasPrefix(arg, "-") && strings.Contains(arg, "=") {
			at++
			continue
		}
		// A lone "-" is env's and su's "start clean".
		if arg == "-" && w.assignments {
			at++
			continue
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			break
		}
		if long, isLong := strings.CutPrefix(arg, "--"); isLong {
			option, _, attached := strings.Cut(long, "=")
			switch {
			case slices.Contains(w.longFlags, option):
			case slices.Contains(w.longed, option):
				if !attached {
					at++
				}
			default:
				return nil, true
			}
			shell = shell || slices.Contains(w.shell, "--"+option)
			at++
			continue
		}
		if w.valued == "n" && niceStep.MatchString(arg) {
			at++
			continue
		}
		for i := 1; i < len(arg); i++ {
			letter := arg[i : i+1]
			shell = shell || slices.Contains(w.shell, "-"+letter)
			if strings.Contains(w.flags, letter) {
				continue
			}
			// An unknown letter.
			if !strings.Contains(w.valued, letter) {
				return nil, true
			}
			value := arg[i+1:]
			if value == "" {
				at++
				if at < len(args) {
					value = args[at]
				}
			}
			// -I of xargs names the text that input replaces.
			if letter == "I" {
				replaced = value
			}
			break
		}
		at++
	}
	// sudo and doas give a shell the command with "$" left in it, so what it
	// starts cannot be told from the words.
	if shell {
		return nil, true
	}
	at += w.operands
	if at >= len(args) {
		return nil, false
	}
	program = args[at:]
	// The text that input replaces may stand for the program itself, or for
	// one further on when what starts here is a wrapper too.
	if replaced != "" {
		words := program[:1]
		if _, wraps := wrappers[path.Base(program[0])]; wraps {
			words = program
		}
		if slices.ContainsFunc(words, func(w string) bool { return strings.Contains(w, replaced) }) {
			return nil, true
		}
	}
	return program, false
}
