//go:build windows

package proxyguard

import (
	"golang.org/x/sys/windows"
)

// WaitForParentExit blocks with 0% CPU until parentPID terminates (including
// forced termination via Task Manager End Task / TerminateProcess).
func WaitForParentExit(parentPID int) error {
	if parentPID <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(parentPID))
	if err != nil {
		// Parent already exited or cannot be opened; proceed straight to check.
		return nil
	}
	defer windows.CloseHandle(h)
	_, err = windows.WaitForSingleObject(h, windows.INFINITE)
	return err
}
