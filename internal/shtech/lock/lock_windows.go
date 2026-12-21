//go:build windows

package lock

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type FileLock struct {
	file *os.File
}

func Acquire(path string) (*FileLock, bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	var ol windows.Overlapped
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
	if err != nil {
		_ = f.Close()
		if err == windows.ERROR_LOCK_VIOLATION {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("LockFileEx %s: %w", path, err)
	}
	return &FileLock{file: f}, true, nil
}

func (l *FileLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &ol)
	_ = l.file.Close()
	l.file = nil
}
