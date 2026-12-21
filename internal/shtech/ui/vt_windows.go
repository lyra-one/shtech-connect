//go:build windows

package ui

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const enableVirtualTerminalProcessing = 0x0004

func enableVT(f *os.File) bool {
	if f == nil {
		return false
	}
	handle := windows.Handle(f.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return false
	}
	if mode&enableVirtualTerminalProcessing != 0 {
		return true
	}
	if err := windows.SetConsoleMode(handle, mode|enableVirtualTerminalProcessing); err != nil {
		_ = syscall.Errno(0)
		return false
	}
	return true
}
