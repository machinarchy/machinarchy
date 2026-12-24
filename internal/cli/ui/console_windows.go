package ui

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// escapes reports whether a console acts on escape codes, and turns that on
// where it is off. A console from before Windows 10 cannot, and shows them as
// text.
func escapes(file *os.File) bool {
	console := windows.Handle(file.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(console, &mode); err != nil {
		return false
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}

	return windows.SetConsoleMode(console, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}

// consoleUnicode reports whether symbols written to w come out as symbols.
func consoleUnicode(getenv func(string) string, w io.Writer) bool {
	if _, ok := w.(*os.File); !ok {
		return false
	}
	codePage, err := windows.GetConsoleOutputCP()
	if err != nil {
		codePage = 0
	}

	return windowsUnicode(getenv, IsTerminal(w), codePage)
}
