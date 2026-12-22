//go:build windows

package autostart

import (
	"fmt"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName  = "ShanghaiTech-ShtechConnect"
)

func enableOS(exePath string, proxyMode config.ProxyMode) (Status, error) {
	// Starts in default detached mode (no persistent console window) and suppresses pause on exit.
	cmd := fmt.Sprintf(`"%s" start --proxy %s --no-pause`, exePath, proxyMode)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return Status{}, err
	}
	defer k.Close()
	if err := k.SetStringValue(valueName, cmd); err != nil {
		return Status{}, err
	}
	return Status{Enabled: true, Target: `HKCU\` + runKeyPath + `\` + valueName, Command: cmd}, nil
}

func disableOS() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		if err == registry.ErrNotExist {
			return false, nil
		}
		return false, err
	}
	defer k.Close()
	if err := k.DeleteValue(valueName); err != nil {
		if err == registry.ErrNotExist {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func statusOS() (Status, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		if err == registry.ErrNotExist {
			return Status{Enabled: false}, nil
		}
		return Status{}, err
	}
	defer k.Close()
	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		if err == registry.ErrNotExist {
			return Status{Enabled: false}, nil
		}
		return Status{}, err
	}
	return Status{Enabled: true, Target: `HKCU\` + runKeyPath + `\` + valueName, Command: val}, nil
}
