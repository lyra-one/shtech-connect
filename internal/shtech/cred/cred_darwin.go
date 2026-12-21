//go:build darwin

package cred

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const keychainMetaFile = "account.json"

func metaPath(stateDir string) string {
	return filepath.Join(stateDir, keychainMetaFile)
}

func saveOS(stateDir, username, password string) (string, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", err
	}
	// Pass secret via `security -i` stdin so password never appears in process argv.
	escapedUser := strings.ReplaceAll(username, `"`, `\"`)
	escapedPass := strings.ReplaceAll(password, `\`, `\\`)
	escapedPass = strings.ReplaceAll(escapedPass, `"`, `\"`)
	cmd := exec.Command("security", "-i")
	line := fmt.Sprintf("add-generic-password -U -s %q -a %q -w %q\n", ServiceName, escapedUser, escapedPass)
	cmd.Stdin = strings.NewReader(line)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("store in macOS Keychain: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	meta, _ := json.Marshal(struct {
		Username string `json:"username"`
	}{Username: username})
	if err := os.WriteFile(metaPath(stateDir), meta, 0o600); err != nil {
		return "", err
	}
	return "macos-keychain:" + ServiceName, nil
}

func loadOS(stateDir string) (Credentials, error) {
	metaBytes, err := os.ReadFile(metaPath(stateDir))
	if err != nil {
		if os.IsNotExist(err) {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, err
	}
	var meta struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil || meta.Username == "" {
		return Credentials{}, ErrNotFound
	}
	out, err := exec.Command("security", "find-generic-password", "-s", ServiceName, "-a", meta.Username, "-w").Output()
	if err != nil {
		return Credentials{}, ErrNotFound
	}
	pw := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
	if pw == "" {
		return Credentials{}, ErrNotFound
	}
	return Credentials{Username: meta.Username, Password: pw, Source: "macos-keychain"}, nil
}

func deleteOS(stateDir string) (bool, error) {
	removed := false
	if metaBytes, err := os.ReadFile(metaPath(stateDir)); err == nil {
		var meta struct {
			Username string `json:"username"`
		}
		if json.Unmarshal(metaBytes, &meta) == nil && meta.Username != "" {
			if exec.Command("security", "delete-generic-password", "-s", ServiceName, "-a", meta.Username).Run() == nil {
				removed = true
			}
		}
	}
	if err := os.Remove(metaPath(stateDir)); err == nil {
		removed = true
	}
	return removed, nil
}
