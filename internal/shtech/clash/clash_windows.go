//go:build windows

package clash

import (
	"os/exec"
	"strings"
	"syscall"
)

func isRunningOS() bool {
	// Exclude clash-verge-service.exe because Clash Verge Rev keeps that helper
	// service running 24/7 even when the Clash GUI/core itself is closed.
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"Get-CimInstance Win32_Process -Filter \"Name='clash-verge.exe' OR Name='verge-mihomo.exe' OR Name='mihomo.exe' OR Name='clash.exe' OR Name='Clash for Windows.exe'\" | Measure-Object | Select-Object -ExpandProperty Count")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) != "" && strings.TrimSpace(string(out)) != "0"
}
