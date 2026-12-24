package clash

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/mythologyli/zju-connect/internal/shtech/pac"
)

const (
	generatedScriptHeader = "// 由 shtech-connect clash snippet 生成（Clash Verge Rev 全局扩展脚本）"
	legacyScriptHeader    = "// 由 shtech-connect 生成（Clash Verge Rev 全局扩展脚本）"
)

type Status struct {
	Running          bool   `json:"running"`
	ConfigPath       string `json:"config_path,omitempty"`
	HasProcessDir    bool   `json:"has_process_direct"`
	HasLegacyZJU     bool   `json:"has_legacy_zju_direct,omitempty"`
	HasAuthCIDR      bool   `json:"has_auth_cidr_direct"`
	HasVPNRule       bool   `json:"has_vpn_direct"`
	HasIDSRule       bool   `json:"has_ids_direct"`
	HasCampusSplit   bool   `json:"has_campus_split"`
	HasAcademicSplit bool   `json:"has_academic_split"`
	Summary          string `json:"summary"`
}

func (s Status) DirectRulesOK() bool {
	return s.HasProcessDir && s.HasAuthCIDR && s.HasVPNRule && s.HasIDSRule
}

func (s Status) SplitRulesOK() bool {
	return s.DirectRulesOK() && s.HasCampusSplit && s.HasAcademicSplit
}

func ConfigCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	switch runtime.GOOS {
	case "windows":
		var out []string
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			out = append(out, filepath.Join(appdata, "io.github.clash-verge-rev.clash-verge-rev", "clash-verge.yaml"))
		}
		out = append(out, filepath.Join(home, ".config", "clash-verge", "clash-verge.yaml"))
		return out
	case "darwin":
		return []string{
			filepath.Join(home, "Library", "Application Support", "io.github.clash-verge-rev.clash-verge-rev", "clash-verge.yaml"),
		}
	default:
		return []string{
			filepath.Join(home, ".config", "io.github.clash-verge-rev.clash-verge-rev", "clash-verge.yaml"),
			filepath.Join(home, ".config", "clash-verge", "clash-verge.yaml"),
		}
	}
}

func IsRunning() bool {
	return isRunningOS()
}

func InspectContent(binaryName, content, configPath string, running bool) Status {
	st := Status{Running: running, ConfigPath: configPath}
	if content != "" {
		st.HasProcessDir = strings.Contains(content, "PROCESS-NAME,"+binaryName+",DIRECT")
		st.HasLegacyZJU = strings.Contains(content, "PROCESS-NAME,zju-connect,DIRECT") ||
			strings.Contains(content, "PROCESS-NAME,zju-connect.exe,DIRECT")
		st.HasAuthCIDR = strings.Contains(content, "IP-CIDR,59.78.171.0/24,DIRECT")
		st.HasVPNRule = strings.Contains(content, "DOMAIN,vpn.shanghaitech.edu.cn,DIRECT")
		st.HasIDSRule = strings.Contains(content, "DOMAIN,ids.shanghaitech.edu.cn,DIRECT")
		st.HasCampusSplit = strings.Contains(content, "DOMAIN-SUFFIX,shanghaitech.edu.cn,ZJU") &&
			strings.Contains(content, "IP-CIDR,10.19.0.0/16,ZJU")
		st.HasAcademicSplit = strings.Contains(content, "DOMAIN-SUFFIX,ieee.org,ZJU") &&
			strings.Contains(content, "DOMAIN-SUFFIX,nature.com,ZJU") &&
			strings.Contains(content, "DOMAIN-SUFFIX,cnki.net,ZJU")
	}
	switch {
	case !st.Running && st.ConfigPath == "":
		st.Summary = "未检测到 Clash"
	case !st.Running:
		st.Summary = "已安装 Clash，但当前未运行"
	case st.ConfigPath == "":
		st.Summary = "Clash 正在运行，但未找到生效配置 clash-verge.yaml"
	case st.SplitRulesOK():
		st.Summary = "Clash 正在运行，DIRECT 与校园/科研期刊分流规则完整"
	case st.DirectRulesOK():
		st.Summary = "Clash 正在运行，DIRECT 规则完整，但缺少校园网(10.19.0.0/16)或科研期刊分流规则"
	case !st.HasProcessDir && st.HasLegacyZJU && st.HasAuthCIDR && st.HasVPNRule && st.HasIDSRule:
		st.Summary = fmt.Sprintf("Clash 正在运行，缺少 PROCESS-NAME,%s,DIRECT（仅发现旧规则 zju-connect）", binaryName)
	default:
		st.Summary = "Clash 正在运行，缺少推荐的 DIRECT/分流规则"
	}
	return st
}

