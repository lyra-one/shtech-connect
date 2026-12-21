//go:build windows

package cred

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const dpapiFileName = "credentials.dpapi"

var (
	crypt32              = windows.NewLazySystemDLL("crypt32.dll")
	procCryptProtectData = crypt32.NewProc("CryptProtectData")
	procCryptUnprotect   = crypt32.NewProc("CryptUnprotectData")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func newBlob(data []byte) dataBlob {
	if len(data) == 0 {
		return dataBlob{}
	}
	return dataBlob{cbData: uint32(len(data)), pbData: &data[0]}
}

func blobBytes(b dataBlob) []byte {
	if b.cbData == 0 || b.pbData == nil {
		return nil
	}
	out := make([]byte, b.cbData)
	copy(out, unsafe.Slice(b.pbData, b.cbData))
	return out
}

func dpapiPath(stateDir string) string {
	return filepath.Join(stateDir, dpapiFileName)
}

func saveOS(stateDir, username, password string) (string, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", err
	}
	raw, err := json.Marshal(struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{Username: username, Password: password})
	if err != nil {
		return "", err
	}
	in := newBlob(raw)
	var out dataBlob
	desc, _ := windows.UTF16PtrFromString("shtech-connect")
	// CRYPTPROTECT_UI_FORBIDDEN = 0x1
	r1, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		uintptr(unsafe.Pointer(desc)),
		0, 0, 0, 0x1,
		uintptr(unsafe.Pointer(&out)),
	)
	if r1 == 0 {
		return "", fmt.Errorf("CryptProtectData failed: %w", callErr)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.pbData)))
	p := dpapiPath(stateDir)
	if err := os.WriteFile(p, blobBytes(out), 0o600); err != nil {
		return "", err
	}
	return "windows-dpapi:" + p, nil
}

func loadOS(stateDir string) (Credentials, error) {
	p := dpapiPath(stateDir)
	encrypted, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, err
	}
	in := newBlob(encrypted)
	var out dataBlob
	r1, _, callErr := procCryptUnprotect.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0, 0x1,
		uintptr(unsafe.Pointer(&out)),
	)
	if r1 == 0 {
		return Credentials{}, fmt.Errorf("CryptUnprotectData failed: %w", callErr)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.pbData)))
	var stored struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(blobBytes(out), &stored); err != nil {
		return Credentials{}, err
	}
	if stored.Username == "" || stored.Password == "" {
		return Credentials{}, ErrNotFound
	}
	return Credentials{Username: stored.Username, Password: stored.Password, Source: "windows-dpapi"}, nil
}

func deleteOS(stateDir string) (bool, error) {
	p := dpapiPath(stateDir)
	if err := os.Remove(p); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
