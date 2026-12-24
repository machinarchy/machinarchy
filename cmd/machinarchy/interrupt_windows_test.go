package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// ownGroup keeps the interrupt away from the test itself.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// interrupt sends Ctrl+Break: Windows cannot send Ctrl+C to one group, and Go
// makes the same signal of both.
func interrupt(process *os.Process) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(process.Pid))
}
