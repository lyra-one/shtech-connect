package engine

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/mythologyli/zju-connect/client/atrust/auth"
	"github.com/mythologyli/zju-connect/internal/shtech/clash"
	"github.com/mythologyli/zju-connect/internal/shtech/config"
	"github.com/mythologyli/zju-connect/internal/shtech/obs"
	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
)

func TestStateLevelSeverity(t *testing.T) {
	if got := stateLevel(StateFailed); got != slog.LevelError {
		t.Fatalf("StateFailed level = %v, want Error", got)
	}
	if got := stateLevel(StateDegraded); got != slog.LevelWarn {
		t.Fatalf("StateDegraded level = %v, want Warn", got)
	}
	if got := stateLevel(StateHealthy); got != slog.LevelInfo {
		t.Fatalf("StateHealthy level = %v, want Info", got)
	}
}

func TestPreserveDeviceDataKeepsDeviceIDAndDropsCookies(t *testing.T) {
	raw := []byte(`{"cookies":[{"host":"vpn.shanghaitech.edu.cn","scheme":"https","name":"sid","value":"secret"}],"device_id":"dev-123","server_version_info":{"code":0}}`)
	out := preserveDeviceData(raw)
	if len(out) == 0 {
		t.Fatal("expected preserved device data")
	}
	var got auth.ClientAuthData
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal preserved data: %v", err)
	}
	if got.DeviceID != "dev-123" {
		t.Fatalf("device_id = %q, want dev-123", got.DeviceID)
	}
	if len(got.Cookies) != 0 {
		t.Fatalf("expected expired cookies to be dropped, got %+v", got.Cookies)
	}
	if string(got.ServerVersionInfo) != `{"code":0}` {
		t.Fatalf("server_version_info = %s, want {\"code\":0}", got.ServerVersionInfo)
	}
	if preserveDeviceData([]byte(`{"cookies":[]}`)) != nil {
		t.Fatal("missing device_id should return nil")
	}
	if preserveDeviceData([]byte(`not-json`)) != nil {
		t.Fatal("invalid JSON should return nil")
	}
}

func TestLoadClientDataSafeRecoversCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client-data.json")
	if err := os.WriteFile(path, []byte(`{"cookies":[{"name":"si`), 0o600); err != nil {
		t.Fatal(err)
	}
	data, recovered, backup := loadClientDataSafe(path)
	if data != nil || !recovered || backup == "" {
		t.Fatalf("got data=%v recovered=%v backup=%q, want nil/true/non-empty", data, recovered, backup)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt file to be moved aside, stat err=%v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("expected backup file at %s: %v", backup, err)
	}
}

