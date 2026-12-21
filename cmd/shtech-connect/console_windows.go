//go:build windows

package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
)

// ownsStandaloneConsole reports whether this process is the sole process
// attached to its console (e.g. double-clicked in Explorer), where exiting
// immediately would close the window before the user can read the error.
func ownsStandaloneConsole() bool {
	if os.Getenv("SHTECH_NO_PAUSE") != "" || !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	var pids [2]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n == 1
}
