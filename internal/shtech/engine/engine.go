package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	atrustclient "github.com/mythologyli/zju-connect/client/atrust"
	"github.com/mythologyli/zju-connect/client"
	"github.com/mythologyli/zju-connect/client/atrust/auth"
	"github.com/mythologyli/zju-connect/dial"
	"github.com/mythologyli/zju-connect/internal/hook_func"
	upstreamlog "github.com/mythologyli/zju-connect/log"
	"github.com/mythologyli/zju-connect/resolve"
	"github.com/mythologyli/zju-connect/service"
	"github.com/mythologyli/zju-connect/stack/tcptunnel"
	"github.com/mythologyli/zju-connect/underlay"

	"github.com/mythologyli/zju-connect/internal/shtech/cas"
	"github.com/mythologyli/zju-connect/internal/shtech/clash"
	"github.com/mythologyli/zju-connect/internal/shtech/config"
	"github.com/mythologyli/zju-connect/internal/shtech/cred"
	"github.com/mythologyli/zju-connect/internal/shtech/daemon"
	"github.com/mythologyli/zju-connect/internal/shtech/dnsfallback"
	"github.com/mythologyli/zju-connect/internal/shtech/lock"
	"github.com/mythologyli/zju-connect/internal/shtech/obs"
	"github.com/mythologyli/zju-connect/internal/shtech/pac"
	"github.com/mythologyli/zju-connect/internal/shtech/probe"
	"github.com/mythologyli/zju-connect/internal/shtech/proxyguard"
	"github.com/mythologyli/zju-connect/internal/shtech/runtime"
	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
	"github.com/mythologyli/zju-connect/internal/shtech/ui"
)

type State string

const (
	StateInit       State = "INIT"
	StateAuth       State = "AUTH"
	StateConnecting State = "CONNECTING"
	StateHealthy    State = "HEALTHY"
	StateDegraded   State = "DEGRADED"
	StateRecovering State = "RECOVERING"
	StateStopped    State = "STOPPED"
	StateFailed     State = "FAILED"
)

type proxyOps struct {
	inspect       func(exeName string) clash.Status
	current       func() (sysproxy.State, error)
	apply         func(prevFile, httpBind, bypass string) (bool, sysproxy.State, error)
	applyPAC      func(prevFile, pacURL string) (bool, sysproxy.State, error)
	restore       func(prevFile string) (bool, error)
	disable       func(httpBind string) (bool, error)
	disableTarget func(httpBind, pacURL string) (bool, error)
	spawnGuard    func(exePath string, cfg config.Config, pacURL string) (int, error)
}

func defaultProxyOps() proxyOps {
	return proxyOps{
		inspect:       clash.Inspect,
		current:       sysproxy.Current,
		apply:         sysproxy.Apply,
		applyPAC:      sysproxy.ApplyPAC,
		restore:       sysproxy.Restore,
		disable:       sysproxy.DisableIfMatches,
		disableTarget: sysproxy.DisableTargetIfMatches,
		spawnGuard: func(exePath string, cfg config.Config, pacURL string) (int, error) {
			args := []string{
				"proxy-guard",
				"--parent-pid", fmt.Sprint(os.Getpid()),
				"--http-bind", cfg.HTTPBind,
				"--prev-proxy", cfg.PrevProxyFile(),
				"--log", cfg.EventsLogFile(),
			}
			if pacURL != "" {
				args = append(args, "--pac-url", pacURL)
			}
			return daemon.SpawnDetached(exePath, args, []string{"SHTECH_NO_PAUSE=1"})
		},
	}
}

type Engine struct {
	cfg     config.Config
	logger  *obs.Logger
	version string
	exePath string
	proxy   proxyOps

	mu            sync.RWMutex
	state         State
	startedAt     time.Time
	gatewayDNS    string
	pacServer     *pac.Server
	pacURL        string
	virtualIP     string
	lastError     string
	lastErrorAt   time.Time
	lastProbe     *probe.DualResult
	lastProbeAt   time.Time
	activeClient  *atrustclient.Client
	clashStatus   clash.Status
	proxyManaged  bool
	managedKind   string
	proxyYielded  bool
	guardSpawned  bool
	lastReloginAt time.Time
}

func New(cfg config.Config, logger *obs.Logger, version string) *Engine {
	exe, _ := os.Executable()
	return &Engine{
		cfg:     cfg,
		logger:  logger,
		version: version,
		exePath: exe,
		proxy:   defaultProxyOps(),
		state:   StateInit,
	}
}