func TestApplyProxyPolicyLifecycleAndExternalYield(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.StateDir = dir
	cfg.ProxyMode = config.ProxyModeAuto
	logger, err := obs.New(cfg.EventsLogFile(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	var (
		clashRunning bool
		curProxy     sysproxy.State
		applyCalls   int
		restoreCalls int
	)
	eng := New(cfg, logger, "test")
	eng.proxy = proxyOps{
		inspect: func(string) clash.Status {
			return clash.Status{Running: clashRunning, HasProcessDir: true, HasAuthCIDR: true, HasVPNRule: true, HasIDSRule: true}
		},
		current: func() (sysproxy.State, error) {
			return curProxy, nil
		},
		apply: func(prevFile, httpBind, bypass string) (bool, sysproxy.State, error) {
			applyCalls++
			prev := curProxy
			_ = config.WriteFileAtomic(prevFile, []byte(`{"enabled":false}`), 0o600)
			curProxy = sysproxy.State{Enabled: true, Server: httpBind, Override: bypass}
			return true, prev, nil
		},
		restore: func(prevFile string) (bool, error) {
			restoreCalls++
			_ = os.Remove(prevFile)
			curProxy = sysproxy.State{Enabled: false}
			return true, nil
		},
	}

	// 1. No Clash -> auto-enable system proxy.
	eng.applyProxyPolicy("t1")
	if applyCalls != 1 || !curProxy.Enabled || curProxy.Server != cfg.HTTPBind || !eng.proxyManaged {
		t.Fatalf("after auto apply: calls=%d proxy=%+v managed=%v", applyCalls, curProxy, eng.proxyManaged)
	}

	// 2. Clash starts later -> restore original proxy and stand down.
	clashRunning = true
	eng.applyProxyPolicy("t2")
	if restoreCalls != 1 || curProxy.Enabled || eng.proxyManaged {
		t.Fatalf("after clash start: restores=%d proxy=%+v managed=%v", restoreCalls, curProxy, eng.proxyManaged)
	}

	// 3. Clash exits -> re-enable proxy, then graceful shutdown restores it.
	clashRunning = false
	eng.applyProxyPolicy("t3")
	if applyCalls != 2 || !curProxy.Enabled || !eng.proxyManaged {
		t.Fatalf("after clash exit: calls=%d proxy=%+v managed=%v", applyCalls, curProxy, eng.proxyManaged)
	}
	eng.restoreProxyIfManaged("t4")
	if restoreCalls != 2 || curProxy.Enabled || eng.proxyManaged {
		t.Fatalf("after shutdown restore: restores=%d proxy=%+v managed=%v", restoreCalls, curProxy, eng.proxyManaged)
	}

	// 4. External proxy tool overrides system proxy -> never fight or clobber on exit.
	eng.applyProxyPolicy("t5")
	if applyCalls != 3 || !eng.proxyManaged {
		t.Fatalf("expected re-apply, calls=%d managed=%v", applyCalls, eng.proxyManaged)
	}
	curProxy = sysproxy.State{Enabled: true, Server: "127.0.0.1:8888"}
	eng.applyProxyPolicy("t6")
	if applyCalls != 3 || curProxy.Server != "127.0.0.1:8888" || eng.proxyManaged || !eng.proxyYielded {
		t.Fatalf("expected yield to external proxy, calls=%d proxy=%+v managed=%v yielded=%v",
			applyCalls, curProxy, eng.proxyManaged, eng.proxyYielded)
	}
	eng.applyProxyPolicy("t7")
	if applyCalls != 3 || curProxy.Server != "127.0.0.1:8888" {
		t.Fatalf("must stay yielded on subsequent ticks, calls=%d proxy=%+v", applyCalls, curProxy)
	}
	eng.restoreProxyIfManaged("t8")
	if restoreCalls != 2 || curProxy.Server != "127.0.0.1:8888" {
		t.Fatalf("shutdown must not clobber external proxy, restores=%d proxy=%+v", restoreCalls, curProxy)
	}
}

func TestApplyProxyPolicyAdoptsStuckProxyAfterCrashAndSpawnsGuard(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.StateDir = dir
	cfg.ProxyMode = config.ProxyModeAuto
	logger, err := obs.New(cfg.EventsLogFile(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	// Simulate leftover stuck proxy pointing at our HTTPBind from a killed previous run.
	curProxy := sysproxy.State{Enabled: true, Server: cfg.HTTPBind, Override: config.DefaultProxyBypassWin}
	_ = config.WriteFileAtomic(cfg.PrevProxyFile(), []byte(`{"enabled":false}`), 0o600)
	guardCalls := 0
	restoreCalls := 0

	eng := New(cfg, logger, "test")
	eng.proxy = proxyOps{
		inspect: func(string) clash.Status { return clash.Status{Running: false} },
		current: func() (sysproxy.State, error) { return curProxy, nil },
		apply: func(prevFile, httpBind, bypass string) (bool, sysproxy.State, error) {
			// Already set -> apply returns changed=false.
			return false, curProxy, nil
		},
		restore: func(prevFile string) (bool, error) {
			restoreCalls++
			_ = os.Remove(prevFile)
			curProxy = sysproxy.State{Enabled: false}
			return true, nil
		},
		disable: func(httpBind string) (bool, error) {
			curProxy = sysproxy.State{Enabled: false}
			return true, nil
		},
		spawnGuard: func(string, config.Config) (int, error) {
			guardCalls++
			return 4242, nil
		},
	}

	eng.applyProxyPolicy("crash-restart-1")
	eng.applyProxyPolicy("crash-restart-2")
	if !eng.proxyManaged {
		t.Fatal("expected engine to adopt ownership of stuck proxy even when apply returned changed=false")
	}
	if guardCalls != 1 {
		t.Fatalf("expected proxy guard spawned once, got %d", guardCalls)
	}

	// Simulate shutdown cleanup -> must restore cleanly.
	eng.restoreProxyIfManaged("shutdown")
	if restoreCalls != 1 || curProxy.Enabled {
		t.Fatalf("expected proxy restored on shutdown, restores=%d proxy=%+v", restoreCalls, curProxy)
	}
}
