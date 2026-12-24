//go:build windows

package installer

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	wmSettingChange = 0x001A
	hwndBroadcast   = 0xFFFF
	smtoAbortIfHung = 0x0002
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
)

func isNonLocalDriveOS(path string) (bool, string) {
	if strings.HasPrefix(path, `\\`) {
		return true, "network UNC path"
	}
	if len(path) < 2 || path[1] != ':' {
		return false, ""
	}
	root := path[:2] + `\`
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return false, ""
	}
	switch windows.GetDriveType(rootPtr) {
	case windows.DRIVE_REMOVABLE:
		return true, "removable drive"
	case windows.DRIVE_REMOTE:
		return true, "network drive"
	case windows.DRIVE_CDROM:
		return true, "optical drive"
	case windows.DRIVE_RAMDISK:
		return true, "RAM disk"
	default:
		return false, ""
	}
}

func broadcastEnvironmentChange() {
	envPtr, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	var result uintptr
	_, _, _ = procSendMessageTimeoutW.Call(
		hwndBroadcast,
		wmSettingChange,
		0,
		uintptr(unsafe.Pointer(envPtr)),
		smtoAbortIfHung,
		2000,
		uintptr(unsafe.Pointer(&result)),
	)
}

func isDirInUserPathOS(dir string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	raw, _, err := k.GetStringValue("Path")
	if err != nil {
		return false
	}
	_, changed := MergeWindowsPath(raw, dir)
	return !changed
}

func addDirToUserPathOS(dir string) (bool, string, error) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, "", err
	}
	defer k.Close()

	// Read raw value without expanding so %USERPROFILE% / %LOCALAPPDATA% stay intact.
	raw, valType, err := k.GetStringValue("Path")
	present := err == nil
	if err != nil && err != registry.ErrNotExist {
		return false, "", err
	}
	updated, changed := MergeWindowsPath(raw, dir)
	if !changed {
		return false, "目录已在当前用户 PATH 中（如当前窗口仍不可用，请新开 PowerShell 窗口）", nil
	}
	if !present || valType == registry.EXPAND_SZ || strings.Contains(updated, "%") {
		err = k.SetExpandStringValue("Path", updated)
	} else {
		err = k.SetStringValue("Path", updated)
	}
	if err != nil {
		return false, "", fmt.Errorf("write HKCU\\Environment\\Path: %w", err)
	}
	broadcastEnvironmentChange()
	return true, "已加入当前用户 PATH，新开 PowerShell 窗口后即可直接运行 shtech-connect", nil
}

func removeDirFromUserPathOS(dir string) (bool, string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		if err == registry.ErrNotExist {
			return false, "", nil
		}
		return false, "", err
	}
	defer k.Close()

	raw, valType, err := k.GetStringValue("Path")
	if err != nil {
		if err == registry.ErrNotExist {
			return false, "", nil
		}
		return false, "", err
	}
	updated, changed := RemoveWindowsPath(raw, dir)
	if !changed {
		return false, "", nil
	}
	if valType == registry.EXPAND_SZ || strings.Contains(updated, "%") {
		err = k.SetExpandStringValue("Path", updated)
	} else {
		err = k.SetStringValue("Path", updated)
	}
	if err != nil {
		return false, "", fmt.Errorf("write HKCU\\Environment\\Path: %w", err)
	}
	broadcastEnvironmentChange()
	return true, "已从当前用户 PATH 移除，新开 PowerShell 窗口后生效", nil
}
