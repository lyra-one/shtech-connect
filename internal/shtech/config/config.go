package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	DefaultServerAddress    = "vpn.shanghaitech.edu.cn"
	DefaultServerPort       = 443
	DefaultAuthType         = "auth/cas"
	DefaultLoginDomain      = "Shanghaitech.edu.cn"
	DefaultSocksBind        = "127.0.0.1:11080"
	DefaultHTTPBind         = "127.0.0.1:11081"
	DefaultPACBind          = "127.0.0.1:11082"
	DefaultSecondaryDNS     = "223.5.5.5"
	DefaultGatewayFallback  = "59.78.171.240"
	DefaultProbeTarget      = "10.19.29.162:22"
	DefaultNodeRefreshSecs  = 300
	DefaultDNSTTL           = 3600
	DefaultWatchIntervalSec = 30
	DefaultWatchMaxFails    = 2
	DefaultReloginCooldown  = 300
	DefaultProxyBypassWin   = "localhost;127.*;ids.shanghaitech.edu.cn;vpn.shanghaitech.edu.cn;<local>"
	DefaultCASBaseURL       = "https://ids.shanghaitech.edu.cn"
)

type ProxyMode string

const (
	ProxyModeAuto   ProxyMode = "auto"
	ProxyModePAC    ProxyMode = "pac"
	ProxyModeGlobal ProxyMode = "global"
	ProxyModeOff    ProxyMode = "off"
)

func ParseProxyMode(raw string) (ProxyMode, error) {
	switch ProxyMode(raw) {
	case "", ProxyModeAuto:
		return ProxyModeAuto, nil
	case ProxyModePAC:
		return ProxyModePAC, nil
	case ProxyModeGlobal:
		return ProxyModeGlobal, nil
	case ProxyModeOff:
		return ProxyModeOff, nil
	default:
		return "", fmt.Errorf("invalid proxy mode %q (want auto, pac, global, or off)", raw)
	}
}

type Config struct {
	ServerAddress                 string    `json:"server_address"`
	ServerPort                    int       `json:"server_port"`
	AuthType                      string    `json:"auth_type"`
	LoginDomain                   string    `json:"login_domain"`
	SocksBind                     string    `json:"socks_bind"`
	HTTPBind                      string    `json:"http_bind"`
	PACBind                       string    `json:"pac_bind"`
	SecondaryDNS                  string    `json:"secondary_dns"`
	GatewayFallbackIP             string    `json:"gateway_fallback_ip"`
	ProbeTarget                   string    `json:"probe_target"`
	NodeRefreshSeconds            int       `json:"node_refresh_seconds"`
	DNSTTL                        uint64    `json:"dns_ttl"`
	WatchIntervalSec              int       `json:"watch_interval_sec"`
	WatchMaxFails                 int       `json:"watch_max_fails"`
	ReloginCooldownSec            int       `json:"relogin_cooldown_sec"`
	ProxyMode                     ProxyMode `json:"proxy_mode"`
	CustomProxyDomains            []string  `json:"custom_proxy_domains,omitempty"`
	CustomDirectDomains           []string  `json:"custom_direct_domains,omitempty"`
	DisableBuiltinAcademicDomains bool      `json:"disable_builtin_academic_domains,omitempty"`
	AutoTrust                     bool      `json:"auto_trust"`
	CheckUpdates                  bool      `json:"check_updates"`
	Debug                         bool      `json:"debug"`
	StateDir                      string    `json:"-"`
}

func Default() Config {
	return Config{
		ServerAddress:      DefaultServerAddress,
		ServerPort:         DefaultServerPort,
		AuthType:           DefaultAuthType,
		LoginDomain:        DefaultLoginDomain,
		SocksBind:          DefaultSocksBind,
		HTTPBind:           DefaultHTTPBind,
		PACBind:            DefaultPACBind,
		SecondaryDNS:       DefaultSecondaryDNS,
		GatewayFallbackIP:  DefaultGatewayFallback,
		ProbeTarget:        DefaultProbeTarget,
		NodeRefreshSeconds: DefaultNodeRefreshSecs,
		DNSTTL:             DefaultDNSTTL,
		WatchIntervalSec:   DefaultWatchIntervalSec,
		WatchMaxFails:      DefaultWatchMaxFails,
		ReloginCooldownSec: DefaultReloginCooldown,
		ProxyMode:          ProxyModeAuto,
		AutoTrust:          true,
		CheckUpdates:       true,
		StateDir:           DefaultStateDir(),
	}
}

func DefaultStateDir() string {
	if env := os.Getenv("SHTECH_CONNECT_STATE_DIR"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".shtech-connect"
	}
	switch runtime.GOOS {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "shtech-connect")
		}
		return filepath.Join(home, "AppData", "Local", "shtech-connect")
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "shtech-connect")
	default:
		if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
			return filepath.Join(xdg, "shtech-connect")
		}
		return filepath.Join(home, ".local", "state", "shtech-connect")
	}
}

func (c Config) ConfigFile() string     { return filepath.Join(c.StateDir, "config.json") }
func (c Config) ClientDataFile() string { return filepath.Join(c.StateDir, "client-data.json") }
func (c Config) LockFile() string       { return filepath.Join(c.StateDir, "shtech-connect.lock") }
func (c Config) EventsLogFile() string  { return filepath.Join(c.StateDir, "events.jsonl") }
func (c Config) RuntimeFile() string    { return filepath.Join(c.StateDir, "runtime.json") }
func (c Config) PrevProxyFile() string        { return filepath.Join(c.StateDir, "prev-proxy.json") }
func (c Config) IPResourcesCacheFile() string { return filepath.Join(c.StateDir, "ip-resources.json") }

func Load(stateDir string) (Config, error) {
	cfg := Default()
	if stateDir != "" {
		cfg.StateDir = stateDir
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return cfg, fmt.Errorf("create state dir %s: %w", cfg.StateDir, err)
	}
	data, err := os.ReadFile(cfg.ConfigFile())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", cfg.ConfigFile(), err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", cfg.ConfigFile(), err)
	}
	if cfg.StateDir == "" {
		cfg.StateDir = DefaultStateDir()
	}
	if cfg.ProxyMode == "" {
		cfg.ProxyMode = ProxyModeAuto
	}
	if _, err := ParseProxyMode(string(cfg.ProxyMode)); err != nil {
		return cfg, err
	}
	if cfg.PACBind == "" {
		cfg.PACBind = DefaultPACBind
	}
	if cfg.SecondaryDNS == "" {
		cfg.SecondaryDNS = DefaultSecondaryDNS
	}
	if cfg.GatewayFallbackIP == "" {
		cfg.GatewayFallbackIP = DefaultGatewayFallback
	}
	if cfg.ProbeTarget == "" {
		cfg.ProbeTarget = DefaultProbeTarget
	}
	if cfg.NodeRefreshSeconds <= 0 {
		cfg.NodeRefreshSeconds = DefaultNodeRefreshSecs
	}
	if cfg.WatchIntervalSec < 5 {
		cfg.WatchIntervalSec = DefaultWatchIntervalSec
	}
	if cfg.WatchMaxFails < 1 {
		cfg.WatchMaxFails = DefaultWatchMaxFails
	}
	if cfg.ReloginCooldownSec < 30 {
		cfg.ReloginCooldownSec = DefaultReloginCooldown
	}
	return cfg, nil
}
