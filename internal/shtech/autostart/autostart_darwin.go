//go:build darwin

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
)

const label = "io.github.meng-one.shtech-connect"

func plistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), nil
}

func enableOS(exePath string, proxyMode config.ProxyMode) (Status, error) {
	p, err := plistPath()
	if err != nil {
		return Status{}, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return Status{}, err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>start</string>
    <string>--foreground</string>
    <string>--proxy</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict>
</plist>
`, label, exePath, proxyMode)
	if err := os.WriteFile(p, []byte(plist), 0o644); err != nil {
		return Status{}, err
	}
	_ = exec.Command("launchctl", "unload", p).Run()
	_ = exec.Command("launchctl", "load", p).Run()
	return Status{Enabled: true, Target: p, Command: fmt.Sprintf("%s start --proxy %s", exePath, proxyMode)}, nil
}

func disableOS() (bool, error) {
	p, err := plistPath()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return false, nil
	}
	_ = exec.Command("launchctl", "unload", p).Run()
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	return true, nil
}

func statusOS() (Status, error) {
	p, err := plistPath()
	if err != nil {
		return Status{}, err
	}
	if _, err := os.Stat(p); err != nil {
		return Status{Enabled: false}, nil
	}
	return Status{Enabled: true, Target: p}, nil
}
