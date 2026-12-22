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
		pacCalls     int
		restoreCalls int
	)
	eng := New(cfg, logger, "test")
	const pacURL = "http://127.0.0.1:11082/proxy.pac"
	eng.pacURL = pacURL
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
		applyPAC: func(prevFile, url string) (bool, sysproxy.State, error) {
			pacCalls++
			prev := curProxy
			_ = config.WriteFileAtomic(prevFile, []byte(`{"enabled":false}`), 0o600)
			curProxy = sysproxy.State{Enabled: false, AutoConfigURL: url}
			return true, prev, nil
		},
		restore: func(prevFile string) (bool, error) {
			restoreCalls++
			_ = os.Remove(prevFile)
			curProxy = sysproxy.State{Enabled: false}
			return true, nil
		},
	}

	// 1. No Clash -> auto mode enables split-tunnel PAC (NOT global HTTP proxy).
	eng.applyProxyPolicy("t1")
	if pacCalls != 1 || applyCalls != 0 || curProxy.Enabled || curProxy.AutoConfigURL != pacURL || !eng.proxyManaged {
		t.Fatalf("after auto PAC apply: pacCalls=%d applyCalls=%d proxy=%+v managed=%v", pacCalls, applyCalls, curProxy, eng.proxyManaged)
	}

	// 2. Clash starts later -> restore original proxy and stand down.
	clashRunning = true
	eng.applyProxyPolicy("t2")
	if restoreCalls != 1 || curProxy.AutoConfigURL != "" || eng.proxyManaged {
		t.Fatalf("after clash start: restores=%d proxy=%+v managed=%v", restoreCalls, curProxy, eng.proxyManaged)
	}

	// 3. Clash exits -> re-enable PAC, then graceful shutdown restores it.
	clashRunning = false
	eng.applyProxyPolicy("t3")
	if pacCalls != 2 || curProxy.AutoConfigURL != pacURL || !eng.proxyManaged {
		t.Fatalf("after clash exit: pacCalls=%d proxy=%+v managed=%v", pacCalls, curProxy, eng.proxyManaged)
	}
	eng.restoreProxyIfManaged("t4")
	if restoreCalls != 2 || curProxy.AutoConfigURL != "" || eng.proxyManaged {
		t.Fatalf("after shutdown restore: restores=%d proxy=%+v managed=%v", restoreCalls, curProxy, eng.proxyManaged)
	}

	// 4. External proxy tool overrides system proxy -> never fight or clobber on exit.
	eng.applyProxyPolicy("t5")
	if pacCalls != 3 || !eng.proxyManaged {
		t.Fatalf("expected re-apply, pacCalls=%d managed=%v", pacCalls, eng.proxyManaged)
	}
	curProxy = sysproxy.State{Enabled: true, Server: "127.0.0.1:8888"}
	eng.applyProxyPolicy("t6")
	if pacCalls != 3 || curProxy.Server != "127.0.0.1:8888" || eng.proxyManaged || !eng.proxyYielded {
		t.Fatalf("expected yield to external proxy, pacCalls=%d proxy=%+v managed=%v yielded=%v",
			pacCalls, curProxy, eng.proxyManaged, eng.proxyYielded)
	}
	eng.applyProxyPolicy("t7")
	if pacCalls != 3 || curProxy.Server != "127.0.0.1:8888" {
		t.Fatalf("must stay yielded on subsequent ticks, pacCalls=%d proxy=%+v", pacCalls, curProxy)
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

	// Simulate leftover stuck PAC proxy pointing at our pacURL from a killed previous run.
	const pacURL = "http://127.0.0.1:11082/proxy.pac"
	curProxy := sysproxy.State{Enabled: false, AutoConfigURL: pacURL}
	_ = config.WriteFileAtomic(cfg.PrevProxyFile(), []byte(`{"enabled":false}`), 0o600)
	guardCalls := 0
	restoreCalls := 0
	guardedPAC := ""

	eng := New(cfg, logger, "test")
	eng.pacURL = pacURL
	eng.proxy = proxyOps{
		inspect: func(string) clash.Status { return clash.Status{Running: false} },
		current: func() (sysproxy.State, error) { return curProxy, nil },
		applyPAC: func(prevFile, url string) (bool, sysproxy.State, error) {
			// Already set -> applyPAC returns changed=false.
			return false, curProxy, nil
		},
		restore: func(prevFile string) (bool, error) {
			restoreCalls++
			_ = os.Remove(prevFile)
			curProxy = sysproxy.State{Enabled: false}
			return true, nil
		},
		disableTarget: func(httpBind, url string) (bool, error) {
			curProxy = sysproxy.State{Enabled: false}
			return true, nil
		},
		spawnGuard: func(_ string, _ config.Config, url string) (int, error) {
			guardCalls++
			guardedPAC = url
			return 4242, nil
		},
	}

	eng.applyProxyPolicy("crash-restart-1")
	eng.applyProxyPolicy("crash-restart-2")
	if !eng.proxyManaged {
		t.Fatal("expected engine to adopt ownership of stuck PAC proxy even when applyPAC returned changed=false")
	}
	if guardCalls != 1 || guardedPAC != pacURL {
		t.Fatalf("expected proxy guard spawned once with pacURL=%q, got calls=%d url=%q", pacURL, guardCalls, guardedPAC)
	}

	// Simulate shutdown cleanup -> must restore cleanly.
	eng.restoreProxyIfManaged("shutdown")
	if restoreCalls != 1 || curProxy.AutoConfigURL != "" {
		t.Fatalf("expected PAC proxy restored on shutdown, restores=%d proxy=%+v", restoreCalls, curProxy)
	}
}

func TestApplyProxyPolicyGlobalModeOptIn(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.StateDir = dir
	cfg.ProxyMode = config.ProxyModeGlobal
	logger, err := obs.New(cfg.EventsLogFile(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	var curProxy sysproxy.State
	globalCalls, pacCalls := 0, 0
	eng := New(cfg, logger, "test")
	eng.proxy = proxyOps{
		inspect: func(string) clash.Status { return clash.Status{Running: true} },
		current: func() (sysproxy.State, error) { return curProxy, nil },
		apply: func(prevFile, httpBind, bypass string) (bool, sysproxy.State, error) {
			globalCalls++
			curProxy = sysproxy.State{Enabled: true, Server: httpBind, Override: bypass}
			return true, sysproxy.State{}, nil
		},
		applyPAC: func(string, string) (bool, sysproxy.State, error) {
			pacCalls++
			return true, sysproxy.State{}, nil
		},
		restore: func(string) (bool, error) { return true, nil },
	}
	eng.applyProxyPolicy("global-opt-in")
	if globalCalls != 1 || pacCalls != 0 || !curProxy.Enabled || curProxy.Server != cfg.HTTPBind {
		t.Fatalf("global opt-in failed: global=%d pac=%d proxy=%+v", globalCalls, pacCalls, curProxy)
	}
}