func Inspect(binaryName string) Status {
	running := IsRunning()
	for _, p := range ConfigCandidates() {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		return InspectContent(binaryName, string(data), p, running)
	}
	return InspectContent(binaryName, "", "", running)
}

func ScriptCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	switch runtime.GOOS {
	case "windows":
		var out []string
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			out = append(out, filepath.Join(appdata, "io.github.clash-verge-rev.clash-verge-rev", "profiles", "Script.js"))
		}
		out = append(out, filepath.Join(home, ".config", "clash-verge", "profiles", "Script.js"))
		return out
	case "darwin":
		return []string{
			filepath.Join(home, "Library", "Application Support", "io.github.clash-verge-rev.clash-verge-rev", "profiles", "Script.js"),
		}
	default:
		return []string{
			filepath.Join(home, ".config", "io.github.clash-verge-rev.clash-verge-rev", "profiles", "Script.js"),
			filepath.Join(home, ".config", "clash-verge", "profiles", "Script.js"),
		}
	}
}

func renderAcademicRuleLines() string {
	academic, _ := pac.FilterSpecificDomains(pac.DefaultAcademicDomains)
	var b strings.Builder
	for _, d := range academic {
		fmt.Fprintf(&b, "    \"DOMAIN-SUFFIX,%s,ZJU\",\n", d)
	}
	return b.String()
}

func RenderScript(targetOS, socksAddr string) string {
	if targetOS == "" {
		targetOS = runtime.GOOS
	}
	host, port := "127.0.0.1", "11080"
	if h, p, ok := strings.Cut(socksAddr, ":"); ok && h != "" && p != "" {
		host, port = h, p
	}
	procName := "shtech-connect"
	idsDNS := "dhcp://en0"
	dnsNote := "自动读取 Wi-Fi(en0) DHCP DNS：校内拿 10.15.44.192，校外拿公网 119.78.254.19"
	if targetOS == "windows" {
		procName = "shtech-connect.exe"
		idsDNS = "dhcp://system"
		dnsNote = "自动跟随物理网卡 DHCP DNS；若不生效可改为 dhcp://WLAN 或 dhcp://Ethernet（网卡名勿含空格）"
	} else if targetOS == "linux" {
		idsDNS = "dhcp://system"
		dnsNote = "自动跟随物理网卡 DHCP DNS；若不生效可改为具体网卡名（如 dhcp://wlan0）"
	}

	return fmt.Sprintf(`%s
// 说明：由于 Clash TUN 在系统底层拦截全局路由与 DNS，需要以下最小共存规则：
//   1. shtech-connect 自身、CAS 登录页(ids) 与 VPN 入口(vpn) 走 DIRECT（防回环死锁）；
//   2. 校内域名、10.13/10.15/10.19 网段与常见科研期刊/数据库走本地 SOCKS5 %s:%s；
//   3. ids / vpn 排除 fake-ip，确保握手拿到真实 IP。

function main(config, profileName) {
  config.dns = config.dns || {};

  if (config.dns["nameserver-policy"] && config.dns["nameserver-policy"]["+.shanghaitech.edu.cn"]) {
    delete config.dns["nameserver-policy"]["+.shanghaitech.edu.cn"];
  }

  const ZJU = { name: "ZJU", type: "socks5", server: %q, port: %s };
  config.proxies = [ZJU, ...(config.proxies || []).filter((p) => p && p.name !== "ZJU")];

  const campus = /shanghaitech\.edu\.cn/i;
  const base = (config.rules || []).filter((r) => !campus.test(String(r)));
  config.rules = [
    "PROCESS-NAME,%s,DIRECT",
    "DOMAIN,ids.shanghaitech.edu.cn,DIRECT",
    "DOMAIN,vpn.shanghaitech.edu.cn,DIRECT",
    "IP-CIDR,10.15.44.192/32,DIRECT,no-resolve",
    "IP-CIDR,59.78.171.0/24,DIRECT,no-resolve",
    "IP-CIDR,119.78.254.0/24,DIRECT,no-resolve",
    "DOMAIN-SUFFIX,shanghaitech.edu.cn,ZJU",
    "IP-CIDR,10.15.0.0/16,ZJU,no-resolve",
    "IP-CIDR,10.13.0.0/16,ZJU,no-resolve",
    "IP-CIDR,10.19.0.0/16,ZJU,no-resolve",
%s    ...base
  ];

  // %s
  config.dns["nameserver-policy"] = {
    ...(config.dns["nameserver-policy"] || {}),
    "ids.shanghaitech.edu.cn": [%q],
    "vpn.shanghaitech.edu.cn": ["223.5.5.5", "https://dns.alidns.com/dns-query"]
  };

  if (!Array.isArray(config.dns["fake-ip-filter"])) {
    config.dns["fake-ip-filter"] = [];
  }
  for (const host of ["ids.shanghaitech.edu.cn", "vpn.shanghaitech.edu.cn"]) {
    if (!config.dns["fake-ip-filter"].includes(host)) {
      config.dns["fake-ip-filter"].push(host);
    }
  }

  return config;
}
`, generatedScriptHeader, host, port, host, port, procName, renderAcademicRuleLines(), dnsNote, idsDNS)
}

