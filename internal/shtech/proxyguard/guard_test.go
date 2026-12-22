package proxyguard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
)

func TestRestoreIfOrphanedRestoresStuckProxyFromBackup(t *testing.T) {
	dir := t.TempDir()
	prevFile := filepath.Join(dir, "prev-proxy.json")
	_ = os.WriteFile(prevFile, []byte(`{"enabled":false}`), 0o600)

	restored := false
	disabled := false
	action, err := RestoreIfOrphaned(
		prevFile, "127.0.0.1:11081", 0,
		func() (sysproxy.State, error) { return sysproxy.State{Enabled: true, Server: "127.0.0.1:11081"}, nil },
		func(string) (bool, error) { restored = true; return true, nil },
		func(string) (bool, error) { disabled = true; return true, nil },
	)
	if err != nil || action != "restored_from_backup" || !restored || disabled {
		t.Fatalf("got action=%q err=%v restored=%v disabled=%v", action, err, restored, disabled)
	}
}

func TestRestoreIfOrphanedDisablesWhenBackupMissingOrCorrupt(t *testing.T) {
	// Missing backup
	disabled := false
	action, err := RestoreIfOrphaned(
		filepath.Join(t.TempDir(), "missing.json"), "127.0.0.1:11081", 0,
		func() (sysproxy.State, error) { return sysproxy.State{Enabled: true, Server: "127.0.0.1:11081"}, nil },
		func(string) (bool, error) { return false, nil },
		func(string) (bool, error) { disabled = true; return true, nil },
	)
	if err != nil || action != "disabled_stuck_proxy" || !disabled {
		t.Fatalf("missing backup: action=%q err=%v disabled=%v", action, err, disabled)
	}

	// Corrupt backup
	dir := t.TempDir()
	prevFile := filepath.Join(dir, "prev-proxy.json")
	_ = os.WriteFile(prevFile, []byte(`{corrupt`), 0o600)
	disabled = false
	action, _ = RestoreIfOrphaned(
		prevFile, "127.0.0.1:11081", 0,
		func() (sysproxy.State, error) { return sysproxy.State{Enabled: true, Server: "127.0.0.1:11081"}, nil },
		func(string) (bool, error) { return false, errors.New("corrupt") },
		func(string) (bool, error) { disabled = true; return true, nil },
	)
	if action != "disabled_stuck_proxy" || !disabled {
		t.Fatalf("corrupt backup: action=%q disabled=%v", action, disabled)
	}
}

func TestRestoreIfOrphanedNoopWhenExternalProxyOwnsSystem(t *testing.T) {
	dir := t.TempDir()
	prevFile := filepath.Join(dir, "prev-proxy.json")
	_ = os.WriteFile(prevFile, []byte(`{"enabled":false}`), 0o600)

	restored := false
	disabled := false
	action, err := RestoreIfOrphaned(
		prevFile, "127.0.0.1:11081", 0,
		func() (sysproxy.State, error) { return sysproxy.State{Enabled: true, Server: "127.0.0.1:7897"}, nil },
		func(string) (bool, error) { restored = true; return true, nil },
		func(string) (bool, error) { disabled = true; return true, nil },
	)
	if err != nil || action != "noop" || restored || disabled {
		t.Fatalf("external proxy must not be touched: action=%q err=%v restored=%v disabled=%v", action, err, restored, disabled)
	}
	if _, statErr := os.Stat(prevFile); !os.IsNotExist(statErr) {
		t.Fatal("stale prev-proxy.json should be cleaned up when external proxy owns system")
	}
}

func TestRestoreTargetIfOrphanedHandlesPACAndPreservesExternalPAC(t *testing.T) {
	const pacURL = "http://127.0.0.1:11082/proxy.pac"
	disabled := false
	action, err := RestoreTargetIfOrphaned(
		filepath.Join(t.TempDir(), "missing.json"), "127.0.0.1:11081", pacURL, 0,
		func() (sysproxy.State, error) { return sysproxy.State{AutoConfigURL: pacURL}, nil },
		func(string) (bool, error) { return false, nil },
		func(h, p string) (bool, error) {
			if p != pacURL {
				t.Fatalf("expected pacURL=%q, got %q", pacURL, p)
			}
			disabled = true
			return true, nil
		},
	)
	if err != nil || action != "disabled_stuck_proxy" || !disabled {
		t.Fatalf("stuck PAC cleanup: action=%q err=%v disabled=%v", action, err, disabled)
	}

	// External PAC must never be cleared.
	disabled = false
	action, err = RestoreTargetIfOrphaned(
		filepath.Join(t.TempDir(), "missing.json"), "127.0.0.1:11081", pacURL, 0,
		func() (sysproxy.State, error) {
			return sysproxy.State{AutoConfigURL: "http://127.0.0.1:9999/other.pac"}, nil
		},
		func(string) (bool, error) { return false, nil },
		func(h, p string) (bool, error) { disabled = true; return true, nil },
	)
	if err != nil || action != "noop" || disabled {
		t.Fatalf("external PAC must stay untouched: action=%q err=%v disabled=%v", action, err, disabled)
	}
}
