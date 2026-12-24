//go:build !windows

package main

import (
	"os"
	"syscall"
)

func ownGroup() *syscall.SysProcAttr { return nil }

func interrupt(process *os.Process) error { return process.Signal(os.Interrupt) }