// PatchOrCreateScript safely computes updated Script.js content without silently
// overwriting unrelated custom user scripts.
func PatchOrCreateScript(existing string, targetOS, socksAddr string) (updated string, changed bool, action string, err error) {
	if targetOS == "" {
		targetOS = runtime.GOOS
	}
	procName := "shtech-connect"
	if targetOS == "windows" {
		procName = "shtech-connect.exe"
	}
	wantRule := fmt.Sprintf(`"PROCESS-NAME,%s,DIRECT"`, procName)

	if strings.TrimSpace(existing) == "" {
		return RenderScript(targetOS, socksAddr), true, "create", nil
	}
	if strings.Contains(existing, generatedScriptHeader) || strings.Contains(existing, legacyScriptHeader) {
		rendered := RenderScript(targetOS, socksAddr)
		if strings.TrimSpace(existing) == strings.TrimSpace(rendered) {
			return existing, false, "already_configured", nil
		}
		return rendered, true, "upgrade_generated", nil
	}
	if strings.Contains(existing, wantRule) {
		return existing, false, "already_configured", nil
	}

	// Safely insert shtech-connect right after legacy zju-connect rule, preserving user script.
	for _, legacy := range []string{`"PROCESS-NAME,zju-connect,DIRECT",`, `"PROCESS-NAME,zju-connect.exe,DIRECT",`} {
		if idx := strings.Index(existing, legacy); idx >= 0 {
			lineStart := strings.LastIndex(existing[:idx], "\n") + 1
			indent := existing[lineStart:idx]
			lineEnd := strings.Index(existing[idx:], "\n")
			insertAt := len(existing)
			if lineEnd >= 0 {
				insertAt = idx + lineEnd + 1
			}
			line := fmt.Sprintf("%s%s, // Added by shtech-connect\n", indent, wantRule)
			return existing[:insertAt] + line + existing[insertAt:], true, "patch_legacy", nil
		}
	}

	return "", false, "refused", fmt.Errorf("检测到现有自定义 Script.js 且不包含旧规则 zju-connect，为避免覆盖你的规则已停止自动修改")
}

// ExportRuleProvider renders a Clash/mihomo rule-provider YAML payload from the
// authoritative domain list issued by ShanghaiTech aTrust (clientResource).
func ExportRuleProvider(domains []string) string {
	uniq := make(map[string]struct{}, len(domains))
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(d, "*."), ".")))
		if d == "" || !strings.Contains(d, ".") || d == "ids.shanghaitech.edu.cn" || d == "vpn.shanghaitech.edu.cn" {
			continue
		}
		uniq[d] = struct{}{}
	}
	sorted := make([]string, 0, len(uniq))
	for d := range uniq {
		sorted = append(sorted, d)
	}
	sort.Strings(sorted)
	var b strings.Builder
	b.WriteString("# Generated by shtech-connect from ShanghaiTech aTrust clientResource.\n")
	b.WriteString("payload:\n")
	for _, d := range sorted {
		fmt.Fprintf(&b, "  - '+.%s'\n", d)
	}
	return b.String()
}
