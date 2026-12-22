//go:build windows

package main

import (
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	procSetConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")
	consoleCloseOnce          sync.Once
	consoleCloseFn            func()
)

func consoleCtrlHandler(ctrlType uint32) uintptr {
	// CTRL_C_EVENT=0, CTRL_BREAK_EVENT=1, CTRL_CLOSE_EVENT=2, CTRL_LOGOFF_EVENT=5, CTRL_SHUTDOWN_EVENT=6
	switch ctrlType {
	case 0, 1, 2, 5, 6:
		consoleCloseOnce.Do(func() {
			if consoleCloseFn != nil {
				consoleCloseFn()
			}
		})
	}
	return 0
}

func installConsoleCloseHandler(onClose func()) {
	consoleCloseFn = onClose
	_, _, _ = procSetConsoleCtrlHandler.Call(syscall.NewCallback(consoleCtrlHandler), 1)
}