func stateLevel(s State) slog.Level {
	switch s {
	case StateFailed:
		return slog.LevelError
	case StateDegraded:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

func (e *Engine) setState(next State, traceID, reason string) {
	e.mu.Lock()
	prev := e.state
	e.state = next
	e.mu.Unlock()
	if prev != next {
		e.logger.Log(stateLevel(next), "engine", "state_change", fmt.Sprintf("%s -> %s (%s)", prev, next, reason),
			slog.String("trace_id", traceID),
			slog.String("prev_state", string(prev)),
			slog.String("next_state", string(next)),
		)
	}
}

func (e *Engine) recordError(err error) {
	if err == nil {
		return
	}
	e.mu.Lock()
	e.lastError = obs.Redact(err.Error())
	e.lastErrorAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) snapshot(ctrl *runtime.Server) runtime.Info {
	e.mu.RLock()
	info := runtime.Info{
		PID:         os.Getpid(),
		Executable:  e.exePath,
		Version:     e.version,
		StartedAt:   e.startedAt,
		State:       string(e.state),
		ProxyMode:   e.cfg.ProxyMode,
		HTTPBind:    e.cfg.HTTPBind,
		SocksBind:   e.cfg.SocksBind,
		PACURL:      e.pacURL,
		GatewayDNS:  e.gatewayDNS,
		VirtualIP:   e.virtualIP,
		LastError:   e.lastError,
		LastErrorAt: e.lastErrorAt,
		LastProbe:   e.lastProbe,
		LastProbeAt: e.lastProbeAt,
	}
	if e.activeClient != nil {
		snap := e.activeClient.NodeStatus()
		info.Nodes = &snap
	}
	cs := e.clashStatus
	info.Clash = &cs
	e.mu.RUnlock()

	if ctrl != nil {
		info.ControlAddr = ctrl.Addr()
		info.Token = ctrl.Token()
	}
	if sp, err := sysproxy.Current(); err == nil {
		info.SystemProxy = &sp
	}
	return info
}

func DomainsCacheFile(stateDir string) string {
	return filepath.Join(stateDir, "domains.json")
}

func saveDomainsCache(stateDir string, domains []string) error {
	raw, err := json.MarshalIndent(domains, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(DomainsCacheFile(stateDir), raw, 0o600)
}

func saveIPResourcesCache(path string, cidrs []string) error {
	raw, err := json.MarshalIndent(cidrs, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(path, raw, 0o600)
}

// LoadCachedStrings reads a JSON string slice cache file, returning nil on miss or error.
func LoadCachedStrings(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func (e *Engine) buildPACRuleSet(serverDomains []string, ipResources []client.IPResource, serverCIDRs []string, gatewayAddrs []string) pac.RuleSet {
	blocked := append([]string{e.cfg.GatewayFallbackIP}, gatewayAddrs...)
	return pac.BuildRuleSet(pac.RuleOptions{
		ProxyAddr:                     e.cfg.HTTPBind,
		ServerDomains:                 serverDomains,
		IPResources:                   ipResources,
		ServerCIDRs:                   serverCIDRs,
		CustomProxyDomains:            e.cfg.CustomProxyDomains,
		CustomDirectDomains:           e.cfg.CustomDirectDomains,
		DisableBuiltinAcademicDomains: e.cfg.DisableBuiltinAcademicDomains,
		BlockedGatewayIPs:             blocked,
	})
}

func (e *Engine) activePACURL() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.pacURL != "" {
		return e.pacURL
	}
	return "http://" + e.cfg.PACBind + "/proxy.pac"
}

func (e *Engine) getProxyOps() proxyOps {
	if e.proxy.inspect == nil {
		return defaultProxyOps()
	}
	return e.proxy
}

func (e *Engine) ownedProxyStillActive(ops proxyOps, pacURL string) (bool, sysproxy.State, error) {
	cur, err := ops.current()
	if err != nil {
		return true, sysproxy.State{}, err
	}
	e.mu.RLock()
	kind := e.managedKind
	e.mu.RUnlock()
	if kind == "pac" {
		return !cur.Enabled && pacURL != "" && cur.AutoConfigURL == pacURL, cur, nil
	}
	return cur.Enabled && cur.Server == e.cfg.HTTPBind, cur, nil
}

func (e *Engine) ensureProxyGuard(ops proxyOps, pacURL, traceID string) {
	if ops.spawnGuard == nil || e.exePath == "" {
		return
	}
	e.mu.Lock()
	if e.guardSpawned {
		e.mu.Unlock()
		return
	}
	e.guardSpawned = true
	e.mu.Unlock()

	pid, err := ops.spawnGuard(e.exePath, e.cfg, pacURL)
	if err != nil {
		e.mu.Lock()
		e.guardSpawned = false
		e.mu.Unlock()
		e.logger.Warn("proxy", "proxy_guard_spawn_failed", "could not start orphan-proxy watchdog",
			slog.String("trace_id", traceID), slog.String("err", err.Error()))
		return
	}
	e.logger.Info("proxy", "proxy_guard_started", fmt.Sprintf("orphan-proxy watchdog armed (pid=%d watching=%d)", pid, os.Getpid()),
		slog.String("trace_id", traceID))
}

func (e *Engine) applyPACMode(ops proxyOps, pacURL, traceID, logEvent string) {
	if ops.applyPAC == nil {
		e.logger.Error("proxy", "pac_apply_unavailable", "PAC proxy applier is not configured", slog.String("trace_id", traceID))
		return
	}
	changed, prev, err := ops.applyPAC(e.cfg.PrevProxyFile(), pacURL)
	if err != nil {
		e.logger.Error("proxy", "apply_pac_failed", "failed to apply system PAC proxy",
			slog.String("trace_id", traceID), slog.String("err", err.Error()))
		return
	}
	if changed || (!prev.Enabled && prev.AutoConfigURL == pacURL) {
		e.mu.Lock()
		e.proxyManaged = true
		e.managedKind = "pac"
		e.proxyYielded = false
		e.mu.Unlock()
		e.ensureProxyGuard(ops, pacURL, traceID)
	}
	if changed {
		e.logger.Info("proxy", logEvent,
			fmt.Sprintf("system PAC proxy set to %s (prev enabled=%v server=%q auto_config=%q)", pacURL, prev.Enabled, prev.Server, prev.AutoConfigURL),
			slog.String("trace_id", traceID))
	}
}

func (e *Engine) applyProxyPolicy(traceID string) {
	ops := e.getProxyOps()
	cs := ops.inspect(filepath.Base(e.exePath))
	pacURL := e.activePACURL()
	e.mu.Lock()
	e.clashStatus = cs
	e.mu.Unlock()

	switch e.cfg.ProxyMode {
	case config.ProxyModeOff:
		return
	case config.ProxyModePAC:
		e.mu.RLock()
		managed := e.proxyManaged
		yielded := e.proxyYielded
		e.mu.RUnlock()
		if yielded {
			return
		}
		if managed {
			stillOwned, cur, err := e.ownedProxyStillActive(ops, pacURL)
			if err == nil && !stillOwned {
				_ = os.Remove(e.cfg.PrevProxyFile())
				e.mu.Lock()
				e.proxyManaged = false
				e.managedKind = ""
				e.proxyYielded = true
				e.mu.Unlock()
				e.logger.Warn("proxy", "proxy_yielded_external",
					fmt.Sprintf("system proxy was modified externally (enabled=%v server=%q auto_config=%q); yielding to avoid fighting", cur.Enabled, cur.Server, cur.AutoConfigURL),
					slog.String("trace_id", traceID))
				return
			}
		}
		e.applyPACMode(ops, pacURL, traceID, "apply_pac")
	case config.ProxyModeGlobal:
		changed, prev, err := ops.apply(e.cfg.PrevProxyFile(), e.cfg.HTTPBind, config.DefaultProxyBypassWin)
		if err != nil {
			e.logger.Error("proxy", "apply_failed", "failed to apply global system proxy",
				slog.String("trace_id", traceID), slog.String("err", err.Error()))
			return
		}
		if changed || (prev.Enabled && prev.Server == e.cfg.HTTPBind) {
			e.mu.Lock()
			e.proxyManaged = true
			e.managedKind = "global"
			e.proxyYielded = false
			e.mu.Unlock()
			e.ensureProxyGuard(ops, "", traceID)
		}
		if changed {
			e.logger.Info("proxy", "apply_global", fmt.Sprintf("system HTTP proxy set to %s (prev enabled=%v server=%q)", e.cfg.HTTPBind, prev.Enabled, prev.Server),
				slog.String("trace_id", traceID))
		}
	case config.ProxyModeAuto:
		if cs.Running {
			e.mu.RLock()
			managed := e.proxyManaged
			e.mu.RUnlock()
			if managed {
				stillOwned, cur, err := e.ownedProxyStillActive(ops, pacURL)
				if err == nil && !stillOwned {
					_ = os.Remove(e.cfg.PrevProxyFile())
					e.mu.Lock()
					e.proxyManaged = false
					e.managedKind = ""
					e.proxyYielded = true
					e.mu.Unlock()
					e.logger.Warn("proxy", "yield_external_for_clash",
						fmt.Sprintf("system proxy changed externally to enabled=%v server=%q auto_config=%q; skipping restore", cur.Enabled, cur.Server, cur.AutoConfigURL),
						slog.String("trace_id", traceID))
				} else if restored, rErr := ops.restore(e.cfg.PrevProxyFile()); rErr == nil && restored {
					e.mu.Lock()
					e.proxyManaged = false
					e.managedKind = ""
					e.mu.Unlock()
					e.logger.Info("proxy", "restore_for_clash", "Clash detected; restored system proxy", slog.String("trace_id", traceID))
				}
			}
			e.logger.Info("proxy", "skip_clash_running", fmt.Sprintf("Clash detected (%s); leaving system proxy untouched", cs.Summary),
				slog.String("trace_id", traceID))
			if !cs.HasAuthCIDR || !cs.HasVPNRule || !cs.HasIDSRule {
				e.logger.Warn("clash", "missing_direct_rules", fmt.Sprintf("Clash config missing recommended DIRECT rules: %s", cs.Summary),
					slog.String("trace_id", traceID), slog.String("config_path", cs.ConfigPath))
			}
			return
		}
		e.mu.RLock()
		managed := e.proxyManaged
		yielded := e.proxyYielded
		e.mu.RUnlock()
		if yielded {
			return
		}
		if managed {
			stillOwned, cur, err := e.ownedProxyStillActive(ops, pacURL)
			if err == nil && !stillOwned {
				_ = os.Remove(e.cfg.PrevProxyFile())
				e.mu.Lock()
				e.proxyManaged = false
				e.managedKind = ""
				e.proxyYielded = true
				e.mu.Unlock()
				e.logger.Warn("proxy", "proxy_yielded_external",
					fmt.Sprintf("system proxy was modified externally (enabled=%v server=%q auto_config=%q); yielding to avoid fighting", cur.Enabled, cur.Server, cur.AutoConfigURL),
					slog.String("trace_id", traceID))
				return
			}
		}
		// Default auto mode enables split-tunnel PAC instead of global HTTP proxy.
		e.applyPACMode(ops, pacURL, traceID, "apply_auto_pac")
	}
}

func (e *Engine) restoreProxyIfManaged(traceID string) {
	ops := e.getProxyOps()
	disableTarget := ops.disableTarget
	if disableTarget == nil {
		if ops.disable != nil {
			disableTarget = func(h, _ string) (bool, error) { return ops.disable(h) }
		} else {
			disableTarget = sysproxy.DisableTargetIfMatches
		}
	}
	action, err := proxyguard.RestoreTargetIfOrphaned(e.cfg.PrevProxyFile(), e.cfg.HTTPBind, e.activePACURL(), 0, ops.current, ops.restore, disableTarget)
	e.mu.Lock()
	e.proxyManaged = false
	e.managedKind = ""
	e.mu.Unlock()
	if err != nil {
		e.logger.Error("proxy", "restore_failed", fmt.Sprintf("proxy cleanup action=%s", action),
			slog.String("trace_id", traceID), slog.String("err", err.Error()))
		return
	}
	if action == "restored_from_backup" || action == "disabled_stuck_proxy" {
		e.logger.Info("proxy", "restored", fmt.Sprintf("proxy cleanup completed (action=%s)", action), slog.String("trace_id", traceID))
	}
}

type sessionHandle struct {
	client *atrustclient.Client
	close  func()
}

func (e *Engine) acquireCASCallback(ctx context.Context, traceID string) (string, error) {
	e.setState(StateAuth, traceID, "authenticating via ShanghaiTech CAS")
	th := ui.Stdout()
	eth := ui.Stderr()
	isTTY := term.IsTerminal(int(os.Stdin.Fd()))
	var interactiveReader *bufio.Reader
	getReader := func() *bufio.Reader {
		if interactiveReader == nil {
			interactiveReader = bufio.NewReader(os.Stdin)
		}
		return interactiveReader
	}
	promptCreds := func() (cred.Credentials, error) {
		r := getReader()
		fmt.Print(th.Accent("› ") + th.Key("上科大学号："))
		username, readErr := r.ReadString('\n')
		if readErr != nil {
			return cred.Credentials{}, fmt.Errorf("AUTH_NO_CREDENTIALS: 读取学号失败：%w", readErr)
		}
		username = strings.TrimSpace(username)
		fmt.Print(th.Accent("› ") + th.Key("上科大密码（输入不回显）："))
		pwBytes, readErr := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if readErr != nil {
			return cred.Credentials{}, fmt.Errorf("AUTH_NO_CREDENTIALS: 读取密码失败：%w", readErr)
		}
		if username == "" || len(pwBytes) == 0 {
			return cred.Credentials{}, errors.New("AUTH_NO_CREDENTIALS: 学号或密码为空")
		}
		return cred.Credentials{Username: username, Password: string(pwBytes), Source: "interactive"}, nil
	}

	creds, credErr := cred.Load(e.cfg.StateDir)
	if credErr != nil {
		if !isTTY {
			return "", errors.New("AUTH_NO_CREDENTIALS: 未保存登录凭据（请先运行 shtech-connect login 或设置环境变量 SHTECH_USERNAME / SHTECH_PASSWORD）")
		}
		e.logger.Warn("auth", "no_saved_credentials", "未检测到已保存凭据，正在提示输入学号与密码", slog.String("trace_id", traceID))
		var err error
		creds, err = promptCreds()
		if err != nil {
			return "", err
		}
	}

	const maxInteractiveAttempts = 2
	for attempt := 0; attempt < maxInteractiveAttempts; attempt++ {
		res, loginErr := cas.Login(ctx, creds.Username, creds.Password, e.cfg.ServerAddress)
		if loginErr == nil {
			// Only persist interactive credentials after CAS verifies them, so a typo
			// is never replayed into the 3-strike captcha lockout on subsequent runs.
			if creds.Source == "interactive" && interactiveReader != nil {
				fmt.Print(th.OK("✓ 登录验证成功") + "，是否安全保存至系统凭据库以便后续自动登录？[Y/n]：")
				answer, _ := getReader().ReadString('\n')
				answer = strings.ToLower(strings.TrimSpace(answer))
				if answer == "" || answer == "y" || answer == "yes" {
					if loc, saveErr := cred.Save(e.cfg.StateDir, creds.Username, creds.Password); saveErr == nil {
						e.logger.Info("auth", "credentials_saved", "saved credentials securely ("+loc+")", slog.String("trace_id", traceID))
					} else {
						e.logger.Warn("auth", "credentials_save_failed", "could not save credentials to OS keyring",
							slog.String("trace_id", traceID), slog.String("err", saveErr.Error()))
					}
				}
			}
			e.logger.Info("auth", "cas_ticket_acquired", fmt.Sprintf("acquired CAS ticket using %s credentials", creds.Source),
				slog.String("trace_id", traceID))
			return res.CallbackURL, nil
		}

		if errors.Is(loginErr, cas.ErrCaptchaRequired) {
			return "", fmt.Errorf("CAPTCHA_REQUIRED: %w", loginErr)
		}
		if errors.Is(loginErr, cas.ErrAuthFailed) {
			if attempt+1 < maxInteractiveAttempts && isTTY {
				if creds.Source == "interactive" {
					fmt.Fprintf(os.Stderr, "\n%s %s\n", eth.LevelTag("ERR"), eth.Err("认证失败（凭据未保存）："+obs.Redact(loginErr.Error())))
					fmt.Print(th.Warn("是否重新输入学号与密码再试一次？（提示：连续失败 3 次会触发验证码）[y/N]："))
				} else {
					fmt.Fprintf(os.Stderr, "\n%s %s\n", eth.LevelTag("ERR"), eth.Err(fmt.Sprintf("已保存凭据（%s）认证失败：%s", creds.Source, obs.Redact(loginErr.Error()))))
					fmt.Print(th.Warn("是否清除已保存的错误凭据并立即重新输入？[y/N]："))
				}
				ans, _ := getReader().ReadString('\n')
				ans = strings.ToLower(strings.TrimSpace(ans))
				if ans == "y" || ans == "yes" {
					if creds.Source != "interactive" {
						if _, delErr := cred.Delete(e.cfg.StateDir); delErr == nil {
							e.logger.Info("auth", "saved_credentials_cleared", "cleared rejected saved credentials before retry", slog.String("trace_id", traceID))
						}
					}
					nextCreds, pErr := promptCreds()
					if pErr != nil {
						return "", pErr
					}
					creds = nextCreds
					continue
				}
			}
			if creds.Source == "interactive" {
				return "", fmt.Errorf("CAS login failed (credentials NOT saved): %w", loginErr)
			}
			return "", fmt.Errorf("CAS login failed with saved credentials (%s); run 'shtech-connect logout' and verify credentials in browser before 'shtech-connect login': %w", creds.Source, loginErr)
		}
		return "", fmt.Errorf("CAS login failed: %w", loginErr)
	}
	return "", errors.New("CAS login failed: exceeded interactive retry limit")
}

func (e *Engine) startSession(ctx context.Context, traceID string, dnsAddr string, forceRelogin bool) (*sessionHandle, error) {
	startTime := time.Now()
	hook_func.ResetTerminalFuncs()

	var clientData []byte
	if forceRelogin {
		if raw, err := os.ReadFile(e.cfg.ClientDataFile()); err == nil {
			backup := e.cfg.ClientDataFile() + ".bak-invalid-" + time.Now().Format("20060102-150405")
			if err := os.Rename(e.cfg.ClientDataFile(), backup); err != nil {
				e.logger.Warn("auth", "backup_session_failed", "failed to backup expired client-data",
					slog.String("trace_id", traceID), slog.String("err", err.Error()))
			} else {
				e.logger.Info("auth", "session_cleared", fmt.Sprintf("backed up expired session to %s", filepath.Base(backup)),
					slog.String("trace_id", traceID))
			}
			// Preserve device_id across forced re-logins so trusted-device binding stays valid.
			if b := preserveDeviceData(raw); len(b) > 0 {
				clientData = b
				e.logger.Info("auth", "device_id_preserved", "preserved device identity across forced relogin for trusted-device binding",
					slog.String("trace_id", traceID))
			}
		}
	} else {
		raw, recovered, backup := loadClientDataSafe(e.cfg.ClientDataFile())
		if recovered {
			e.logger.Warn("auth", "corrupt_client_data",
				fmt.Sprintf("corrupt client-data.json moved aside to %s; starting fresh login", filepath.Base(backup)),
				slog.String("trace_id", traceID))
		}
		clientData = raw
	}

	underlayDialer, err := underlay.New(underlay.Options{
		AutoDetect:     true,
		LocalDNSServer: dnsAddr,
	})
	if err != nil {
		return nil, fmt.Errorf("create underlay dialer: %w", err)
	}

	// Lazy callback provider handles missing sessions, forced relogins, AND expired cached
	// sessions rejected by the server—never falling back to manual callback URL prompts.
	loginMethod, err := auth.NewLoginMethod(auth.LoginMethodOptions{
		AuthType:            e.cfg.AuthType,
		Domain:              e.cfg.LoginDomain,
		CASCallbackProvider: func(string) (string, error) { return e.acquireCASCallback(ctx, traceID) },
	})
	if err != nil {
		_ = underlayDialer.Close()
		return nil, fmt.Errorf("configure aTrust login: %w", err)
	}

	vpnClient := atrustclient.NewClient(atrustclient.ClientOptions{
		UnderlayDialer: underlayDialer,
	})

	e.setState(StateConnecting, traceID, "connecting to aTrust gateway")
	newClientData, err := vpnClient.Setup(atrustclient.SetupOptions{
		ServerAddress:            e.cfg.ServerAddress,
		ServerPort:               e.cfg.ServerPort,
		LoginMethod:              loginMethod,
		ClientData:               clientData,
		BestNodesRefreshInterval: time.Duration(e.cfg.NodeRefreshSeconds) * time.Second,
		AutoTrustDevice:          e.cfg.AutoTrust,
	})
	if err != nil {
		vpnClient.Close()
		_ = underlayDialer.Close()
		return nil, fmt.Errorf("aTrust setup failed: %w", err)
	}

	if err := config.WriteFileAtomic(e.cfg.ClientDataFile(), newClientData, 0o600); err != nil {
		e.logger.Warn("auth", "save_client_data_failed", "failed to save session cache",
			slog.String("trace_id", traceID), slog.String("err", err.Error()))
	}

	ipResources, _ := vpnClient.IPResources()
	domainResources, _ := vpnClient.DomainResources()
	dnsResource, _ := vpnClient.DNSResource()

	var domains []string
	if len(domainResources) > 0 {
		domains = make([]string, 0, len(domainResources))
		for d := range domainResources {
			domains = append(domains, d)
		}
		if err := saveDomainsCache(e.cfg.StateDir, domains); err != nil {
			e.logger.Warn("clash", "domains_cache_failed", "failed to cache domains list for export-clash-rules",
				slog.String("trace_id", traceID), slog.String("err", err.Error()))
		} else {
			e.logger.Info("clash", "domains_cached", fmt.Sprintf("cached %d domain resources from server list (ip_resources=%d; note: many journals may match IP ranges)", len(domains), len(ipResources)),
				slog.String("trace_id", traceID))
		}
	}

	gatewayAddrs := vpnClient.GatewayAddrs()
	rs := e.buildPACRuleSet(domains, ipResources, nil, gatewayAddrs)
	cidrs := make([]string, 0, len(rs.ProxyCIDRs))
	for _, c := range rs.ProxyCIDRs {
		cidrs = append(cidrs, c.Prefix)
	}
	if err := saveIPResourcesCache(e.cfg.IPResourcesCacheFile(), cidrs); err != nil {
		e.logger.Warn("proxy", "ip_cache_failed", "failed to cache IP resources for PAC preview",
			slog.String("trace_id", traceID), slog.String("err", err.Error()))
	}
	e.mu.RLock()
	pacSrv := e.pacServer
	e.mu.RUnlock()
	if pacSrv != nil {
		pacSrv.Update(rs)
		e.logger.Info("proxy", "pac_rules_updated",
			fmt.Sprintf("PAC rules refreshed (url=%s domains=%d [campus=%d server=%d filtered_tlds=%d academic=%d custom=%d] cidrs=%d direct_ips=%d)",
				pacSrv.URL(), rs.Stats.TotalDomains, rs.Stats.CampusDomains, rs.Stats.ServerDomains,
				rs.Stats.FilteredTLDs, rs.Stats.AcademicDomains, rs.Stats.CustomDomains, rs.Stats.ProxyCIDRs, rs.Stats.DirectIPs),
			slog.String("trace_id", traceID))
	}

	vpnStack, err := tcptunnel.NewStack(vpnClient)
	if err != nil {
		vpnClient.Close()
		_ = underlayDialer.Close()
		return nil, fmt.Errorf("TCP tunnel stack setup failed: %w", err)
	}

	remoteDNSServer, err := vpnClient.DNSServer()
	useRemoteDNS := true
	if err != nil {
		useRemoteDNS = false
		remoteDNSServer = "10.10.0.21"
		e.logger.Warn("dns", "no_server_dns", "server provided no remote DNS; disabling remote DNS", slog.String("trace_id", traceID))
	} else {
		e.logger.Info("dns", "dns_configured", fmt.Sprintf("remote_dns=%s (via=vpn) fallback_dns=%s (via=direct)", remoteDNSServer, e.cfg.SecondaryDNS),
			slog.String("trace_id", traceID))
	}

	vpnResolver := resolve.NewResolver(
		vpnStack,
		remoteDNSServer,
		e.cfg.SecondaryDNS,
		e.cfg.DNSTTL,
		domainResources,
		dnsResource,
		useRemoteDNS,
	)
	localResolver := service.NewDnsServer(vpnResolver, []string{remoteDNSServer, e.cfg.SecondaryDNS})
	vpnStack.SetupResolve(localResolver)
	vpnStack.SetupIPPool(vpnResolver.IPPool)
	go vpnStack.Run()

	vpnDialer := dial.NewDialer(vpnStack, vpnResolver, ipResources, false, "")
	vpnDialer.SetBlockedAddrs(gatewayAddrs)
	if len(gatewayAddrs) > 0 {
		e.logger.Info("engine", "loopback_guard_enabled",
			fmt.Sprintf("gateway loopback circuit breaker armed (%d endpoints: %s)", len(gatewayAddrs), strings.Join(gatewayAddrs, ", ")),
			slog.String("trace_id", traceID))
	}
	go service.ServeSocks5(e.cfg.SocksBind, vpnDialer, vpnResolver, "", "")
	go service.ServeHTTP(e.cfg.HTTPBind, vpnDialer)

	keepAliveCtx, keepAliveCancel := context.WithCancel(context.Background())
	if useRemoteDNS {
		go service.KeepAlive(keepAliveCtx, vpnResolver, vpnDialer, "")
	}

	var vip string
	if ip, err := vpnClient.IP(); err == nil {
		vip = ip.String()
	}
	e.mu.Lock()
	e.activeClient = vpnClient
	e.virtualIP = vip
	e.mu.Unlock()

	e.logger.Info("engine", "session_started",
		fmt.Sprintf("VPN started virtual_ip=%s http=%s socks5=%s", vip, e.cfg.HTTPBind, e.cfg.SocksBind),
		slog.String("trace_id", traceID),
		slog.Int64("duration_ms", time.Since(startTime).Milliseconds()),
	)

	var closeOnce sync.Once
	closeFn := func() {
		closeOnce.Do(func() {
			keepAliveCancel()
			_ = hook_func.ExecTerminalFunc(context.Background())
			vpnResolver.Close()
			vpnClient.Close()
			_ = underlayDialer.Close()
			e.mu.Lock()
			e.activeClient = nil
			e.mu.Unlock()
		})
	}
	return &sessionHandle{client: vpnClient, close: closeFn}, nil
}

// PreflightAuth completes session validation or interactive CAS login in the
// foreground console and persists refreshed client-data.json atomically before
// launching a detached background daemon.
func (e *Engine) PreflightAuth(ctx context.Context) error {
	upstreamlog.SetOutput(e.logger.BridgeWriter("upstream"))
	if e.cfg.Debug {
		upstreamlog.EnableDebug()
	}
	traceID := obs.NewTraceID()
	dnsSrv, err := dnsfallback.Start(e.cfg.ServerAddress, e.cfg.GatewayFallbackIP, func(level, msg string) {
		if level == "warn" {
			e.logger.Warn("dns", "gateway_dns_fallback", msg, slog.String("trace_id", traceID))
		} else {
			e.logger.Info("dns", "gateway_dns_resolved", msg, slog.String("trace_id", traceID))
		}
	})
	if err != nil {
		return err
	}
	defer dnsSrv.Close()

	raw, recovered, backup := loadClientDataSafe(e.cfg.ClientDataFile())
	if recovered {
		e.logger.Warn("auth", "corrupt_client_data",
			fmt.Sprintf("corrupt client-data.json moved aside to %s; starting fresh login", filepath.Base(backup)),
			slog.String("trace_id", traceID))
	}

	underlayDialer, err := underlay.New(underlay.Options{
		AutoDetect:     true,
		LocalDNSServer: dnsSrv.Addr(),
	})
	if err != nil {
		return fmt.Errorf("create underlay dialer: %w", err)
	}
	defer func() { _ = underlayDialer.Close() }()

	loginMethod, err := auth.NewLoginMethod(auth.LoginMethodOptions{
		AuthType:            e.cfg.AuthType,
		Domain:              e.cfg.LoginDomain,
		CASCallbackProvider: func(string) (string, error) { return e.acquireCASCallback(ctx, traceID) },
	})
	if err != nil {
		return fmt.Errorf("configure aTrust login: %w", err)
	}
	e.setState(StateConnecting, traceID, "verifying session before background launch")
	newClientData, err := atrustclient.PreflightAuth(atrustclient.SetupOptions{
		ServerAddress:   e.cfg.ServerAddress,
		ServerPort:      e.cfg.ServerPort,
		LoginMethod:     loginMethod,
		ClientData:      raw,
		AutoTrustDevice: e.cfg.AutoTrust,
	}, underlayDialer, nil)
	if err != nil {
		return fmt.Errorf("aTrust setup failed: %w", err)
	}
	if err := config.WriteFileAtomic(e.cfg.ClientDataFile(), newClientData, 0o600); err != nil {
		e.logger.Warn("auth", "save_client_data_failed", "failed to save session cache",
			slog.String("trace_id", traceID), slog.String("err", err.Error()))
	}
	return nil
}

func (e *Engine) Run(ctx context.Context) error {
	upstreamlog.SetOutput(e.logger.BridgeWriter("upstream"))
	if e.cfg.Debug {
		upstreamlog.EnableDebug()
	}

	fileLock, acquired, err := lock.Acquire(e.cfg.LockFile())
	if err != nil {
		return err
	}
	if !acquired {
		return fmt.Errorf("another shtech-connect instance is already running (lock=%s)", e.cfg.LockFile())
	}
	defer fileLock.Release()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	traceID := obs.NewTraceID()
	e.mu.Lock()
	e.startedAt = time.Now()
	e.clashStatus = clash.Inspect(filepath.Base(e.exePath))
	e.mu.Unlock()

	dnsSrv, err := dnsfallback.Start(e.cfg.ServerAddress, e.cfg.GatewayFallbackIP, func(level, msg string) {
		if level == "warn" {
			e.logger.Warn("dns", "gateway_dns_fallback", msg, slog.String("trace_id", traceID))
		} else {
			e.logger.Info("dns", "gateway_dns_resolved", msg, slog.String("trace_id", traceID))
		}
	})
	if err != nil {
		return err
	}
	defer dnsSrv.Close()
	e.mu.Lock()
	e.gatewayDNS = dnsSrv.Addr()
	e.mu.Unlock()

	recoverCh := make(chan struct{}, 1)
	var ctrl *runtime.Server
	ctrl, err = runtime.StartServerWithRecover(
		func() runtime.Info { return e.snapshot(ctrl) },
		func() {
			e.logger.Info("engine", "shutdown_requested", "shutdown requested via control endpoint")
			cancel()
		},
		func() {
			select {
			case recoverCh <- struct{}{}:
				e.logger.Info("engine", "recover_requested", "immediate probe/recovery requested via control endpoint")
			default:
			}
		},
	)
	if err != nil {
		return fmt.Errorf("start control server: %w", err)
	}
	defer ctrl.Close()
	defer func() { _ = os.Remove(e.cfg.RuntimeFile()) }()

	initialRS := e.buildPACRuleSet(LoadCachedStrings(DomainsCacheFile(e.cfg.StateDir)), nil, LoadCachedStrings(e.cfg.IPResourcesCacheFile()), nil)
	pacSrv, pacErr := pac.StartServer(e.cfg.PACBind, initialRS)
	if pacErr != nil {
		e.logger.Warn("proxy", "pac_server_failed", "failed to start local PAC server; split-tunnel PAC mode unavailable",
			slog.String("trace_id", traceID), slog.String("err", pacErr.Error()))
	} else {
		defer pacSrv.Close()
		e.mu.Lock()
		e.pacServer = pacSrv
		e.pacURL = pacSrv.URL()
		e.mu.Unlock()
		if pacSrv.FellBack() {
			e.logger.Warn("proxy", "pac_port_fallback", fmt.Sprintf("pac_bind %s was busy; serving PAC on %s instead", e.cfg.PACBind, pacSrv.URL()),
				slog.String("trace_id", traceID))
		} else {
			e.logger.Info("proxy", "pac_server_started", fmt.Sprintf("PAC server listening on %s", pacSrv.URL()),
				slog.String("trace_id", traceID))
		}
	}

	persistRuntime := func() {
		if err := runtime.WriteInfo(e.cfg.RuntimeFile(), e.snapshot(ctrl)); err != nil {
			e.logger.Warn("engine", "runtime_write_failed", "failed to write runtime.json", slog.String("err", err.Error()))
		}
	}
	persistRuntime()
	defer e.restoreProxyIfManaged(traceID)

	sess, err := e.startSession(runCtx, traceID, dnsSrv.Addr(), false)
	if err != nil {
		e.recordError(err)
		e.setState(StateFailed, traceID, err.Error())
		persistRuntime()
		return err
	}
	defer func() {
		if sess != nil {
			sess.close()
		}
	}()

	time.Sleep(300 * time.Millisecond)
	e.checkAndUpdate(traceID, persistRuntime)

	ticker := time.NewTicker(time.Duration(e.cfg.WatchIntervalSec) * time.Second)
	defer ticker.Stop()

	consecutiveFails := 0
	for {
		forcedRecover := false
		select {
		case <-runCtx.Done():
			e.setState(StateStopped, traceID, "shutdown signal received")
			persistRuntime()
			return nil
		case <-recoverCh:
			forcedRecover = true
		case <-ticker.C:
		}
		pt := obs.NewTraceID()
		res := e.checkAndUpdate(pt, persistRuntime)
		if res.OK {
			consecutiveFails = 0
			continue
		}
		consecutiveFails++
		e.logger.Warn("probe", "probe_failed",
			fmt.Sprintf("consecutive=%d/%d code=%s http=%q socks5=%q",
				consecutiveFails, e.cfg.WatchMaxFails, res.Code, res.HTTP.Message, res.SOCKS5.Message),
			slog.String("trace_id", pt),
		)
		needRelogin := res.Code == probe.CodeAuthExpired
		if !needRelogin && !forcedRecover && consecutiveFails < e.cfg.WatchMaxFails {
			e.setState(StateDegraded, pt, fmt.Sprintf("probe failed (%s)", res.Code))
			persistRuntime()
			continue
		}
		if needRelogin {
			e.mu.RLock()
			last := e.lastReloginAt
			e.mu.RUnlock()
			if !last.IsZero() && time.Since(last) < time.Duration(e.cfg.ReloginCooldownSec)*time.Second {
				e.logger.Warn("auth", "relogin_cooldown",
					fmt.Sprintf("invalid SID detected but relogin cooldown active (%ds remaining)", e.cfg.ReloginCooldownSec-int(time.Since(last).Seconds())),
					slog.String("trace_id", pt))
				continue
			}
			e.mu.Lock()
			e.lastReloginAt = time.Now()
			e.mu.Unlock()
		}
		e.setState(StateRecovering, pt, fmt.Sprintf("recovering (code=%s relogin=%t forced=%t)", res.Code, needRelogin, forcedRecover))
		persistRuntime()
		if sess != nil {
			sess.close()
			sess = nil
		}
		time.Sleep(500 * time.Millisecond)
		newSess, recErr := e.startSession(runCtx, pt, dnsSrv.Addr(), needRelogin)
		if recErr != nil {
			e.recordError(recErr)
			e.setState(StateDegraded, pt, recErr.Error())
			e.logger.Error("engine", "recover_failed", "recovery failed",
				slog.String("trace_id", pt), slog.String("err", recErr.Error()))
			if strings.Contains(recErr.Error(), "CAPTCHA_REQUIRED") || strings.Contains(recErr.Error(), "CAS_AUTH_FAILED") {
				return recErr
			}
			persistRuntime()
			continue
		}
		sess = newSess
		consecutiveFails = 0
		time.Sleep(300 * time.Millisecond)
		e.checkAndUpdate(pt, persistRuntime)
	}
}

func (e *Engine) checkAndUpdate(traceID string, persist func()) probe.DualResult {
	res := probe.ProbeBoth(e.cfg.HTTPBind, e.cfg.SocksBind, e.cfg.ProbeTarget, 8*time.Second)
	e.mu.Lock()
	e.lastProbe = &res
	e.lastProbeAt = time.Now()
	e.mu.Unlock()
	if res.OK {
		e.setState(StateHealthy, traceID, fmt.Sprintf("http=%dms socks5=%dms", res.HTTP.LatencyMS, res.SOCKS5.LatencyMS))
		e.applyProxyPolicy(traceID)
	} else {
		e.recordError(fmt.Errorf("probe %s: http=%s socks5=%s", res.Code, res.HTTP.Message, res.SOCKS5.Message))
	}
	persist()
	return res
}

func loadClientDataSafe(path string) (data []byte, recovered bool, backup string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false, ""
	}
	var parsed auth.ClientAuthData
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, true, config.MoveAsideCorrupt(path)
	}
	return raw, false, ""
}

func preserveDeviceData(raw []byte) []byte {
	var prev auth.ClientAuthData
	if err := json.Unmarshal(raw, &prev); err != nil || prev.DeviceID == "" {
		return nil
	}
	preserved := auth.ClientAuthData{
		DeviceID:          prev.DeviceID,
		ServerVersionInfo: prev.ServerVersionInfo,
	}
	b, err := json.Marshal(preserved)
	if err != nil {
		return nil
	}
	return b
}

// Unused helper guard for keeping net import tidy across platforms.
var _ = net.IPv4zero
