//go:build !windows

package proxyguard

import (
	"os"
	"syscall"
	"time"
)

// WaitForParentExit blocks until parentPID terminates or reparents us.
func WaitForParentExit(parentPID int) error {
	if parentPID <= 1 {
		return nil
	}
	for {
		if os.Getppid() != parentPID {
			return nil
		}
		err := syscall.Kill(parentPID, 0)
		if err == syscall.ESRCH {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}
