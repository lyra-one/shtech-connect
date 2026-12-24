//go:build windows

package sysproxy

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	goruntime "runtime"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
)

const (
	inetSettingsPath     = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	inetConnectionsPath  = `Software\Microsoft\Windows\CurrentVersion\Internet Settings\Connections`
	internetOptRefresh   = 37 // INTERNET_OPTION_REFRESH
	internetOptChanged   = 39 // INTERNET_OPTION_SETTINGS_CHANGED
	internetOptPerConn   = 75 // INTERNET_OPTION_PER_CONNECTION_OPTION
	perConnFlags         = 1  // INTERNET_PER_CONN_FLAGS
	perConnProxyServer   = 2  // INTERNET_PER_CONN_PROXY_SERVER
	perConnProxyBypass   = 3  // INTERNET_PER_CONN_PROXY_BYPASS
	perConnAutoconfigURL = 4  // INTERNET_PER_CONN_AUTOCONFIG_URL
	proxyTypeDirect      = 0x00000001
	proxyTypeProxy       = 0x00000002
	proxyTypeAutoProxy   = 0x00000004
)

type internetPerConnOption struct {
	dwOption uint32
	_        uint32
	value    uintptr
}

type internetPerConnOptionList struct {
	dwSize        uint32
	_             uint32
	pszConnection *uint16
	dwOptionCount uint32
	dwOptionError uint32
	pOptions      *internetPerConnOption
}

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
	_, _, _ = procInternetSetOption.Call(0, internetOptChanged, 0, 0)
	_, _, _ = procInternetSetOption.Call(0, internetOptRefresh, 0, 0)
}

// setWinINetOptions calls INTERNET_OPTION_PER_CONNECTION_OPTION so Windows 10/11
// updates Connections\DefaultConnectionSettings alongside the legacy registry
// values, making Chrome, Edge, and System Settings pick up PAC/proxy changes immediately.
func setWinINetOptions(opts []internetPerConnOption, keepAlive ...any) {
	if len(opts) == 0 {
		return
	}
	list := internetPerConnOptionList{
		dwSize:        uint32(unsafe.Sizeof(internetPerConnOptionList{})),
		dwOptionCount: uint32(len(opts)),
		pOptions:      &opts[0],
	}
	_, _, _ = procInternetSetOption.Call(0, internetOptPerConn, uintptr(unsafe.Pointer(&list)), uintptr(list.dwSize))
	goruntime.KeepAlive(opts)
	goruntime.KeepAlive(list)
	for _, v := range keepAlive {
		goruntime.KeepAlive(v)
	}
	notifyWinINet()
}

func defaultConnectionFlags() (uint32, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, inetConnectionsPath, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	blob, _, err := k.GetBinaryValue("DefaultConnectionSettings")
	if err != nil || len(blob) < 12 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(blob[8:12]), true
}

func applyWinINetPAC(pacURL string) {
	urlPtr, err := windows.UTF16PtrFromString(pacURL)
	if err != nil {
		notifyWinINet()
		return
	}
	opts := []internetPerConnOption{
		{dwOption: perConnFlags, value: proxyTypeDirect | proxyTypeAutoProxy},
		{dwOption: perConnAutoconfigURL, value: uintptr(unsafe.Pointer(urlPtr))},
	}
	setWinINetOptions(opts, urlPtr)
}

func applyWinINetGlobal(httpBind, bypass string) {
	srvPtr, err1 := windows.UTF16PtrFromString(httpBind)
	bypPtr, err2 := windows.UTF16PtrFromString(bypass)
	if err1 != nil || err2 != nil {
		notifyWinINet()
		return
	}
	opts := []internetPerConnOption{
		{dwOption: perConnFlags, value: proxyTypeDirect | proxyTypeProxy},
		{dwOption: perConnProxyServer, value: uintptr(unsafe.Pointer(srvPtr))},
		{dwOption: perConnProxyBypass, value: uintptr(unsafe.Pointer(bypPtr))},
	}
	setWinINetOptions(opts, srvPtr, bypPtr)
}

func applyWinINetFromSnapshot(snap winSnapshot) {
	var flags uint32 = proxyTypeDirect
	var keep []any
	opts := make([]internetPerConnOption, 1, 4)
	if snap.ProxyEnable.Present && snap.ProxyEnable.DWord == 1 && snap.ProxyServer.Str != "" {
		flags |= proxyTypeProxy
		if p, err := windows.UTF16PtrFromString(snap.ProxyServer.Str); err == nil {
			opts = append(opts, internetPerConnOption{dwOption: perConnProxyServer, value: uintptr(unsafe.Pointer(p))})
			keep = append(keep, p)
		}
		if p, err := windows.UTF16PtrFromString(snap.ProxyOverride.Str); err == nil {
			opts = append(opts, internetPerConnOption{dwOption: perConnProxyBypass, value: uintptr(unsafe.Pointer(p))})
			keep = append(keep, p)
		}
	}
	if snap.AutoConfigURL.Present && snap.AutoConfigURL.Str != "" {
		flags |= proxyTypeAutoProxy
		if p, err := windows.UTF16PtrFromString(snap.AutoConfigURL.Str); err == nil {
			opts = append(opts, internetPerConnOption{dwOption: perConnAutoconfigURL, value: uintptr(unsafe.Pointer(p))})
			keep = append(keep, p)
		}
	}
	opts[0] = internetPerConnOption{dwOption: perConnFlags, value: uintptr(flags)}
	setWinINetOptions(opts, keep...)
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
	applyWinINetGlobal(httpBind, bypass)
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
	flags, ok := defaultConnectionFlags()
	pacFlagActive := ok && (flags&proxyTypeAutoProxy) != 0 && (flags&proxyTypeProxy) == 0
	if !prev.Enabled && prev.AutoConfigURL == pacURL && pacFlagActive {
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
	applyWinINetPAC(pacURL)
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
	applyWinINetFromSnapshot(snap)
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
		snap.ProxyEnable = rawRegEntry{Present: true, DWord: 0}
		snap.ProxyServer = rawRegEntry{}
	}
	if matchPAC {
		if err := k.DeleteValue("AutoConfigURL"); err != nil && err != registry.ErrNotExist {
			return false, err
		}
		snap.AutoConfigURL = rawRegEntry{}
	}
	applyWinINetFromSnapshot(snap)
	return true, nil
}
