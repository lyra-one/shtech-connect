//go:build windows

package sysproxy

import (
	"encoding/json"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
)

const inetSettingsPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

var (
	wininet               = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOption = wininet.NewProc("InternetSetOptionW")
)

type rawRegEntry struct {
	Present bool   `json:"present"`
	Type    uint32 `json:"type,omitempty"`
	DWord   uint32 `json:"dword,omitempty"`
	Str     string `json:"str,omitempty"`
}

type winSnapshot struct {
	ProxyEnable   rawRegEntry `json:"proxy_enable"`
	ProxyServer   rawRegEntry `json:"proxy_server"`
	ProxyOverride rawRegEntry `json:"proxy_override"`
	AutoConfigURL rawRegEntry `json:"auto_config_url"`
}

func notifyWinINet() {
	_, _, _ = procInternetSetOption.Call(0, 39, 0, 0) // INTERNET_OPTION_SETTINGS_CHANGED
	_, _, _ = procInternetSetOption.Call(0, 37, 0, 0) // INTERNET_OPTION_REFRESH
}

func readSnapshot() (winSnapshot, error) {
	var snap winSnapshot
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return snap, err
	}
	defer k.Close()
	if v, t, err := k.GetIntegerValue("ProxyEnable"); err == nil {
		snap.ProxyEnable = rawRegEntry{Present: true, Type: t, DWord: uint32(v)}
	}
	if v, t, err := k.GetStringValue("ProxyServer"); err == nil {
		snap.ProxyServer = rawRegEntry{Present: true, Type: t, Str: v}
	}
	if v, t, err := k.GetStringValue("ProxyOverride"); err == nil {
		snap.ProxyOverride = rawRegEntry{Present: true, Type: t, Str: v}
	}
	if v, t, err := k.GetStringValue("AutoConfigURL"); err == nil {
		snap.AutoConfigURL = rawRegEntry{Present: true, Type: t, Str: v}
	}
	return snap, nil
}

func writeEntry(k registry.Key, name string, e rawRegEntry) error {
	if !e.Present {
		if err := k.DeleteValue(name); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	if name == "ProxyEnable" {
		return k.SetDWordValue(name, e.DWord)
	}
	return k.SetStringValue(name, e.Str)
}

func currentOS() (State, error) {
	snap, err := readSnapshot()
	if err != nil {
		return State{}, err
	}
	return State{
		Enabled:       snap.ProxyEnable.Present && snap.ProxyEnable.DWord == 1,
		Server:        snap.ProxyServer.Str,
		Override:      snap.ProxyOverride.Str,
		AutoConfigURL: snap.AutoConfigURL.Str,
	}, nil
}

func applyOS(prevFile, httpBind, bypass string) (bool, State, error) {
	snap, err := readSnapshot()
	if err != nil {
		return false, State{}, err
	}
	prev := State{
		Enabled:       snap.ProxyEnable.Present && snap.ProxyEnable.DWord == 1,
		Server:        snap.ProxyServer.Str,
		Override:      snap.ProxyOverride.Str,
		AutoConfigURL: snap.AutoConfigURL.Str,
	}
	if _, err := os.Stat(prevFile); os.IsNotExist(err) {
		raw, _ := json.Marshal(snap)
		if err := config.WriteFileAtomic(prevFile, raw, 0o600); err != nil {
			return false, prev, err
		}
	}
	if prev.Enabled && prev.Server == httpBind && prev.Override == bypass && prev.AutoConfigURL == "" {
		return false, prev, nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return false, prev, err
	}
	defer k.Close()
	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return false, prev, err
	}
	if err := k.SetStringValue("ProxyServer", httpBind); err != nil {
		return false, prev, err
	}
	if err := k.SetStringValue("ProxyOverride", bypass); err != nil {
		return false, prev, err
	}
	if err := k.DeleteValue("AutoConfigURL"); err != nil && err != registry.ErrNotExist {
		return false, prev, err
	}
	notifyWinINet()
	return true, prev, nil
}

func applyPACOS(prevFile, pacURL string) (bool, State, error) {
	snap, err := readSnapshot()
	if err != nil {
		return false, State{}, err
	}
	prev := State{
		Enabled:       snap.ProxyEnable.Present && snap.ProxyEnable.DWord == 1,
		Server:        snap.ProxyServer.Str,
		Override:      snap.ProxyOverride.Str,
		AutoConfigURL: snap.AutoConfigURL.Str,
	}
	if _, err := os.Stat(prevFile); os.IsNotExist(err) {
		raw, _ := json.Marshal(snap)
		if err := config.WriteFileAtomic(prevFile, raw, 0o600); err != nil {
			return false, prev, err
		}
	}
	if !prev.Enabled && prev.AutoConfigURL == pacURL {
		return false, prev, nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return false, prev, err
	}
	defer k.Close()
	if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
		return false, prev, err
	}
	if err := k.SetStringValue("AutoConfigURL", pacURL); err != nil {
		return false, prev, err
	}
	notifyWinINet()
	return true, prev, nil
}

func restoreOS(prevFile string) (bool, error) {
	raw, err := os.ReadFile(prevFile)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	var snap winSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		backup := config.MoveAsideCorrupt(prevFile)
		return false, fmt.Errorf("corrupt prev-proxy backup moved aside (%s): %w", backup, err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	if err := writeEntry(k, "ProxyEnable", snap.ProxyEnable); err != nil {
		return false, err
	}
	if err := writeEntry(k, "ProxyServer", snap.ProxyServer); err != nil {
		return false, err
	}
	if err := writeEntry(k, "ProxyOverride", snap.ProxyOverride); err != nil {
		return false, err
	}
	if err := writeEntry(k, "AutoConfigURL", snap.AutoConfigURL); err != nil {
		return false, err
	}
	notifyWinINet()
	_ = os.Remove(prevFile)
	return true, nil
}

func disableTargetIfMatchesOS(httpBind, pacURL string) (bool, error) {
	snap, err := readSnapshot()
	if err != nil {
		return false, err
	}
	matchGlobal := httpBind != "" && snap.ProxyEnable.Present && snap.ProxyEnable.DWord == 1 && snap.ProxyServer.Str == httpBind
	matchPAC := pacURL != "" && snap.AutoConfigURL.Present && snap.AutoConfigURL.Str == pacURL
	if !matchGlobal && !matchPAC {
		return false, nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	if matchGlobal {
		if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
			return false, err
		}
		if err := k.DeleteValue("ProxyServer"); err != nil && err != registry.ErrNotExist {
			return false, err
		}
	}
	if matchPAC {
		if err := k.DeleteValue("AutoConfigURL"); err != nil && err != registry.ErrNotExist {
			return false, err
		}
	}
	notifyWinINet()
	return true, nil
}
