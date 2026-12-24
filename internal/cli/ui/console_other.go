//go:build !windows

package ui

import (
	"io"
	"os"
)

// escapes reports whether a terminal acts on escape codes. Here all do.
func escapes(*os.File) bool { return true }

// consoleUnicode is for a system without locale variables, which is Windows.
func consoleUnicode(func(string) string, io.Writer) bool { return false }
