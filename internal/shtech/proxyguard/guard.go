package proxyguard

import (
	"os"
	"time"

	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
)

// RestoreIfOrphaned runs right after the parent VPN process exits or is killed.
// It restores the saved proxy only if the system proxy still points at httpBind,
// falling back to DisableIfMatches if prev-proxy.json is missing or corrupt.
func RestoreIfOrphaned(
	prevFile, httpBind string,
	graceWait time.Duration,
	currentFn func() (sysproxy.State, error),
	restoreFn func(string) (bool, error),
	disableFn func(string) (bool, error),
) (string, error) {
	return RestoreTargetIfOrphaned(prevFile, httpBind, "", graceWait, currentFn, restoreFn, func(h, _ string) (bool, error) {
		return disableFn(h)
	})
}

// RestoreTargetIfOrphaned clears either a stuck global HTTP proxy matching
// httpBind or a stuck PAC AutoConfigURL matching pacURL without touching
// unrelated external proxies such as Clash.
func RestoreTargetIfOrphaned(
	prevFile, httpBind, pacURL string,
	graceWait time.Duration,
	currentFn func() (sysproxy.State, error),
	restoreFn func(string) (bool, error),
	disableFn func(httpBind, pacURL string) (bool, error),
) (string, error) {
	if graceWait > 0 {
		time.Sleep(graceWait)
	}
	cur, curErr := currentFn()
	ownsGlobal := httpBind != "" && cur.Enabled && cur.Server == httpBind
	ownsPAC := pacURL != "" && cur.AutoConfigURL == pacURL
	if curErr == nil && !ownsGlobal && !ownsPAC {
		if prevFile != "" {
			_ = os.Remove(prevFile)
		}
		return "noop", nil
	}
	if prevFile != "" {
		if _, statErr := os.Stat(prevFile); statErr == nil {
			restored, rErr := restoreFn(prevFile)
			if restored {
				return "restored_from_backup", rErr
			}
			// Backup was corrupt or restore failed; still turn off our stuck proxy/PAC.
			if disabled, dErr := disableFn(httpBind, pacURL); disabled && dErr == nil {
				return "disabled_stuck_proxy", rErr
			}
			return "restore_failed", rErr
		}
	}
	if disabled, err := disableFn(httpBind, pacURL); err != nil {
		return "disable_failed", err
	} else if disabled {
		return "disabled_stuck_proxy", nil
	}
	return "noop", nil
}
