// Package shell writes commands that a person can paste into the shell of this
// computer: a POSIX shell, or PowerShell on Windows. A command for a managed
// Linux host is always POSIX and does not belong here.
package shell

import (
	"runtime"
	"strconv"
	"strings"
)

// PowerShell says that this computer's shell is PowerShell.
const PowerShell = runtime.GOOS == "windows"

// QuotePowerShell writes one argument so that PowerShell passes it on as it is,
// in single quotes when it holds anything PowerShell would act on.
//
// A double quote gets a backslash, which Windows PowerShell 5.1 needs: without
// it the rest of the value could become arguments of its own. PowerShell 7.3
// and later passes the backslash on as well, so such a value has to be typed by
// hand there. No spelling is right for both.
//
// For a value that 5.1 would split whatever the spelling, the result is
// NotQuotable, which PowerShell refuses to run.
func QuotePowerShell(arg string) string {
	if plainPowerShell(arg) {
		return arg
	}
	if splitByPowerShell(arg) {
		return NotQuotable
	}

	var b strings.Builder
	b.WriteByte('\'')
	backslashes := 0
	for _, r := range arg {
		switch r {
		case '\\':
			backslashes++
		case '"':
			// The backslashes before a quote count double.
			b.WriteString(strings.Repeat(`\`, backslashes+1))
			backslashes = 0
		case '\'', '\u2018', '\u2019', '\u201a', '\u201b':
			// PowerShell ends the text at a typographic quote too.
			b.WriteRune(r)
			backslashes = 0
		default:
			backslashes = 0
		}
		b.WriteRune(r)
	}
	b.WriteByte('\'')

	return b.String()
}

// NotQuotable stands for a value that has to be typed by hand. PowerShell
// reserves "<", so a command that holds it stops before anything runs.
const NotQuotable = "<VALUE>"

// splitByPowerShell says that Windows PowerShell 5.1 would make several
// arguments of one. It puts an argument in double quotes only when a space
// follows an even number of double quotes, and counts those with a backslash
// too. A quote more or less moves the count and the protection together, so
// no spelling helps when every space follows an odd number.
func splitByPowerShell(arg string) bool {
	quotes, split := 0, false
	for _, r := range arg {
		switch r {
		case '"':
			quotes++
		case ' ', '\t', '\r', '\n':
			if quotes%2 == 0 {
				return false
			}
			// Programs split their command line at these two only.
			split = split || r == ' ' || r == '\t'
		}
	}

	return split
}

func plainPowerShell(arg string) bool {
	if arg == "" {
		return false
	}
	for _, r := range arg {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune(`_-./\:=+%`, r) {
			return false
		}
	}

	// PowerShell splits a word such as -a.b in two.
	return arg[0] != '-' || !strings.ContainsAny(arg, ".:")
}

// Pipe is a command that reads the values of environment variables from
// standard input, one on each line, so that no secret is an argument.
func Pipe(command string, variables ...string) string {
	return pipe(PowerShell, command, variables)
}

func pipe(powerShell bool, command string, variables []string) string {
	values := make([]string, len(variables))
	if powerShell {
		for i, name := range variables {
			values[i] = "$env:" + name
		}

		return strings.Join(values, ", ") + " | " + command
	}

	format := "%s"
	if len(variables) > 1 {
		format = strings.Repeat(`%s\n`, len(variables))
	}
	for i, name := range variables {
		values[i] = `"$` + name + `"`
	}

	return "printf '" + format + "' " + strings.Join(values, " ") + " | " + command
}

// Move is the command that renames a file.
func Move(from, to string) string { return move(PowerShell, from, to) }

func move(powerShell bool, from, to string) string {
	if powerShell {
		return "Move-Item -LiteralPath " + QuotePowerShell(from) + " -Destination " + QuotePowerShell(to)
	}

	return "mv " + strconv.Quote(from) + " " + strconv.Quote(to)
}
