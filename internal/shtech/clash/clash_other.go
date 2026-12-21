//go:build !windows

package clash

import "os/exec"

func isRunningOS() bool {
	return exec.Command("pgrep", "-fi", "clash-verge|verge-mihomo|mihomo").Run() == nil
}
